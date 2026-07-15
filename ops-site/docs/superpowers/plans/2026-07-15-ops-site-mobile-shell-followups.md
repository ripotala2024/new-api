# ops-site 移动端适配 · 残留问题（按页迭代输入）

> 来源：2026-07-15 移动端外壳适配三档宽度巡检（375px / 768px / 1280px，17 个功能页）。以下均为页内内嵌样式问题，本次范围外（spec: 2026-07-15-ops-site-mobile-shell-design.md）。

- [ ] modeltest/index：375px 横向溢出（scrollWidth 536px）。页内 `.layout` 写死 `grid-template-columns: 380px 1fr` 双列，窄屏应折叠为单列（页内加 `@media (max-width:768px){.layout{grid-template-columns:1fr}}` 即可）。

## 巡检说明（非问题，记录备查）

- maintenance 页在本验证实例返回 404（该 feature 未在本实例启用/nav 未含），与本次改动无关；其页面模板已引 shell.css + shell-nav.js，公共适配生效路径与其他页一致。
- datasource 的 operate / upstream / linked 三个子页为 `OPS_EMBED_NO_CHROME` 内嵌 iframe 子文档，不渲染侧栏/顶栏（无汉堡为设计预期）；其宿主页 datasource/index 与 view 已验证正常。
- 768px 档全部页面无横向溢出；1280px 档全部页面汉堡隐藏、侧栏常驻 240px、与改动前渲染一致（PC 零改动验收通过）。
