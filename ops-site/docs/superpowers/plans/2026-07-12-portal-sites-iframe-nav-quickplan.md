# quickplan：关联系统站点动态菜单 + iframe 承载

设计稿：`../specs/2026-07-12-portal-sites-iframe-nav-design.md`

## 做什么
portal 每个站点自动成为侧栏「入口」分组的菜单项；点击后在 portal view 页用全屏 iframe 加载站点地址，含失败降级。

## 改哪些文件
1. `internal/shell/server/group.go` — `featureGroup["portal"]` groupOps → groupEntry。
2. `internal/shell/server/static/shell-nav.js` — 渲染时并行 fetch `/f/portal/api/sites`，把站点作为「入口」组子菜单（href=`/f/portal/view?id=<id>`）；active 约定 `portal:<id>`；fetch 失败降级只显主项。
3. `internal/feature/portal/feature.go` — Mount 两分支均注册 `GET /view` → `serveView`。
4. `internal/feature/portal/ui.go` — 追加 embed `view.html`。
5. `internal/feature/portal/ui/view.html` — 新增：shell-nav 外壳 + 全屏 iframe + 失败检测（8s 超时浮层 + 常驻顶部提示条 + 新窗口兜底）+ 无 id/503 错误提示。
6. `internal/feature/portal/handler_test.go` — 新增 `TestServeView`（GET /view → 200 + html + 含 iframe/shell-nav）。
7. `internal/shell/server/group_test.go` — 断言 `groupOf("portal")==groupEntry`。

## 验证方式
- `cd ops-site && go build ./... && go test ./internal/feature/portal/... ./internal/shell/server/...`
- superpowers-verification-before-completion
