# quickplan — 关联站点 iframe LRU 保活

设计：`docs/superpowers/specs/2026-07-15-portal-sites-iframe-keepalive-design.md`

## 做什么
把 `view.html` 的单 iframe（切 src 重载）改为 iframe 池 + display 显隐切换，LRU 保活最近 5 个。

## 改哪些文件
仅 `internal/feature/datasource/ui/view.html`：

1. HTML（22-28 行）：移除静态 `<iframe id="pv-frame">`，只留 `.pv-frame-wrap` + `#pv-overlay`（iframe 改为动态创建挂到 wrap）。
2. 脚本 iframe 管理段（51-99 行）重写：
   - 新增 `MAX_KEEPALIVE = 5`、`pool = new Map()`、`wrap = 取 .pv-frame-wrap`。
   - `loadSite(site)`：保留 title/OPS_ACTIVE/replaceState/TAB 高亮；命中池→显隐+更新 lastUsed+按 loaded 定浮层；未命中→新建 iframe（setSrc/onload/8s 定时器）+入池+显隐+超限淘汰。
   - `showFrame(id)`：池内目标 display:block，其余 display:none。
   - `evictIfNeeded(currentId)`：超 5 时删 lastUsed 最旧且非 current 的 iframe DOM+出池。
   - 每 iframe 状态 `{frame, lastUsed, loaded, timer}`；超时/onload 用各自 timer 与 loaded。
3. 保留：`isProxyable`/`computeSiteSrc`/fetch 列表/空态/错误态/事件委托切换/默认首站。

## 验证方式（手动，设计 §6 清单）
首切正常 → 切回秒显无重载 → 第6个触发淘汰 → 切回被淘汰重载 → 当前不误淘汰 → 被拒站浮层不误报 → TAB/URL/标题同步。
构建：`cd web && bun run build`（若 view.html 参与打包）或直接跑 ops-site 本地栈目视。
