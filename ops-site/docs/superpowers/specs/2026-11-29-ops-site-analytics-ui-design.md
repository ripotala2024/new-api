---
featureRef: FEAT-ops-site-analytics-ui
title: ops-site 前端按分析站方式重构（外层框架、公共组件、首批原生页面）
behavior:
  - "B-1: 登录后的 /app/ 外层框架采用分析站视觉语言：深色侧栏、teal 强调色、白色吸顶顶栏与面包屑、页头标题区"
  - "B-2: 侧栏按 /api/nav 的分组与顺序展示导航；点击切换内容区时不重载整页，浏览器前进后退恢复对应页面，地址 hash 沿用现有格式"
  - "B-3: 首批 5 个页面在内容区以原生 React 渲染，不使用 iframe；其余导航项继续用 iframe 承载旧页面，关联系统 TAB、刷新与视口模式保持现有行为"
  - "B-4: 每个原生页面保留其对等清单中记录的数据、筛选、操作、文案与状态，偏差只限本规格列出的条目"
  - "B-5: 直接访问 5 个迁移页面的旧地址（含钉钉告警的 /f/errmon/detail?event=<id>）时，重定向到外层框架中的对应原生页面并保留查询参数"
  - "B-6: 原生页面使用统一的 toast、确认框、告知框与表单弹窗"
  - "B-7: 外层框架每 5 分钟及页面重新可见时保活会话；会话失效跳转登录页并带回跳地址；退出登录后进入登录页"
  - "B-8: 窄屏下侧栏改为抽屉，底部显示最多 4 个常用入口；原生页面在 390px 宽度下可用且整页无横向溢出"
  - "B-9: 未迁移的旧页面（iframe 内或直接访问）外观保持不变"
rules:
  - "R-1: 页面站点下拉只切换目标站点，不跨站合并数据（铁律 6）"
  - "R-2: 新代码不使用原生 alert/confirm/prompt；确认框的遮罩点击与 ESC 不关闭，不可逆操作使用危险样式（铁律 11）"
  - "R-3: 承载用户输入的表单弹窗不能通过遮罩点击或 ESC 关闭，只能通过取消或右上角关闭键；纯展示型弹窗与抽屉可以（铁律 12）"
  - "R-4: 不改变任何后端 JSON API 的路径、参数、请求体与响应结构；原生页面调用与旧页面相同的接口"
  - "R-5: 写操作仅对该功能 level=write 的账号可用；datasource-monitor 继承 datasource 的 level；服务端 RBAC 照常生效"
  - "R-6: 视觉 token 与组件形态以分析站 90b89eb0c 为准；不引入 UI 组件库、路由库或数据请求库；图标为内联 SVG"
  - "R-7: SPA 产物与旧页样式层分别构建并经 Go embed 提供；提交的产物可直接 go build；运行镜像不含 Node"
  - "R-8: 5 个迁移页面只保留一套实现，旧 HTML/JS 删除"
states:
  - "S-1: 外层框架启动：加载导航中 → 就绪；导航失败 → 错误态（可重试）；导航接口 401 → 跳转登录"
  - "S-2: 原生页面数据：首次加载显示骨架；刷新时保留旧数据并显示轻量刷新状态；空数据显示业务空状态；失败显示可重试错误，已有数据保留"
  - "S-3: 路由解析：hash 命中原生页面 → 原生视图；命中其余导航项 → iframe；为空或不可访问 → 第一个可访问导航项；无任何可访问项 → 无权限提示"
permissions:
  - "P-1: 登录的运维账号只看到 /api/nav 返回的功能；level=read 时可查看但写控件禁用或隐藏，level=write 时可执行写操作"
  - "P-2: 超管额外看到「系统管理」分组，/admin/ 继续以 iframe 打开"
  - "P-3: 无某功能权限的账号访问其旧地址时仍由服务端返回 403，重定向不绕过 RBAC"
exceptions:
  - "E-1: 原生页面接口失败时显示错误横幅与重试，已有数据不清空"
  - "E-2: 任一请求返回 401 时跳转 /login?expired=1&return=<当前地址>"
  - "E-3: 写操作返回 403 或其他错误时提示失败原因，界面数据保持原状"
  - "E-4: 导航接口失败时显示整页错误与「重试」"
  - "E-5: iframe 中的旧页落到 /login 时，顶层跳转登录页并带回跳地址"
  - "E-6: iframe 中的旧页跳到已迁移页面（外层框架被加载进 iframe）时，顶层改为打开该地址，不出现嵌套框架"
  - "E-7: 提交中的写操作按钮禁用，重复点击不重复提交；过期请求的响应不覆盖较新的结果"
acceptance:
  - "AC-1: [B-1][R-6] 外层框架视觉与分析站一致（PC 1440 与移动 390 截图）"
  - "AC-2: [B-2][S-3] 导航分组顺序、无重载切换、前进后退与旧 hash 链接（浏览器脚本）"
  - "AC-3: [B-3] 5 个原生页面无 iframe，其余导航项仍为 iframe（浏览器 DOM 检查）"
  - "AC-4: [B-4][R-4] 各页对等清单的关键项逐项通过（浏览器走查 + 网络记录）"
  - "AC-5: [B-5][P-3] 旧地址重定向与事件详情深链（Go 测试 + 浏览器）"
  - "AC-6: [B-6][R-2] 确认框遮罩与 ESC 不关闭，危险样式（浏览器）"
  - "AC-7: [R-3] 表单弹窗遮罩与 ESC 不关闭（浏览器）"
  - "AC-8: [R-5][P-1] 只读账号写控件不可用（浏览器，只读角色）"
  - "AC-9: [B-7][E-2][E-5] 会话失效跳转登录并带回跳（浏览器）"
  - "AC-10: [B-8] 390px 抽屉、底部入口、无整页横向溢出（浏览器）"
  - "AC-11: [B-9] 旧页截图前后无可见差异（浏览器截图对比）"
  - "AC-12: [R-7][R-8] 构建、静态扫描、样式层检查与 Go 测试通过（命令输出）"
  - "AC-13: [R-1] 站点下拉切换只改变请求的 station 参数（浏览器网络记录）"
  - "AC-14: [E-1][E-3][S-2] 接口失败保留数据并可重试；写失败提示原因（浏览器拦截请求）"
  - "AC-15: [E-6] iframe 内跳转迁移页面时跳出到顶层（浏览器）"
  - "AC-16: [E-7] 写操作提交中按钮禁用（浏览器）"
docsImpact: readme
contractVersion: dev-spec/v1
---

# ops-site 前端按分析站方式重构：Feature Spec

## Outcome and scope

结果：运维人员打开 ops-site 时看到与分析站一致的界面；首批 5 个高频页面由原生 React 渲染，不再依赖 iframe 中的 vanilla HTML；为以后嵌入分析站、检测站准备一致的外层框架。

角色：运维账号（read / write）、超管、钉钉告警接收者（见发现记录 Actors and Context）。

范围内：

- 外层框架：侧栏、顶栏、页头、移动端抽屉与底部入口、内容区路由、iframe 兼容承载。
- 公共组件：按钮、面板、徽标、输入与选择、数据表、指标卡、空状态、错误横幅、加载与骨架、分页、弹窗、抽屉、确认框、toast、站点选择、图标。
- 首批原生页面（下称「迁移页面」）：

| 页面 | 导航 id | 旧地址 | 对等清单 |
|---|---|---|---|
| 渠道健康 | `dashboard` | `/f/dashboard/` | [dashboard.md](2026-11-29-ops-site-analytics-ui-parity/dashboard.md) |
| 报错监控（列表、事件详情、日志抽屉） | `errmon` | `/f/errmon/`、`/f/errmon/detail?event=<id>` | [errmon.md](2026-11-29-ops-site-analytics-ui-parity/errmon.md) |
| 延迟预警 | `latmon` | `/f/latmon/` | [latmon.md](2026-11-29-ops-site-analytics-ui-parity/latmon.md) |
| 用户余额监控 | `userbalance` | `/f/userbalance/` | [userbalance.md](2026-11-29-ops-site-analytics-ui-parity/userbalance.md) |
| 渠道余额监控 | `datasource-monitor` | `/f/datasource/monitor` | [channel-balance.md](2026-11-29-ops-site-analytics-ui-parity/channel-balance.md) |

非目标：分析站与检测站的嵌入入口（OQ-2）；`/admin`、`/login` 与其余旧页面迁移；后端接口改动；钉钉原生小程序；Web 与小程序共享 token 文件（11-21 设计 §5.1，未实现，本次不做）。

成功信号：AC-1 至 AC-16 全部 PASS；迁移页面的对等清单无未解释的缺失项。

## Traceability

- 发现记录：[2026-11-29-ops-site-analytics-ui-discovery.md](2026-11-29-ops-site-analytics-ui-discovery.md)；未决问题：[2026-11-29-ops-site-analytics-ui-open-questions.md](2026-11-29-ops-site-analytics-ui-open-questions.md)。
- 用户决定：D1 范围、D2 分析站方式、D3 删除旧页并重定向、D4 其余旧页不换配色、D5 分析站基线（见发现记录 Decisions）。
- ops-site 源码：`aa3c8f384d792252450fdfdaf710354bbd05d750`（外壳 `web/src/main.tsx`、`internal/shell/server/server.go`、`static/shell-nav.js`、`static/shell-table.js`、`scripts/build.sh`、`Dockerfile`）。
- 分析站视觉基线：`github-private/feat/ranking-duckdb-lab` 的 `90b89eb0c1bb57018c54eeceed95c3b434443572`（`analytics-site/web/src/main.tsx`、`style.css`）。
- 架构与规则：`docs/superpowers/specs/2026-06-15-ops-site-shell-design.md`（外壳架构）、`docs/superpowers/specs/2026-11-21-ops-site-tailwind-dingtalk-design.md`（SPA 迁移方向）、`ops-site/CLAUDE.md` 铁律 5、6、11、12。
- 对等清单：`2026-11-29-ops-site-analytics-ui-parity/*.md`，记录 aa3c8f384 时旧页面的实际行为，作为 B-4 的证据。

## Behavior

- **B-1**：外层框架的配色、字体、侧栏、顶栏、页头与组件形态对齐分析站基线：侧栏底色 `#101e31`、选中项 teal 高亮与右侧竖条、分组小标题、白色半透明吸顶顶栏、面包屑「运管平台 / 页面名」、页头标题区。品牌文案保持「运管平台」。
- **B-2**：侧栏数据来自 `/api/nav`，保留服务端的分组与顺序，以及现有的「关联系统」「运维系统」入口注入。点击导航只更新内容区。地址 hash 继续使用 `#` + `encodeURIComponent(path)`，旧格式与未编码格式都能解析。
- **B-3**：迁移页面渲染为原生组件。其余导航项沿用现有 iframe 承载：视口模式页面（关联系统、数据源设置、运维系统、性能压测、移动端监控页）、普通页面的高度同步、关联系统站点 TAB 与刷新。
- **B-4**：迁移页面以对等清单为行为基线：相同的接口与参数、字段与格式化、筛选与默认值、持久化键、轮询间隔、操作与提示文案。视觉按 B-1 重做。允许的偏差：布局改用分析站的面板、指标卡与表格样式；移动端分段条与卡片列表改用新组件实现，信息与操作不减少。
- **B-5**：`GET /f/dashboard/`、`/f/errmon/`、`/f/errmon/detail?event=<id>`、`/f/latmon/`、`/f/userbalance/`、`/f/datasource/monitor` 返回重定向到 `/app/#<编码后的原路径与查询串>`。外层框架打开对应原生页面；事件详情打开指定事件，侧栏高亮「报错监控」，面包屑为「运管平台 / 报错监控 / 事件详情」。
- **B-6**：toast 显示成功、错误、提示三类；确认框返回是否确认；告知框单按钮；表单弹窗带标题与关闭键。原生页面只通过这些组件给出反馈。
- **B-7**：沿用现有保活与退出行为：`GET /api/session/keepalive` 每 5 分钟及页面重新可见时调用；返回 401 时跳转 `/login?expired=1&return=<当前地址>`；退出调用 `POST /logout` 后进入 `/login`。
- **B-8**：小于 1024px 时侧栏隐藏，菜单键打开抽屉，点遮罩或导航项关闭。小于 768px 时显示底部入口，优先取渠道健康、报错监控、渠道余额监控、用户余额监控中可访问的项，不足 2 个时取前 4 个导航项。宽表格在自身容器内横向滚动或按对等清单显示卡片。
- **B-9**：旧页面引用的 `/static/tailwind.css` 由与现在相同的样式源生成，新框架的 token 与元素样式不进入该文件。

## Rules

- **R-1**：迁移页面的站点下拉沿用旧页的取数接口与默认选中规则；切换只改变后续请求的 station 参数。
- **R-2**：确认框只能通过「取消」「确认」按钮关闭；遮罩点击与 ESC 被吞掉；删除等不可逆操作使用危险样式按钮。
- **R-3**：表单弹窗关闭方式只有取消按钮与右上角关闭键；展示型弹窗与日志抽屉可通过遮罩或 ESC 关闭。
- **R-4**：功能包内只改变页面 HTML 的提供方式（改为重定向）并删除旧静态资源；`/f/<id>/api/...` 的处理函数不变。
- **R-5**：写控件可用性取自 `/api/nav` 中对应项的 `level`；接口返回 403 时按 E-3 提示。
- **R-6**：依赖只保留 react、react-dom 与现有构建工具；颜色、圆角、阴影、字号沿用分析站 token：ink `#172538`、muted `#68788c`、line `#e2e8f0`、accent `#126f68`、shell `#101e31`、背景 `#f3f6fa`、根字号 14px。
- **R-7**：构建输出两个样式产物：SPA 自身样式进入 `static/app/assets/`，旧页样式层输出为 `static/tailwind.css`；`scripts/build.sh` 与 Dockerfile 产出相同布局；`scripts/check_tailwind_layer.sh` 继续通过。
- **R-8**：迁移页面的旧 `ui/` 文件与对应 `go:embed` 删除；依赖旧 HTML 结构的 Go 测试改为断言重定向。

## States and transitions

- **S-1**：`loading-nav` → `ready`（导航返回 200）；`loading-nav` → `nav-error`（非 2xx 或网络错误，显示「运管平台加载失败」与「重试」）；`nav-error` → `loading-nav`（点重试）；任一状态收到 401 → 跳转登录。
- **S-2**：`initial-loading`（骨架）→ `ready` / `empty` / `error`；`ready` → `refreshing`（保留数据，显示轻量状态）→ `ready` / `error-with-data`（显示错误横幅，数据保留）。
- **S-3**：hash 变化或导航点击时重新解析；解析结果不在可访问导航中时回到第一个可访问项；导航为空时显示「当前账号没有可访问的功能」。

## Permissions

- **P-1**：迁移页面读取对应导航项的 `level`。`read`：写按钮禁用并提示无写权限，或按对等清单隐藏；`write`：可执行写操作。
- **P-2**：只有超管的 `/api/nav` 包含「系统管理」分组；`/admin/` 继续以 iframe 打开，侧栏底部显示账号类型（超级管理员或运维账号，依据是否存在该分组）。
- **P-3**：重定向处理器挂在原 Feature 前缀下，请求先经过现有登录与 RBAC 网关。

## Exceptions and recovery

- **E-1**：错误横幅显示接口返回的错误信息，没有信息时显示 HTTP 状态；提供「重试」。
- **E-2**：401 处理由公共请求层统一完成，保留当前 hash 作为回跳地址。
- **E-3**：写操作失败时 toast 显示失败原因，列表与表单内容不变；表单弹窗保持打开，已填数据不丢。
- **E-4**：见 S-1。
- **E-5**：沿用现有 iframe `onLoad` 检查。
- **E-6**：iframe 加载完成后若其路径位于 `/app/`，顶层导航到该 iframe 的完整地址。
- **E-7**：写请求进行中按钮禁用；列表查询按序号丢弃过期响应。

## Acceptance criteria

验证环境：worktree 构建的 ops-site 二进制，`.env` 与 `data/` 使用主 checkout 的副本（OQ-4）；写操作只在副本上执行。浏览器证据用 Chromium（Playwright），PC 视口 1440×900，移动视口 390×844。

- **AC-1** [B-1][R-6]：Given 已登录，When 打开 `/app/`，Then 侧栏背景为 `#101e31`、当前项 teal 高亮、顶栏显示「运管平台 / 页面名」；PC 与移动截图与分析站外层框架截图并排对比，配色与组件形态一致。证据：截图。
- **AC-2** [B-2][S-3]：Given 已登录，When 依次点击 3 个导航项再按浏览器后退，Then 侧栏分组与 `/api/nav` 一致；切换期间页面未重载（`window` 上预置的标记仍在）；后退回到上一项。打开旧格式 `#%2Ff%2Ferrmon%2F` 与未编码 `#/f/errmon/` 都进入报错监控。证据：浏览器脚本。
- **AC-3** [B-3]：Given 已登录，When 依次打开 5 个迁移页面，Then 内容区不存在 `iframe`；打开「渠道管理」时内容区为加载 `/f/channel/` 的 iframe。证据：浏览器 DOM 检查。
- **AC-4** [B-4][R-4]：Given 数据副本中有站点与事件数据，When 按各对等清单的「验收要点」逐项操作，Then 显示的字段、文案、默认筛选与请求的接口参数与清单一致。证据：浏览器走查记录与网络请求日志。
- **AC-5** [B-5][P-3]：Given 已登录，When 请求 6 个旧地址，Then 返回 302，`Location` 为 `/app/#` 加编码后的原路径（含 `event` 参数）；浏览器打开 `/f/errmon/detail?event=<存在的 id>` 后显示该事件详情。无权限账号请求 `/f/errmon/` 仍得到 403。证据：Go 测试与浏览器。
- **AC-6** [B-6][R-2]：Given 有写权限，When 打开一个删除类确认框并点击遮罩、按 ESC，Then 确认框仍在；点「取消」后无请求发出；确认按钮为危险样式。证据：浏览器。
- **AC-7** [R-3]：Given 有写权限，When 打开新增或编辑类表单弹窗并填写内容，点击遮罩、按 ESC，Then 弹窗仍在且内容保留；点右上角关闭键后弹窗关闭。证据：浏览器。
- **AC-8** [R-5][P-1]：Given 副本中某账号对 5 个功能均为 read，When 打开各页面，Then 所有写操作控件不可用。证据：浏览器（只读角色）。
- **AC-9** [B-7][E-2][E-5]：Given 已登录，When 删除会话 cookie 后触发保活或任一请求，Then 跳转到 `/login?expired=1&return=...`，登录后回到原页面。证据：浏览器。
- **AC-10** [B-8]：Given 390×844 视口，When 打开每个迁移页面，Then `document.documentElement.scrollWidth` 不大于视口宽度；菜单键打开抽屉、点遮罩关闭；底部显示 2 到 4 个入口。证据：浏览器截图与数值。
- **AC-11** [B-9]：Given 改动前后两个构建，When 截取「渠道管理」与「数据源设置」两个旧页面（直接访问与 iframe 内各一次），Then 改动前后像素差异为 0 或仅出现在动态数据区域。证据：截图对比。
- **AC-12** [R-7][R-8]：Given worktree，When 执行 `scripts/build.sh` 中的全部步骤与 `go test ./...`（ops-site 模块），Then 全部通过；`git grep` 找不到迁移页面旧 `ui/` 文件的引用。证据：命令输出。
- **AC-13** [R-1]：Given 至少 2 个站点，When 在迁移页面切换站点，Then 后续请求只改变 station 参数，页面只显示所选站点的数据。证据：网络记录。
- **AC-14** [E-1][E-3][S-2]：Given 页面已有数据，When 拦截下一次列表请求返回 500，Then 显示错误横幅、原数据保留，点「重试」恢复；拦截写请求返回 403 时 toast 显示原因且数据不变。证据：浏览器请求拦截。
- **AC-15** [E-6]：Given 打开一个 iframe 旧页，When 让 iframe 跳转到 `/f/errmon/`，Then 顶层地址变为报错监控原生页面，页面中不存在嵌套侧栏。证据：浏览器。
- **AC-16** [E-7]：Given 有写权限，When 提交一个写操作并在响应前再次点击，Then 只发出一次请求。证据：浏览器网络记录（延迟响应）。

## Prototype contract

- 视觉基线：分析站 `90b89eb0c` 的运行界面与源码（用户指定，D2）。本次不另做原型。
- 交互基线：旧页面 `aa3c8f384` 的行为，由对等清单记录（D3）。
- 平台范围：`pc` 与 `mobile-web` 在范围内；`dingtalk-mini-program` 不在范围（小程序只调用 JSON API，R-4 保证不受影响）；`wechat-mini-program` 不适用。
- 若对等清单发现旧页面某状态在分析站中没有对应组件（例如移动端分段条），按 B-4 允许的偏差用新组件实现同等信息与操作，并在交付记录中列出。

## Architecture contract

- Feature 接口与 `/f/<id>/` 前缀不变（铁律 5）；外壳只增加通用能力：重定向辅助函数、SPA 路由与组件。
- 站点寻址仍经各 Feature 的 `/api/stations` 或 `/api/stations` 外壳接口（铁律 6）。
- 与 11-21 设计的差异：该设计 §4.1 列出 TanStack Router/Query 与 Zod；本规格按用户要求沿用分析站做法不引入这些库（A1，OQ-3）。§4.4 的「刷新深链由 Go 返回 SPA 入口」由 B-5 的重定向满足。§4.5 的数据加载策略由 S-2 满足。
- 不新增服务、存储、表结构或部署形态。

## Data and API boundaries

- 读取接口：`/api/nav`、`/api/stations`、`/api/session/keepalive`，以及各对等清单列出的 `/f/<id>/api/...`；全部为现有接口，原样使用。
- 写接口：各对等清单列出的 POST/PUT/DELETE，原样使用，鉴权与审计仍由服务端完成。
- 新增 HTTP 行为：B-5 的 6 个重定向；不新增 JSON 接口。
- 时间与金额格式按对等清单沿用旧页口径。

## Non-functional obligations

- 可访问性：图标按钮有 `aria-label`；键盘焦点可见；弹窗打开时焦点进入弹窗并在关闭后回到触发元素。关联 R-2、R-3，AC-6、AC-7。
- 安全：服务端返回的文本不通过 `dangerouslySetInnerHTML` 渲染；请求同源并携带 cookie；不在前端保存任何凭据。关联 R-4，AC-12（代码检索）。
- 性能：切换导航不重载文档；刷新时不清空已有内容。关联 B-2、S-2，AC-2、AC-14。

## Documentation impact

`docsImpact: readme`。本功能没有独立 `docs-impact.md`，影响文件如下，由本 PR 作者更新：

- `ops-site/README.md`：前端章节说明原生页面与 iframe 旧页并存、两个样式产物。
- `ops-site/CLAUDE.md`：架构描述与铁律 11 补充 React 页面使用公共确认、toast 组件的说明，规则语义不变。
- `ops-site/CHANGELOG.md`：Unreleased 增加本次界面重构条目。
- 次要：`Dockerfile`、`scripts/build.sh` 注释与产物路径。

## Assumptions and open questions

- A1（OQ-3）：不引入 TanStack Router/Query/Zod。用户可推翻；推翻时只影响实现方式，不影响本规格的行为与验收。
- A2：两个样式产物（R-7）。
- A3：继续使用 npm。
- A4：基于 `aa3c8f384` 开发，交付前按 OQ-1 的目标仓库同步。
- OQ-4：浏览器验证使用数据副本；若副本无法连上真实主站，AC-4、AC-13 记为 BLOCKED 并说明缺失的数据。
- OQ-5：交付前复核分析站基线是否变化。

## Handoff

- 状态：用户于 2026-11-29 批准（选项「批准，开始实施」，同时确认不引入 TanStack，OQ-3 关闭）。
- 机械校验：`validate-feature.mjs --input <本文件> --json` → `status: PASS`，`validationScope: machine-contract`，16 条 AC；`associationStatus`、`historyStatus` 为 NOT_RUN（本功能没有 feature-boundary 与 docs-impact 伴随文件，未运行增强关联校验）。
- 语义复核：自查一次（非独立复核），检查范围为 B/R/S/P/E 与 AC 的引用对应、铁律 5/6/11/12 覆盖、负向场景（只读、401、403、500、重复提交、嵌套框架）。
- 下一入口：`dev-tasks`。
