# 关联系统顶栏 TAB 化 — 内置计划模式 quickplan

- 日期：2026-07-15
- 上游设计：`docs/superpowers/specs/2026-07-15-linked-sites-topbar-tabs-design.md`
- 路径：A 内置计划模式（估 20-30min，纯前端静态文件，不触及高风险面）

## 做什么

关联系统从左侧菜单分组移除，改为「运维」组下静态入口单项；view 页顶栏用精致横向
TAB 展现各站点，同页切 iframe；删「在新窗口打开」与失败浮层外链按钮；保留并增强刷新按钮。

## 改哪些文件

1. `internal/shell/server/static/shell-nav.js`
   - 删 `linkedGroupHTML` 及其在 navHTML 的拼接；不再平铺关联站点。
   - 「运维」组末尾追加静态单项「🔗 关联系统」→ `/f/datasource/view`；`active` 以
     `datasource` 开头时高亮。
   - `render()` 内 `fetchPortalSites()` 改为仅当 `activeSiteId`（view 页）时才拉。
   - 顶栏：`activeSiteId` 存在时渲染 `.ops-topbar-tabs`（每站点一个 `.ops-tab[data-id]`，
     当前站点 `.active`）替换 title；否则保持 title。
   - 删 `openBtnHTML`（在新窗口打开）；刷新按钮改为依赖 `activeSiteId` 而非 `activeSiteURL`。
   - 渲染后 `window.OPS_PORTAL_SITES = portalSites` 暴露给 view.html。

2. `internal/feature/datasource/ui/view.html`
   - 抽 `computeSiteSrc(site)` = `isProxyable(url) ? 反代路径 : url`，初始加载与切换共用。
   - 事件委托监听 `.ops-topbar-tabs` 内 `.ops-tab` 点击 → 切 `frame.src`、重置超时探测、
     更新高亮、`history.replaceState` 同步 `?id=`、更新 `document.title`/`OPS_ACTIVE`。
   - 无 `?id=` 时默认选 `sites[0]`；`sites` 为空才显示空态。
   - 删失败浮层 `pv-ov-open` 按钮及其显示/绑定；`showOverlay` 去掉 url 分支。

3. `internal/shell/server/static/shell.css`
   - 新增 `.ops-topbar-tabs`（flex，overflow-x:auto，不撑高）+ `.ops-tab`（高 26-28px，
     字号 12-13px，圆角 6px，选中态 accent 底+描边）——精致小巧。
   - 增强 `.ops-topbar-refresh`：图标+「刷新」文字 pill，点击 ⟳ 旋转动画（`@keyframes spin` 0.5s）。

## 不改

- 关联站点增删改逻辑、后端反代、`/api/nav`、前端构建方式。
- nav 测试已核实不耦合关联分组，预计无需改。

## 验证方式

- `cd ops-site && go build ./...` 确认无破坏（Go 静态资源嵌入需编译通过）。
- `go test ./internal/shell/...` 跑 nav 相关测试仍绿。
- 手动清单（本地 dev 栈）：入口单项显示 / 默认选首站 / TAB 切换无整页刷新+URL 同步 /
  无「在新窗口打开」/ 刷新按钮更明显且有旋转反馈 / 反代与直连站点均正确 / 浮层无外链按钮 /
  无站点空态。
