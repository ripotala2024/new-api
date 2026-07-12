# 关联系统站点 → 侧栏动态菜单 + iframe 承载 设计

- 日期：2026-07-12
- 模块：ops-site / feature/portal + shell/server
- 状态：已批准（brainstorm 三段确认）

## 1. 背景与目标

ops-site 已有 `portal` feature（Title「关联系统」），可 CRUD 站点书签（表 `portal_sites`，字段 `name/url/icon/sort`，明文、无凭据）。当前 portal 仅是「运维」组下一个整页菜单，站点只以表格形式列出，点击 URL 走新标签外链。

目标：把 portal 中配置的每个站点，自动作为独立菜单项挂到侧栏「入口」分组；点击某站点时，主显示区用 iframe 加载该站点地址，形成「一次配置 → 自动成菜单 → 内嵌浏览」的入口聚合体验。

非目标（YAGNI）：不做站点鉴权/凭据透传、不做多标签页、不做全局 iframe 外壳重构、不做站点分类层级。

## 2. 现状约束

- 侧栏由 `internal/shell/server/static/shell-nav.js` 渲染，数据取自 `/api/nav`（server 层 `s.nav`，只含静态挂载的 feature）。每项是整页跳转 `<a href="/f/<id>/">`，**当前无 iframe 主显示区**。
- 分组映射在 `internal/shell/server/group.go`：`featureGroup["portal"] = groupOps`。`groupEntry = "入口"`（order=4）已定义但当前无 feature 映射到它。
- portal 站点数据在 portal 自己的 SQLite（`LocalDB("portal")`），`/api/nav` 在 server 层，两者当前无连接。
- feature 隔离铁律：功能模块不持有跨模块数据；server 层不直读某 feature 的库。

## 3. 方案（前端聚合 + portal 内 view 页）

改动落三处，围绕已有 portal + shell-nav，不改后端 nav 契约、不破坏 feature 隔离。

### 3.1 分组归属（group.go）

`featureGroup["portal"]` 由 `groupOps` 改为 `groupEntry`。其余不动。这样 portal 主菜单落入「入口」分组（order=4，位于 运营 与 运维 之间）。

### 3.2 前端聚合（shell-nav.js）

`render()` 中并行 fetch `/api/nav` 与 `/f/portal/api/sites`。渲染「入口」分组时特殊处理：

- 先渲染 portal 主菜单项（`/f/portal/`，用于站点增删改管理）。
- 其下追加每个站点为子链接：`href = /f/portal/view?id=<id>`，文字为 `icon + " " + name`（icon 空则仅 name）。
- active 高亮约定：view 页设 `window.OPS_ACTIVE = "portal:<id>"`；nav 渲染时若 active 形如 `portal:<id>`，则匹配对应站点子项高亮，同时 portal 主项也可视为选中态。
- 降级：`/f/portal/api/sites` 失败或空数组时，「入口」组只显示 portal 主项，不抛错、不阻塞其余分组渲染。

站点增删改后，刷新页面即重新聚合，无需重启服务。

### 3.3 iframe 承载页（portal 内 view 页）

- 新增 `internal/feature/portal/ui/view.html`（`//go:embed`）。
- portal `feature.go` 的 Mount 增加路由：`r.Handle(http.MethodGet, "/view", f.serveView)`；DB 不可用的降级分支同样注册 view（view 依赖 sites API，API 503 时页面显示提示）。
- 页面结构：`body.ops-shell` + 引入 `shell-nav.js`（注入侧栏/顶栏）+ `<main class="ops-main">` 内一个全屏 iframe。
- view 页 JS：读 URL query `id` → fetch `/f/portal/api/sites` 找到该站点 → 设 `iframe.src = url`、设 `window.OPS_ACTIVE = "portal:<id>"`。

### 3.4 数据流

```
shell-nav.js ──GET /f/portal/api/sites──▶ 站点列表 → 渲染「入口」分组子菜单
   │ 点击站点子项
   ▼
GET /f/portal/view?id=N ──▶ view.html
   │ 再 GET /f/portal/api/sites 定位 id → 取 url
   ▼
iframe.src = url + 失败检测降级
```

## 4. iframe 失败降级

目标站点可能设 `X-Frame-Options: DENY` 或 CSP `frame-ancestors`，内嵌会失败（白屏或错误页）。策略「检测失败 + 新窗口兜底」：

- **超时探测**：设 8s 定时器。iframe `onload` 触发则清除定时器（视为已响应）。超时仍未 onload → 主区覆盖提示浮层：「该站点可能禁止内嵌显示」+「在新标签打开」按钮（`window.open(url)`）。
- **常驻兜底提示条**：X-Frame-Options/CSP 拒绝时多数浏览器仍会触发 onload（加载的是浏览器错误页），超时探测不可靠。故 view 页顶部常驻一条小提示：「加载异常？点此在新窗口打开」，始终可点，不完全依赖超时。
- 提示浮层/提示条都不移除 iframe，用户仍可等待慢加载。

## 5. 错误处理

- view 页无 `id` 或 id 不存在 → 主区显示「站点不存在或已删除」+ 返回管理页（`/f/portal/`）链接。
- sites API 返回 503（DB 不可用）→ 主区显示「站点服务暂不可用」。
- fetch 网络异常 → 与 503 同等处理，显示可读错误。

## 6. 测试（Go 后端，testify）

- `internal/shell/server/group_test.go`：断言 `groupOf("portal") == groupEntry`（新增或改现有断言；同步检查既有分组顺序断言不受影响）。
- `internal/feature/portal/handler_test.go`：新增 `TestServeView` —— `GET /f/portal/view` 返回 200、`Content-Type: text/html`、响应体含 `<iframe` 与 `shell-nav.js` 引用。
- 前端 JS 无单测框架；如需真浏览器验证走 gstack-qa（iframe 加载、降级提示、active 高亮）。

## 7. 影响面与兼容性

- 不改 `/api/nav`、`/api/features` 的 JSON 契约；shell.Feature 接口不变。
- 仅 portal 从「运维」移到「入口」分组，其余 feature 分组不变。
- 已有 portal 管理页（表格 CRUD）保留不变，view 是新增页。
- 无 DB schema 变更（沿用 `portal_sites`）。

## 8. 文件清单

改动：
- `internal/shell/server/group.go`（portal → groupEntry）
- `internal/shell/server/static/shell-nav.js`（聚合站点子菜单 + active 约定）
- `internal/feature/portal/feature.go`（注册 /view 路由 + serveView）
- `internal/shell/server/group_test.go`（分组断言）
- `internal/feature/portal/handler_test.go`（TestServeView）

新增：
- `internal/feature/portal/ui/view.html`（iframe 承载页）
- `internal/feature/portal/ui.go`（追加 embed view.html）
