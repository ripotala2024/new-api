# 关联系统：全局顶栏 TAB + 承载页全量保活 — 设计

- 日期：2026-07-27
- 范围：ops-site 外壳 `shell-nav.js` + `datasource` feature 的关联系统承载页与反代
- 前置阅读：`2026-06-15-ops-site-shell-design.md`（架构权威）、`2026-07-12-portal-sites-iframe-nav-design.md`（关联系统承载页）、`2026-07-18-ops-system-datasource-design.md`（运维系统同构数据源）、`docs/superpowers/plans/_shared-contract.md`

## 一句话验收

任何 feature 页顶栏都能直接看到并点进各关联系统（有 `datasource` 权限时）；在关联系统承载页内部切换 9 个站点，点过一次之后互切永不重载。

## 背景与问题诊断

原始诉求两条：

1. 有关联系统权限的账号，顶栏默认显示各关联系统按钮，不必先进关联系统承载页才看得到。
2. 关联系统加本地长效缓存，离开后再次进入可快速显示，除非点刷新才清缓存重进。

排查后确认「慢 / 缓存不生效」是三个独立原因叠加，其中两个与 HTTP 缓存无关：

| # | 现象 | 真实原因 | 证据 |
|---|---|---|---|
| 1 | 「不是每个系统都生效」 | iframe 保活池上限比站点数少，切到第 6 个开始 LRU 淘汰 | `ui/view.html` `MAX_KEEPALIVE = 5`；`ds_linked_sites` 有 9 条 `category=linked` 且 `enabled=1` |
| 2 | 「过一会儿再进去又重新加载」 | ops-site 是多页应用，iframe 池是 `view.html` 文档内的 JS 变量 `pool`，离开承载页整页跳转即文档销毁，池全灭 | `shell-nav.js` 侧栏项是 `<a href>` 整页跳转；`pool` 是 `view.html` IIFE 内局部 Map |
| 3 | 首次进入本身慢 | 上游站点 TTFB 本就 1.6~2.4s，HTML 为 `cache-control: no-cache`；http+IP 站点多走一次服务端反代且反代无条件禁压缩 | curl 实测：`api.lingmiaoai.com` ttfb 1.63s、`kiro.tokengateway.top` ttfb 2.31s / total 2.37s；`linked_proxy.go:165` 无条件 `Del("Accept-Encoding")` |

关键结论：**HTTP 缓存层怎么调都无法达成诉求 2 的「离开再回来秒显」**。要 iframe 不重载，iframe DOM 必须不被销毁；要 DOM 不被销毁，承载文档必须不被销毁。bfcache 不可控、Service Worker 保不住 DOM。真正的根治手段是外壳 SPA 化。

因此本设计**只做 Step 1 止血**（不动横切架构），Step 2 形态记录备查、不在本次实施范围。节奏由用户确认：先 Step 1，验完再评 Step 2。

## 非目标

- 不做外壳 SPA 化（Step 2，另立 spec）。
- 不改后端权限模型、不新建权限实体。
- 不改 `ds_linked_sites` 表结构、不改 `/f/datasource/api/linked/sites` 响应契约。
- 不预加载站点：iframe 仍只在用户首次点击该站点时创建。
- 不做主动探活、不引入新的周期 job。

---

## 第 1 部分：需求 1 — 顶栏关联系统按钮常驻

### 权限判定（零后端改动）

关联站点的访问权限就是 `datasource` feature 的权限（`server.go` 鉴权闸门对 `/f/datasource/*` 走 `PermLevel(user, "datasource")`）。`/api/nav` 已把每项 `level` 下发前端，`shell-nav.js` 的 `OpsPerm` 已缓存该 map。

判据：`OpsPerm.level("datasource")` 非空 ⇒ 该账号有关联系统权限 ⇒ 渲染顶栏 TAB。

理由：不新建权限实体符合铁律「多数需求只该新增/改一个 Feature」，也与既有 `datasource-monitor` 虚拟项复用 `datasource` level 的做法一致。

### 顶栏左侧三态

改 `shell-nav.js` `render()` 中的 `tabsHTML`。现状是 `isPortalPage ? TAB : title` 二选一，改为：

| 页面 | 顶栏左侧 | 说明 |
|---|---|---|
| 承载页 `/f/datasource/view`（`OPS_ACTIVE` 前缀 `linked-sites`） | 仅 TAB | 现状不变。该页 title 本就是站点名，与 TAB 高亮冗余 |
| 其它 feature 页 + 有 `datasource` 权限 | title + 竖分隔线 + TAB | title 必须保留，否则用户在日志聚合页只看到一排站点按钮、不知身处何页 |
| 无 `datasource` 权限 | 仅 title | 现状 |
| 运维系统承载页 `/f/datasource/ops-view`（前缀 `ops-sites`） | 仅 title | 现状不变，该页是卡片网格、`renderTabs: false` |

非承载页的 TAB **不带 `active` 高亮**（当前不在任何站点上下文中）。

### 渲染范围：只渲染 linked

全局顶栏只渲染 `category=linked` 且 `enabled !== false/0` 的站点。不渲染 `ops`：

- `ops` 类站点当前全部 `enabled=0`；
- `ops` 承载页语义是卡片网格而非 TAB（`PORTALS` 里 `renderTabs: false`）；
- 两类混进同一排按钮会让「关联系统 / 运维系统」的分类语义糊在一起。

`ops-view` 页行为完全保持现状。

### 点击行为分叉

- **承载页内**：TAB 点击由 `view.html` 已注册的 document 级 click 委托接管，走 `loadSite()` 做池内显隐，不跳转（现状）。
- **非承载页**：由 `shell-nav.js` 绑定 click，整页跳 `/f/datasource/view?id=<id>`。

避免双重绑定的判据：`shell-nav.js` 仅在 `!isPortalPage` 时绑定跳转委托，承载页一律不绑。两条路径互斥、无交叉。

### 数据来源

非承载页也需要站点列表才能渲染 TAB。走与承载页同一份 localStorage 长效缓存（见第 2 部分 2.2），命中缓存则同步渲染、零请求；未命中则后台 fetch `/f/datasource/api/linked/sites?category=linked` 后补渲染。非承载页的 TAB 是辅助导航，晚 100ms 出现可接受，不阻塞页面主体。

### 样式

`.ops-topbar-tabs` 已存在（`shell.css` 起 59 行，已支持横向滚动且不撑高顶栏）。本次新增：

- title 与 TAB 并排时的竖分隔线与间距；
- 收缩规则：窄屏优先压缩 TAB 区（`min-width: 0` + `overflow-x: auto`），title 不换行不压缩（`flex-shrink: 0` + `white-space: nowrap`）；
- ≤768px 汉堡按钮已占位，需确认三者并排不换行、不撑破 `--topbar-h`。

---

## 第 2 部分：需求 2 Step 1 — 承载页全量保活 + 消除串行等待

### 2.1 池上限提到全量（对症痛点 1）

`view.html` 的 `MAX_KEEPALIVE = 5` 改为按可见站点数动态取值：`Math.max(5, visible.length)`。

这**不等于预加载**：`createFrame()` 仍只在首次点击该站点时调用，因此只有用户实际点过的站点占内存。9 个站点全点过才有 9 个 iframe，此后互切永不重载。

`ops-view.html` 若有同类池逻辑同步处理；若为卡片网格无池则不动。

### 2.2 站点列表 localStorage 长效缓存

- key：`ops-portal-sites:<category>`
- value：`{ sites: [...], ts: <epoch ms> }`
- 无 TTL（长效，符合「本地长效缓存」诉求），仅由刷新按钮显式清除

进页流程从串行改为「同步渲染 + 后台校准」：

```
同步读 localStorage
  ├─ 命中 → 立即渲染 TAB + 立即 createFrame(目标站点) 赋 src
  └─ 未命中 → fetch → 渲染 → createFrame
        ↓（命中分支并行进行）
   后台 fetch 校准 → 列表有变则重渲染 TAB；已建的 iframe 一律不动
```

真收益不是省那次 API 往返（本地 Go 服务约 10ms），而是 iframe 的 `src` 能在 DOM ready 当刻赋值，而非等一个 `await`——上游 TTFB 本就 1.6~2.4s，越早发起越好。

容错：读写 localStorage 失败静默降级为直接 fetch，沿用 `readCollapsed()` / `writeCollapsed()` 的 try-catch 写法。缓存结构不符合预期（非数组、缺字段）同样按未命中处理。

后台校准发现列表变化时只重渲染 TAB，不销毁已建 iframe——用户正在浏览的站点不能因为后台校准而重载。若当前站点已从列表中消失（被删/下线），保留其 iframe 显示，仅 TAB 不再列出，与现有「带 id 可精确命中下线站点」的兼容策略一致。

### 2.3 刷新按钮语义

保持「只刷当前站点」：`OPS_REFRESH_ACTIVE` 沿用挂 `_r` 时间戳强制回源的现有实现，同时清除 `ops-portal-sites:<category>` 缓存并重新 fetch 站点列表。

**不清整池**：清整池会把其它 8 个站点的登录态和滚动位置一起冲掉，代价远大于收益。用户已确认此语义。

非承载页的顶栏当前不显示刷新按钮（`refreshBtnHTML` 仅 `isPortalPage` 时渲染），本次不改——非承载页无 iframe 可刷。

### 2.4 反代收窄禁压缩范围

`linked_proxy.go` 的 `Rewrite` 中 `pr.Out.Header.Del("Accept-Encoding")` 目前无条件生效，目的是让 `rewriteHTML` 能读明文注入 `<base>` 与 runtime patch 脚本。但它对 JS / CSS / 字体等静态资源同样生效，白丢 gzip。

改为：仅当请求的 `Accept` 头包含 `text/html` 时才删除 `Accept-Encoding`；其余请求保留客户端原始 `Accept-Encoding`，静态资源恢复压缩传输。

`rewriteHTML` 已按 `Content-Type` 判 `text/html` 后才处理，因此非 HTML 响应即使带 gzip 也会原样透传，与新逻辑自洽。

影响面：仅 http+IP 的 5 个反代站点（中国主站 / 国际主站 / 中国CCH / 国际CCH / CPA号池），它们恰好是实测最慢的一批（curl ttfb 5~7s，其中含连接受阻）。

**已知风险（明确声明）**：这是反代行为变更。`linked_proxy_test.go`（28KB）会全量跑，但真实站点的资源加载只能对个别站点做浏览器实测，无法保证 14 个站点全无回归。若实测发现某站点异常，回退方案是恢复无条件 `Del`，仅保留 2.1~2.3（三者与反代无关，可独立生效）。

---

## 第 3 部分：Step 1 的明确局限与 Step 2 形态

### Step 1 做不到什么

离开承载页去其它 feature 页、再回来，iframe **仍然全部重载**。这是多页架构的物理约束，Step 1 不解决，不做任何变通承诺。

诉求 2 原文「离开关联系统前往其它页面，再次进入也可以快速显示」在 Step 1 只能部分满足：静态资源命中浏览器 HTTP 缓存（`max-age=604800`）因此视觉上比冷启快，但 HTML 文档必然回源（上游下发 `no-cache`）、登录态之外的页面内状态与滚动位置不保留。

验收时若「在关联系统内部切站秒开」已满足实际使用，Step 2 可以不做。

### Step 2 形态（记录备查，不在本次范围）

新增常驻 `shell.html` 持有侧栏 + 顶栏，内容区为 iframe：

- ops-site 自有 feature 页进内容区 iframe，复用已存在的 `OPS_EMBED_NO_CHROME` 机制（`datasource` 的 `operate` / `upstream` / `linked` / `ops-linked` 四个子页已经这么跑，非新机制）
- 保活范围（用户已选定）：**只保活外部站点（linked + ops），feature 页切走即卸**——本地 Go 服务重载很快，内存可控
- 侧栏点击不再整页跳转，关联站点 iframe 永久保活直到点刷新

Step 2 必须处理的硬骨头：

1. 深链与 URL 同步（顶层 `history.pushState` + 路径解析，保证刷新/收藏/分享可用）
2. 子页 401 冒泡到顶层跳 `/login`（否则会在 iframe 里套一个登录页）
3. 刷新按钮语义分叉（刷 feature 页 vs 刷关联站点）
4. 窄屏抽屉导航在常驻壳下重做
5. `OpsPerm` 由各子页自行拉 `/api/nav` 改为顶层下发

这属于铁律 3 所说的「改外壳横切代码」，需充分理由——需求 1 与需求 2 本质都是外壳职责，理由成立，但应在 Step 1 验证后单独立项。

---

## 变更文件清单

| 文件 | 改动 |
|---|---|
| `internal/shell/server/static/shell-nav.js` | 顶栏三态渲染；非承载页 TAB 渲染 + 跳转委托；站点列表 localStorage 缓存读写（供两处复用） |
| `internal/shell/server/static/shell.css` | title + TAB 并排的分隔线、间距、窄屏收缩规则 |
| `internal/feature/datasource/ui/view.html` | `MAX_KEEPALIVE` 动态化；同步读缓存后立即建 frame + 后台校准；刷新时清站点列表缓存 |
| `internal/feature/datasource/linked_proxy.go` | `Del("Accept-Encoding")` 收窄为仅 HTML 请求 |

后端 Go 仅 `linked_proxy.go` 一处，无 DDL、无新 job、无 API 契约变更。

## 测试计划

### 自动化

- `go test ./...`（ops-site module），重点关注 `linked_proxy_test.go`、`nav_test.go`、`server_nav_test.go`
- 新增 `linked_proxy` 表测试：断言 `Accept: text/html` 请求的出站 `Accept-Encoding` 被删除、非 HTML 请求（`Accept: */*`、`Accept: text/css`）保留客户端原值。这是本次唯一有服务端行为契约的改动，值得直接测。

前端为 vanilla 内嵌 JS、无构建链与测试框架，不为其新建测试基建；前端行为走真浏览器验证。

### 真浏览器验证（走 agent-browser，不靠读代码推断）

1. 依次点满 9 个 linked 站点，再回切前 3 个 → Network 面板确认无新文档请求（保活生效）
2. 任一非承载页（如日志聚合）→ 确认顶栏同时出现 title 与 TAB，点 TAB 正确跳 `/f/datasource/view?id=<id>` 且落到对应站点
3. 用只读账号 / 无 `datasource` 权限账号登录 → 确认顶栏无 TAB、无报错
4. 窄屏 375px → 确认汉堡 + title + TAB 并排不撑破顶栏，TAB 区可横向滚动
5. 点刷新 → 确认仅当前站点回源（其它 iframe 无新请求），站点列表缓存被清并重新 fetch
6. 关联系统页硬刷新（Cmd+R）→ 确认 localStorage 命中路径下 TAB 与首站 iframe 正常

### 反代压缩验证

对某个 http+IP 反代站点下的静态资源执行 `curl -H 'Accept-Encoding: gzip' -I '<反代URL>/assets/xxx.js'`，确认响应带 `content-encoding: gzip`；同时对该站点 HTML 入口确认 `<base>` 与 runtime patch 脚本仍被正确注入（注入失效会直接导致 SPA 白屏，是这条改动的主要回归风险）。
