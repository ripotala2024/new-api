# 关联系统顶栏 TAB 化设计

- 日期：2026-07-15
- 范围：ops-site 关联系统（关联站点）导航方式改造
- 状态：设计已获用户批准，待写实施计划

## 背景与目标

当前关联站点在左侧 sidebar 作为「关联系统」独立分组平铺（每个站点一个菜单项），
点击跳 `/f/datasource/view?id=<id>` 用 iframe 内嵌展现。顶栏右侧有「在新窗口打开」
（`target=_blank`）、刷新按钮、时钟、头像。

问题：
1. 站点数多时挤占左侧菜单。
2. 已启用服务端反代（http+IP 站点走 `/f/datasource/proxy/...`），「在新窗口打开」
   指向的原始 URL 在用户环境下必然打不开，按钮无意义。

目标：
1. 关联系统从左侧菜单移除，改为在关联系统承载页（view 页）顶栏用横向 TAB 展现。
2. TAB 切换站点时同页切换 iframe，不重载外壳、不整页刷新。
3. 去掉「在新窗口打开」按钮；去掉 view 页失败浮层里的「在新标签打开」按钮。
4. 保留刷新按钮并优化其视觉，使其更明显。
5. TAB 设计精致小巧，不臃肿。

## 现状（关键实现）

- `internal/shell/server/static/shell-nav.js`
  - `fetchPortalSites()` 拉 `/f/datasource/api/linked/sites`，返回 `sites[]`（含 `id/name/url/icon`）。
  - `render()`：
    - `activeSiteId` 由 `window.OPS_ACTIVE = "datasource:<id>"` 解析。
    - 关联站点当前渲染为 `linkedGroupHTML`（「关联系统」分组，平铺在「运维」组后）。
    - 顶栏 `openBtnHTML`（`ops-topbar-open`，`target=_blank`，依赖 `activeSiteURL`）。
    - 顶栏 `refreshBtnHTML`（`ops-topbar-refresh`，⟳，依赖 `activeSiteURL`）。
    - 刷新逻辑：`iframe.src = iframe.src` 重载。
- `internal/feature/datasource/ui/view.html`
  - iframe 宿主页。`OPS_ACTIVE` 按 URL `?id=` 设定。
  - `isProxyable(url)`：http 协议 + host 是 IP → 走反代；否则直连原 URL。
  - 无 id 时显示「站点不存在」空态；失败浮层 `pv-overlay` 含「在新标签打开」按钮（`pv-ov-open`）。
- `internal/shell/server/static/shell.css`
  - `--sidebar-w:240px`、`--topbar-h`、`--accent:#2563eb`、`--border`、`--surface`、`--fg-*` 等变量。
  - `.ops-topbar` flex + space-between；`.ops-topbar-right` gap:14px。
  - `.ops-topbar-refresh` 32×32 方块，⟳ 18px。

## 设计决策（用户已确认）

| 决策点 | 结论 |
|--------|------|
| TAB 切换行为 | 同页切 iframe src，不重载外壳（浏览器多标签式体验） |
| TAB 位置范围 | 仅关联系统 view 页顶栏显示 TAB；其它页面顶栏保持原样 |
| 左侧入口 | 移除「关联系统」动态分组，改为「运维」组下静态单项「🔗 关联系统」（`path=/f/datasource/view`，不带 id） |
| 无 id 进入 | 默认选中第一个站点；无任何站点时才显示空态 |
| 在新窗口打开按钮 | 删除（顶栏 `ops-topbar-open`） |
| 失败浮层「在新标签打开」 | 删除（`pv-ov-open`） |
| 刷新按钮 | 保留，并优化视觉使其更明显 |
| TAB 视觉 | 精致小巧，不臃肿 |

## 详细设计

### 1. 侧栏改造（shell-nav.js `render`）

- 移除 `linkedGroupHTML` 及其拼接逻辑（不再把每个站点平铺成菜单项）。
- 在「运维」组内追加一个**静态单项**「🔗 关联系统」：
  - `path=/f/datasource/view`（不带 id）。
  - 所有页面侧栏都显示，作为统一入口。
  - 高亮判定：当 `active` 以 `datasource:` 开头（含无 id 的 `datasource`）时，该单项高亮。
- `fetchPortalSites()` 仍保留：非 view 页也需要吗？—— 仅 view 页顶栏需要站点列表渲染
  TAB；但为判定该单项是否显示（无站点时是否还显示入口），render 仍需知道站点数。
  **约定**：即使无站点也显示「🔗 关联系统」入口（进入后显示空态），因此 render 不必为
  侧栏单独拉站点列表；`fetchPortalSites()` 仅在 view 页顶栏 TAB 渲染时需要。
  - 优化：`render()` 内 `Promise.all` 目前无条件拉 `fetchPortalSites()`。改为仅当
    `activeSiteId`（即 view 页，`OPS_ACTIVE` 以 `datasource:` 开头）时才拉，减少其它页面
    的无谓请求。

### 2. 顶栏 TAB（仅 view 页）

- 判定：`OPS_ACTIVE` 以 `datasource:` 开头 → 渲染 TAB 区替换顶栏 title；否则顶栏保持原样（title）。
- TAB 数据复用 `portalSites`（`fetchPortalSites` 结果），不新增接口。
- 顶栏左侧结构（view 页）：
  - `<div class="ops-topbar-tabs">` 内每站点一个 `<button class="ops-tab" data-id="<id>">图标 名称</button>`。
  - 当前 `activeSiteId` 对应 TAB 加 `.active`。
- TAB 过多时横向可滚动（`overflow-x:auto`，隐藏滚动条或细滚动条），不换行、不撑高顶栏。

### 3. TAB 切换（同页切 iframe）

- 逻辑放在 view.html（iframe 与 src 计算都在此页）。shell-nav.js 渲染 TAB DOM 后，
  view.html 绑定点击事件；或由 shell-nav.js 暴露回调。**选定**：shell-nav.js 只负责渲染
  TAB DOM + 高亮，切换事件由 view.html 监听（view.html 持有 iframe 与 `isProxyable`/src 计算）。
  - 为让 view.html 能拿到站点列表与 TAB 容器，约定：
    - shell-nav.js 渲染完 TAB 后，`portalSites` 数据通过 `window.OPS_PORTAL_SITES` 暴露给 view.html；
    - TAB 容器有稳定选择器 `.ops-topbar-tabs`，view.html 事件委托监听其中 `.ops-tab` 点击。
- 抽出 `computeSiteSrc(site)`：`isProxyable(site.url) ? "/f/datasource/proxy/<id>/" : site.url`，
  供初始加载与 TAB 切换共用。
- 点 TAB：
  1. 取 `data-id`，从 `OPS_PORTAL_SITES` 找 site；
  2. `frame.src = computeSiteSrc(site)`；重置加载超时探测；
  3. 更新 TAB 高亮（移除旧 `.active`，新 TAB 加 `.active`）；
  4. `history.replaceState(null, "", "/f/datasource/view?id=<id>")` 同步 URL；
  5. 更新 `document.title` 与 `window.OPS_ACTIVE`（保持内部状态一致）。
- 不重载页面、不重渲染 sidebar/topbar。

### 4. 移除「在新窗口打开」

- shell-nav.js：删 `activeSiteURL` 相关的 `openBtnHTML` 及其拼接。
  - 注意：`refreshBtnHTML` 当前也依赖 `activeSiteURL` 存在才渲染。改为：view 页
    （`activeSiteId` 存在）即渲染刷新按钮，不再依赖 `activeSiteURL`（该变量可能随
    「在新窗口打开」一起废弃）。刷新逻辑仍是重载 iframe。
- view.html：删失败浮层 `pv-ov-open` 按钮及其显示/绑定逻辑；`showOverlay` 的 `url` 参数
  相关分支一并简化（浮层只留标题+描述文案）。

### 5. 刷新按钮优化（更明显）

保留刷新按钮，视觉增强，方向（择一，实施时定稿，倾向 a+c）：
- a. 加文字标签「刷新」跟在 ⟳ 图标后（从纯图标方块变成图标+文字的 pill），更易识别。
- b. 用更醒目的主色描边/浅底（hover 已有 accent 底，可默认就带轻微 accent 提示）。
- c. 点击时给 ⟳ 一个短暂旋转动画（`transition`/`@keyframes spin` 0.5s），明确反馈「正在刷新」。
- 约束：不破坏顶栏高度与右侧 gap 布局。

### 6. 无 id 进入 view 页

- view.html：URL 无 `?id=` 时，取 `sites[0]` 作为默认选中（`OPS_ACTIVE` 相应设为
  `datasource:<firstId>`，并 `replaceState` 同步 URL）。
- 无任何站点（`sites` 为空）时才显示空态浮层（文案：暂无关联站点）。

## 涉及文件

| 文件 | 改动 |
|------|------|
| `internal/shell/server/static/shell-nav.js` | 删关联分组、删「在新窗口打开」、顶栏 TAB 渲染+高亮、刷新按钮不再依赖 activeSiteURL、静态入口单项、按需拉站点列表、暴露 `OPS_PORTAL_SITES` |
| `internal/feature/datasource/ui/view.html` | 抽 `computeSiteSrc`、TAB 点击切 iframe、`history.replaceState`、无 id 默认选首站、删失败浮层外链按钮 |
| `internal/shell/server/static/shell.css` | 新增 `.ops-topbar-tabs`/`.ops-tab` 精致样式、刷新按钮增强样式与旋转动画 |
| `internal/shell/server/nav_test.go` / `server_nav_test.go` | 若断言了关联分组结构，同步调整 |

## 测试策略

- 后端：`nav_test.go` / `server_nav_test.go` 若对 `/api/nav` 分组或关联分组有断言，
  确认改动后断言仍成立（关联系统不再来自 `/api/nav`，本就是前端动态拼；核对是否有耦合）。
- 前端为静态 JS/HTML，无单测框架：以手动验证为主（本地 dev 栈 :3000 / ops-site）。
  验证清单：
  1. 非 view 页侧栏出现「🔗 关联系统」单项且无关联分组平铺。
  2. 点入口进 view 页，默认选中第一个站点，顶栏出现精致 TAB。
  3. 点其它 TAB：iframe 内容切换、URL `?id=` 同步、高亮切换、无整页刷新、无侧栏闪烁。
  4. 顶栏无「在新窗口打开」；刷新按钮更明显，点击有旋转反馈且 iframe 重载。
  5. 反代站点（http+IP）与直连站点（https/域名）切换均正确。
  6. 失败/被拒内嵌浮层无「在新标签打开」按钮。
  7. 无任何关联站点时进入 view 页显示空态。

## YAGNI / 非目标

- 不做 TAB 拖拽排序、TAB 关闭、TAB 记忆上次选中（超出当前需求）。
- 不改动关联站点的增删改（数据源设置里的管理）逻辑。
- 不改后端反代实现。
- 不引入前端框架/构建（保持 Go 服务端静态 JS/HTML 现状）。

## 待实施时定稿的小点

- 刷新按钮优化的最终形态（倾向 a 图标+文字 + c 旋转动画）。
- TAB 精致样式的具体尺寸（高度约 26–28px、字号 12–13px、圆角 6px、选中态 accent 底+描边）。
