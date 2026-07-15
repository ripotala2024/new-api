# 关联站点 iframe LRU 保活 — 设计文档

- 日期：2026-07-15
- 范围：ops-site 关联系统显示页（`internal/feature/datasource/ui/view.html`）
- 类型：纯前端交互优化（无后端改动）

## 1. 背景与痛点

关联系统显示页把关联站点内嵌在 ops-site 外壳的单个 iframe（`#pv-frame`）中。
侧栏/顶栏 TAB 切换站点时，`view.html` 的 `loadSite()` 直接执行
`frame.src = computeSiteSrc(site)`。改 `src` 会触发整页文档重载——**即使切回刚看过的站点，也从零重新加载**。

用户痛点（已确认）：**切换站点时目标页面重新加载，显得太慢**。看过的站点切回去仍要再等一遍加载。

## 2. 目标与非目标

### 目标
- 已加载过的站点切回时**秒显、不重载**。
- 首次访问某站点仍走正常加载（无法避免）。
- 保活最近访问的最多 5 个站点，超出淘汰最久未用者。

### 非目标（YAGNI）
- 不做多窗口/分屏并排显示（用户已澄清核心是加载慢，非并排对比）。
- 不改侧栏/顶栏占用空间的布局。
- 不引入前端测试框架。
- 不做保活个数的运行时可配置（先硬编码 5）。
- 不改后端反代、API、shell-nav.js。

## 3. 现状机制（改动前）

- TAB DOM 由 `shell-nav.js` 按 `window.OPS_PORTAL_SITES` 渲染；`view.html` 用事件委托监听
  `.ops-topbar-tabs .ops-tab` 点击，取 `data-id` 找站点。
- `loadSite(site)`：切 `document.title` → 更新 `window.OPS_ACTIVE` →
  `history.replaceState` 同步 URL → 高亮 TAB → 启 8s 超时探测 → `frame.src = computeSiteSrc(site)`。
- `computeSiteSrc(site)`：http + IP 站点走服务端反代 `/f/datasource/proxy/<id>/`；
  https 或域名站点直嵌原 URL。
- 单一 iframe，全生命周期复用。

## 4. 方案：多 iframe 池 + display 显隐切换

把"单 iframe 复用 + 切 src"改为"iframe 池 + 显隐切换"。**只改 `view.html`。**

### 4.1 数据结构

iframe 池：`Map<siteIdStr, { frame: HTMLIFrameElement, lastUsed: number, loaded: boolean }>`

- `frame`：该站点专属的 iframe DOM 节点。
- `lastUsed`：最近一次被显示的时间戳（用于 LRU 淘汰）。
- `loaded`：该 iframe 是否已完成首次 `onload`（用于超时浮层判定）。

常量：`MAX_KEEPALIVE = 5`。

### 4.2 loadSite(site) 新逻辑

1. 更新 `document.title` / `window.OPS_ACTIVE` / `history.replaceState` / TAB 高亮（**沿用现有逻辑**）。
2. 命中池：池中已有 `site.id`
   - 显示该 iframe（其余 `display:none`），更新 `lastUsed = Date.now()`。
   - **不碰 src，不重载。** 滚动位置、页面内临时态、内嵌会话全部保留。
   - 按该 iframe 的 `loaded` 状态决定浮层显隐（见 4.4）。
3. 未命中池：新建
   - `createElement("iframe")`，设 `referrerpolicy=no-referrer`，`src = computeSiteSrc(site)`。
   - 绑定 `onload` → 置 `loaded=true`、清该 iframe 的超时定时器、隐藏浮层（若仍是当前站点）。
   - 挂载到 `.pv-frame-wrap`，加入池，`lastUsed = Date.now()`，其余 iframe 隐藏。
   - 若池大小 > `MAX_KEEPALIVE`：执行淘汰（见 4.3）。
   - 启 8s 超时探测（见 4.4）。

### 4.3 LRU 淘汰

- 触发：新建后池大小 > 5。
- 选取：池内 `lastUsed` 最小者。
- **保护当前站点**：淘汰候选跳过当前 active id（防御性，正常不会命中）。
- 执行：`removeChild` 该 iframe（释放内存与反代到上游的连接），从池删除。
- 下次切回被淘汰站点：走"未命中池"的新建流程，与首次加载一致。

### 4.4 超时/被拒内嵌浮层（每 iframe 独立状态）

- 浮层 `#pv-overlay` 是全局单例，文案绑定"当前显示的站点"。
- 新建 iframe 时启 8s 定时器：到时若该 iframe 仍 `loaded=false` → 弹"加载较慢或被拒绝内嵌"。
- iframe `onload` → 置 `loaded=true`、清定时器、若仍是当前站点则隐藏浮层。
- 切换到已保活站点：
  - 目标 `loaded=true` → 隐藏浮层。
  - 目标仍在加载（罕见：首次加载未完就切走又切回）→ 沿用其自身定时器/状态。
- 保活站点切回不重新探测，不误报。

### 4.5 保留的现有行为

- `computeSiteSrc` 规则不变，仅在新建 iframe 时调用一次。
- 默认选首站、无站点空态、`fetch` 站点列表失败错误态：不变。
- 站点列表在页面加载时一次性 fetch；关联站点配置变更需刷新页面生效（现状如此，不改变）。

## 5. 边界情况

- **站点被删**：TAB 由 shell-nav.js 按 `OPS_PORTAL_SITES` 渲染，删后 TAB 消失点不到；
  池内残留 iframe 无害，下次刷新页面重建池。不做额外清理（YAGNI）。
- **当前站点永不淘汰**：淘汰跳过 active id。
- **内存/连接成本**：上限 5 个 iframe 常驻，反代站点各保持一条上游连接。
  这是明确的"成本换速度"，已确认接受。

## 6. 测试与验证

纯前端内联脚本，无既有 JS 测试框架；**不新引入前端测试链（YAGNI）**。
采用**手动验证**，清单：

1. 首切某站点 → 正常加载。
2. 切到第二个站点后切回第一个 → **秒显，无重载**（滚动位置保留可佐证）。
3. 依次访问 6 个站点 → 第 6 个触发淘汰最久未用者。
4. 切回被淘汰的站点 → 重新加载（符合预期）。
5. 反复来回切当前站点与另一站点 → 当前站点不被误淘汰。
6. 访问一个禁止内嵌的站点 → 浮层正常弹出；切走再切回不误报。
7. TAB 高亮、地址栏 URL、页面标题随切换正确同步。

## 7. 改动清单

| 文件 | 改动 |
|------|------|
| `internal/feature/datasource/ui/view.html` | 重写 `loadSite` 与 iframe 管理逻辑：单 iframe → iframe 池 + LRU 保活 + 每 iframe 超时状态 |

后端、shell-nav.js、反代、API：**无改动**。
