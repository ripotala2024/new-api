# 渠道健康（dashboard）旧页行为对等清单

- 基线：提交 `aa3c8f384`。旧页 `/f/dashboard/`，导航 id `dashboard`，导航标题「渠道健康」。
- 证据类型：源码静态阅读，未在浏览器中运行验证。
- 用途：React 迁移的 B-4 行为基线。第 10 节的疑似缺陷只记录，未修改。

引用缩写（路径相对 `ops-site/`；`seed.go` 相对仓库根）：

| 缩写 | 文件 |
|---|---|
| `index.html` | `internal/feature/dashboard/ui/index.html` |
| `feature.go`、`handler.go`、`handler_v2.go`、`query.go`、`ui_contract_test.go` | `internal/feature/dashboard/` 下同名文件 |
| `seed.go` | `model/sql_template_seed.go`（主站 SQL 模板定义） |
| `shell-nav.js`、`shell-table.js`、`shell.css` | `internal/shell/server/static/` 下同名文件 |
| `legacy.css` | `web/src/legacy.css`（旧页样式源，构建进 `/static/tailwind.css`，由 index.html:8 引入） |
| `server.go`、`group.go` | `internal/shell/server/` 下同名文件 |
| `middleware.go`、`registry.go`、`serve.go` | `internal/shell/auth/middleware.go`、`internal/shell/station/registry.go`、`cmd/ops-site/serve.go` |
| `targets.go`、`balance_job.go`、`monitor.html` | `internal/feature/datasource/upstream_handler.go`、`balance_job.go`、`ui/monitor.html` |
| `ub-handler.go`、`ub-types.go`、`ub-model.go`、`ub-poll.go` | `internal/feature/userbalance/handler.go`、`types.go`、`model.go`、`poll_job.go` |
| `main.tsx`、`mobile-frame.ts` | `web/src/` 下同名文件 |

## 1. 页面目的与入口（含 URL query 参数、默认视图）

- 目的：按站点分析主站 `logs` 表的调用次数、消耗金额、Token、错误数，形式为 KPI + 环比、四维排行 + 下钻、按天趋势；同时汇总渠道余额与用户余额告警。页首说明原文：「多维数据分析 · 按渠道/用户/令牌/模型/时间分析调用量、消耗金额、错误率 · 数据源 `主站 logs 表`」，其中「主站 logs 表」包在 `<code>` 里（index.html:12）。
- 文档标题「渠道健康总览 · ops-site」（index.html:6）。外壳顶栏标题取 `/api/nav` 中 id 为 `dashboard` 的 title，即 `Feature.Title()` 的「渠道健康」（feature.go:44、server.go:118、shell-nav.js:596-606）。
- 服务端：`GET /f/dashboard/` 返回内嵌 HTML（feature.go:78-81）。本地 SQLite 不可用时只挂这一条路由，返回 503 纯文本 `dashboard local db unavailable`（feature.go:49-57）。
- 同一 feature 还挂着页面不使用的旧接口 `/f/dashboard/api/current`、`/api/latest`、`/api/trend`（feature.go:70-72、handler.go:44-86）。
- 鉴权：未登录请求一律 302 到 `/login?expired=1&return=<原 URI>`（middleware.go:57-74）。非超管需要 dashboard 读权限，否则 403 `forbidden`（server.go:191-211）。
- 入口：
  - PC 侧栏「渠道」组，该组排第 1，图标 📊（group.go:20、group.go:67-68、shell-nav.js:496）。
  - 移动首页 `/f/mhome/` 的入口网格，按 `/api/nav` 渲染，链接为导航项 `path`（`internal/feature/mhome/ui/index.html:26`、`:43-46`、`:69`）。
  - SPA：`/app/#%2Ff%2Fdashboard%2F`，以同源 iframe 加载 `/f/dashboard/`（main.tsx:47-49、main.tsx:371、main.tsx:412-418）。SPA 移动端底部入口的优先列表中 `dashboard` 排第一（main.tsx:28、main.tsx:197-202）。
  - 旧外壳的移动端底部 tab 没有渠道健康项，在本页时不高亮任何 tab（shell-nav.js:436-443、shell-nav.js:449）。
- URL query：脚本不读 `location`/`history`，query 与 hash 全部忽略，刷新后回到默认状态（index.html:90-468 无相关引用）。
- 默认状态：站点取 `/api/stations` 首项；时间「今日」(`today`)；用户「全部用户」(`0`)；维度「渠道维度」(`channel`)；指标「消耗金额」(`quota`)；移动端分区「排行榜」（index.html:96-99、index.html:15、index.html:26、index.html:31、index.html:64、index.html:75、index.html:324）。
- 钉住旧 HTML 的测试：ui_contract_test.go:9-30 断言存在 `id="dashViewTabs"`、`data-view="ranking|overview|alerts"`、`id="hc-channel-balance"`、`id="hc-user-balance"`、`id="alert-total"`、`/f/userbalance/api/watches?station=`，并且不含 `hc-ban-list`、`hc-deg-list`、`/f/logdegrade/api/events`。`cmd/ops-site/feature_pages_test.go:28` 要求 `/f/dashboard/` 返回 200 与 `text/html`。

## 2. 布局分区（按显示顺序；PC 与 ≤768px 移动端差异；分段/子视图 tab）

### 2.1 PC（宽度 > 768px）

三个 `section.dash-view-panel` 为 `display:contents`，分段条为 `display:none`，所有分区按 DOM 顺序平铺（legacy.css:2421-2422）。

| 顺序 | 分区 | DOM 与来源 | PC 布局 |
|---|---|---|---|
| 1 | 页首说明 | `.ops-page-sub.dash-page-sub`（index.html:12） | 外壳通用样式（shell.css:142-157） |
| 2 | 分段条（仅移动端） | `nav#dashViewTabs`，`aria-label="渠道健康视图"`：排行榜 / 概览 / 告警 + 徽章 `#alert-total`（index.html:14-18） | 隐藏（legacy.css:2421） |
| 3 | 过滤栏 | `.ops-filter-bar.dash-filter`：站点、时间、用户、↻ 刷新、`#msg`（index.html:21-34） | 一行 flex，`#msg` 用 `margin-left:auto` 靠右（index.html:33、shell.css:163） |
| 4 | 概览 KPI | `section[data-view-panel=overview]` 内 5 张卡（index.html:37-45） | 5 列网格（legacy.css:2365） |
| 5 | 余额告警 | `section[data-view-panel=alerts]` 内 2 张卡（index.html:48-59） | 2 列网格（legacy.css:2375） |
| 6 | 维度 tab | `section[data-view-panel=ranking]` 内 `#dimTabs`（index.html:63-69） | 可换行 flex；选中项深色底 `#1e293b` 白字（legacy.css:2393-2395） |
| 7 | 排行/趋势卡 | `.dash-card`：标题 `#dim-title`、指标切换 `#metricSwitch`、内容 `#dimBody`（index.html:71-82） | 卡头 flex 两端对齐（legacy.css:2396-2401） |

- body 末尾有本页自带的 `#toast`，从未使用（index.html:86，见第 10 节）。
- 外壳 chrome 由 shell-nav.js 注入：侧栏、顶栏（标题、时钟、头像；有 datasource 权限时追加关联系统站点 TAB）、移动端底部 tab、汉堡抽屉（shell-nav.js:641-698、shell-nav.js:783-814）。在 SPA iframe 中不注入（shell-nav.js:850-867）。

### 2.2 移动端（宽度 ≤ 768px，legacy.css:2436-2483）

- 页首说明隐藏（legacy.css:2437）。
- 分段条显示：`position:sticky; top:var(--m-topbar-h)`（52px，shell.css:18），3 等分，每项最小高 40px，选中项白底蓝字加粗（legacy.css:2438-2440）。
- 只显示带 `.on` 的分区（legacy.css:2441-2442）。默认「排行榜」：HTML 初始即为 `.on`（index.html:15、index.html:62），脚本再执行 `setMobileSection('ranking')`（index.html:313-324）。切换只改 class，不发请求，不改 URL，不持久化（index.html:313-323）。
- 过滤栏在 section 之外，三个分区都显示（index.html:21）。改为两列网格「标签 | 控件」：第 1 行站点，第 2 行时间（可横向滚动），第 3 行用户，第 4 行刷新按钮（第 2 列、左对齐），第 5 行 `#msg` 跨两列右对齐（legacy.css:2443-2452）。
- KPI 两列，第 5 张「错误数」跨整行；数值 20px、单行省略（legacy.css:2453-2457）。
- 余额卡单列；卡头可换行；跳转链接最小高度 `--m-tap`（40px）（legacy.css:2458-2462、shell.css:21）。
- 维度 tab 单行横向滚动，隐藏滚动条，每项最小高 40px（legacy.css:2463-2465）。
- 卡头改为块布局，指标切换在标题下方。样式本意是 4 等分网格（legacy.css:2466-2469），实际被行内样式覆盖（第 10 节第 4 条）。
- 排行行改为两层（legacy.css:2470-2480）：
  - 第一层：名次、名称（含 id 徽标，超长省略）、当前指标值 `.rank-current`。
  - 第二层：左缩进 30px，6px 高进度条，后跟「错误 N · 成功率 X%」；条内数值 `.rank-val` 隐藏。
  - PC 为单行：名次、名称（宽 200px）、进度条（高 22px，条内右侧显示数值）、错误/成功率（宽 80px 右对齐）；`.rank-current` 隐藏（legacy.css:2403-2417）。
- 下钻面板为 2 列，PC 为 3 列（legacy.css:2430、legacy.css:2481-2482）。

### 2.3 静态文案（原样复用）

- 分段条：「排行榜」「概览」「告警」（index.html:15-17）。
- 过滤栏：标签「站点」「时间」「用户」；时间选项「今日」「近7天」「近30天」；用户首项「全部用户」；按钮「↻ 刷新」（index.html:22-32）。
- KPI 标签：「总调用次数」「总 Token」「总消耗」「成功率」「错误数」（index.html:39-43）。
- 余额卡：标题「💰 渠道余额」「👤 用户余额」；链接「余额监控 →」「用户余额 →」（index.html:51、index.html:55）。
- 维度 tab（图标在前）：「▤ 渠道维度」「◍ 用户维度」「🔑 令牌维度」「◆ 模型维度」「◔ 时间趋势」（index.html:64-68）。
- 卡片标题：初始「渠道维度 · 排行」；之后为「<维度名> · 排行」或「时间趋势 · 按天」（index.html:73、index.html:105、index.html:329）。
- 指标：「消耗金额」「调用次数」「Token」「错误数」（index.html:75-78、index.html:104）。
- 下钻：标题「<名称> · 指标明细」，关闭「✕」；格子「调用次数」「消耗金额」「Token」「错误数」「成功率」「失败率」（index.html:382-389）。
- 趋势图例：「调用次数」「错误数」（index.html:434）。

## 3. 每个分区展示的数据

### 3.1 通用口径（服务端）

- 数据经主站 SQL 模板查询 `logs` 表（`up.SQLExec`）。`calls` 为 `type=2`（消费）行数，`errors` 为 `type=5`（错误）行数，`quota` 与 Token 只累计 `type=2`（seed.go:199-207、seed.go:220-229）。
- 用户过滤：KPI、排行、趋势都带 `(@user_id = 0 OR user_id = @user_id)`；用户列表不带（seed.go:207、seed.go:228、seed.go:319、seed.go:335-337）。
- 成功率 = calls / (calls + errors)。服务端无样本时返回 0（query.go:99-101）；前端 `successRate` 公式相同，无样本返回 `null`，显示「—」（index.html:131-140）。
- 金额：`quota_usd = quota / 500000`，常量写死（query.go:10-11）。前端一律加 `$`，不读站点货币配置（index.html:123-128）。
- 时间窗（query.go:37-48）：`today` 为 `[now - now%86400, now)`，即从 UTC 0 点起；`7d` 为 `[now-7×86400, now)`；`30d` 为 `[now-30×86400, now)`；未知值按 `today`。
- 环比的上周期是紧邻的等长窗口 `[From-span, From)`（query.go:30-33）。`pctDelta`：上期为 0 且本期 > 0 时返回 100，两期都为 0 时返回 0（query.go:112-120）。
- 站点：`station` 参数选择上游，参数为空时用默认站；站点未注册时上游为 nil，接口返回 503（handler_v2.go:14-23、serve.go:109-115）。
- 错误响应：无上游 503 `{"error":"上游不可用","code":"no_upstream"}`；上游失败 502 `{"error":"<err>","code":"upstream_error"}`（handler_v2.go:58-119）。

### 3.2 前端格式化（index.html:116-160）

| 函数 | 规则 | 来源 |
|---|---|---|
| `fmtNum` | ≥1e9 为 `x.xxB`；≥1e6 为 `x.xxM`；≥1e3 为 `x.xK`（1 位小数）；否则原样输出整数，无千分位 | index.html:116-122 |
| `fmtUSD` | ≥1e6 为 `$x.xxM`；≥1e3 为 `$x.xK`；否则 `$x.xx` | index.html:123-128 |
| `fmtPct` | `toFixed(1)` 加 `%` | index.html:129 |
| `fmtRate` | `null` 显示「—」，否则 `fmtPct(v*100)` | index.html:140 |
| `metricValue` / `fmtMetric` | 指标 `quota` 取 `quota_usd` 并用 `fmtUSD`；其他指标取同名字段并用 `fmtNum` | index.html:141-148 |
| `deltaHTML` | 绝对值 < 0.05 显示灰色「较上周期持平」；否则「↑ x.x% vs 上周期」或「↓ x.x% vs 上周期」。上升绿 `.delta-up`、下降红 `.delta-down`；`invert=true`（错误数）时上升红、下降绿，箭头仍按实际方向 | index.html:151-160、legacy.css:2374 |

### 3.3 过滤栏数据

- 站点下拉：`GET /api/stations`，响应 `{stations:[{id,name}]}`，按注册表顺序（server.go:302-314、registry.go:74-81）。option 的 value 为 `id`，文本为 `name`（index.html:163-170）。
- 用户下拉：`GET /f/dashboard/api/users?station=<id>&range=<range>&n=200`，响应 `{users:[{user_id,username,quota_usd}]}`（index.html:173、handler_v2.go:106-119、query.go:220-245）。
  - 首项固定「全部用户」，value 为 `0`；其后文本为 `username`，为空时显示 `#<user_id>`；`quota_usd` 不使用（index.html:176-177）。
  - 服务端只列出窗口内有 `type=2` 消费的用户，按 quota 降序，取 200 个（模板上限 1000）（seed.go:333-348、handler_v2.go:113）。

### 3.4 概览 KPI（index.html:38-44、index.html:185-208）

- 接口：`GET /f/dashboard/api/kpi?station=<id>&range=<range>&user_id=<curUser>`（index.html:188）。
- 响应：`calls`、`quota`、`quota_usd`、`tokens`、`errors`、`success_rate`、`prev{calls,quota,quota_usd,tokens,errors}`、`delta{calls,quota,tokens,errors}`（query.go:51-65）。`tokens` = `prompt_tokens + completion_tokens`（query.go:81）。服务端串行查两次 SQL：本期与上期（query.go:89-97）。
- 页面不展示 `quota` 与 `prev`。初始值为「—」，副行为空（index.html:39-43）。

| 卡片 | 值 | 副行 | 颜色与底条 | 来源 |
|---|---|---|---|---|
| 总调用次数 | `fmtNum(calls)` | `deltaHTML(delta.calls)` | 默认色；底条固定 100%，蓝色 | index.html:39、index.html:192、index.html:198 |
| 总 Token | `fmtNum(tokens)` | `deltaHTML(delta.tokens)` | 底条固定 88% | index.html:40、index.html:193、index.html:199 |
| 总消耗 | `fmtUSD(quota_usd)` | `deltaHTML(delta.quota)` | 底条固定 72% | index.html:41、index.html:194、index.html:200 |
| 成功率 | `fmtPct(success_rate*100)` | 「失败率 x.x%」，前端用 calls/errors 计算，无样本「—」 | 绿色 `.g`；底条宽 = success_rate×100 限制在 2%–100% | index.html:42、index.html:195、index.html:202-203 |
| 错误数 | `fmtNum(errors)` | `deltaHTML(delta.errors, true)` | 红色 `.r`；底条固定 28% | index.html:43、index.html:196、index.html:201 |

颜色值：底条默认 `#2563eb`，绿 `#16a34a`，红 `#dc2626`（legacy.css:2370-2372）。

### 3.5 余额告警（index.html:49-58、index.html:210-311）

两张卡各发一个请求、各自失败，用 `Promise.allSettled` 等两个请求都结束后一起渲染，较快的一侧也要等较慢的一侧（index.html:304-310）。

渠道余额卡 `#hc-channel-balance`，标题「💰 渠道余额」，左边框橙色 `.hc-warn`（index.html:50-53、legacy.css:2378）：
- 接口：`GET /f/datasource/api/upstream/targets`，不带 station，也不带 `view=monitor`（index.html:293）。
- 响应：`{targets:[...]}`。用到 `name`、`balance`（`*float64`，nil 表示无数据）、`threshold`（float64）、`state`（`ok`/`below`/`unknown`）（targets.go:54-62、targets.go:142-167）。
- `state` 规则：没有成功余额记录为 `unknown`；阈值 ≤ 0 为 `ok`；余额 < 阈值为 `below`（targets.go:199、targets.go:219-223、balance_job.go:70-78）。
- 计算：数量 = `state==='below'` 的个数；列表按接口顺序取前 6 条 below；存在 `state==='unknown'` 即为 partial（index.html:295-297）。
- `targets` 不是数组时抛错「渠道余额数据格式错误」，卡片按不可用处理（index.html:294）。
- 行文案：左侧 `<name>`，为空时「未命名渠道」；右侧红字「余额 <balance 原值，null 为 —> / 阈值 <threshold 原值>」。数值不格式化，不带货币符号（index.html:245-247）。

用户余额卡 `#hc-user-balance`，标题「👤 用户余额」，左边框红色 `.hc-danger`（index.html:54-57、legacy.css:2377）：
- 接口：`GET /f/userbalance/api/watches?station=<encodeURIComponent(station)>`（index.html:299）。
- 响应：`{watches:[...]}`（ub-handler.go:325-382、ub-types.go:92-104、ub-model.go:43-55）。用到：
  - `enabled`；`state`：`ok`/`below`，未检查过为空串。
  - `kind`：`user`/`token`；`object_name`。
  - `balance_display`：按站点货币配置格式化（ub-poll.go:163-169）；`balance`：quota 整数。
  - `threshold_display`：只有单条覆盖阈值时才有值（ub-handler.go:357-359）；`threshold`：quota 整数，0 表示沿用站点默认（ub-model.go:43、ub-model.go:51）。
- 计算：先过滤 `enabled !== false`；数量 = 其中 `state==='below'` 的个数；列表取前 6 条；任一启用项 `state` 为空即为 partial（index.html:301-302）。
- `watches` 不是数组时抛错「用户余额数据格式错误」（index.html:300）。
- 行文案：左侧 `<object_name>`，为空时「未命名对象」，后跟灰色小字类型：`kind==='token'` 为「令牌」，否则「用户」；右侧「余额 <balance_display，或 balance，或 —> / 阈值 <threshold_display，或 threshold，或 —>」（index.html:249-252）。

两卡共用（index.html:226-261、legacy.css:2376-2392）：
- 数量胶囊 `.hc-cnt`：加载中与不可用时为「—」，其余显示数量（含 0）；始终是红字浅红底。
- 列表区最高 120px，超出滚动。
- partial 时列表末尾追加灰色「部分对象状态暂不可用」；没有告警且不是 partial 时显示绿色「全部余额正常 ✓」。

分段条告警徽章 `#alert-total`，只在移动端可见；PC 上没有告警总数（index.html:17、index.html:263-283、legacy.css:2418-2421）：

| 条件 | 文案 | 颜色 |
|---|---|---|
| 两侧都在加载（初始 HTML 即此态） | — | 灰 `.is-unavailable` `#94a3b8` |
| 两侧都失败 | 不可用 | 灰 `.is-unavailable` |
| 任一侧失败，或任一成功侧为 partial | `<成功侧数量之和> · 部分不可用` | 橙 `.is-partial` `#ea580c` |
| 其他 | `<两侧数量之和>`，可为 0 | 红 `#dc2626` |

### 3.6 维度排行（index.html:327-375）

- 接口：`GET /f/dashboard/api/rank?station=<id>&dim=<channel|user|token|model>&range=<range>&user_id=<curUser>&n=50`（index.html:334）。服务端 `n` 上限 100（handler_v2.go:81、seed.go:234）。
- 响应：`{dim, rows:[{dim_id,dim_name,calls,quota,quota_usd,tokens,errors}]}`，页面不读 `dim`（handler_v2.go:74-87、query.go:123-131）。
- 各维度（seed.go:220-310）：
  - `channel`：按 `channel_id` 分组；名称由服务端分页调 `GET /api/channel/` 补齐，失败时静默留空（query.go:164-185）。
  - `user`：按 `user_id, username` 分组。
  - `token`：按 `token_id, token_name` 分组。
  - `model`：按 `model_name` 分组，`dim_id` 与 `dim_name` 都是模型名（seed.go:291）。
  - SQL 都按 `calls DESC` 取前 n（seed.go:229、seed.go:252、seed.go:275、seed.go:298）。
- 排序与截断：前端按当前指标降序重排（`quota` 用 `quota_usd`），取前 15 条（index.html:347）。
- 每行（index.html:350-366）：
  - 名次 1–15。前三名底色/字色：金 `#fef3c7`/`#b45309`、靛 `#e0e7ff`/`#4f46e5`、粉 `#fce7f3`/`#be185d`；其余 `#f1f5f9`/`#64748b`（legacy.css:2406-2409）。
  - 名称 = `dim_name || dim_id || '—'`，后跟 10px 灰色徽标 `dim_id`；`title` 属性为完整名称（index.html:353、index.html:359、legacy.css:2411）。
  - 进度条宽 = max(2, 值 / 首行值 × 100)%，首行值为 0 时按 1 计；蓝色渐变 `#60a5fa → #2563eb`（index.html:349-352、legacy.css:2413）。
  - 指标值用 `fmtMetric`：PC 显示在条内右侧，移动端显示在第一层右侧（index.html:360、index.html:363）。
  - 当前指标不是「错误数」时显示「错误 <fmtNum(errors)> · 成功率 <fmtRate>」；是「错误数」时整段不显示（index.html:354-355）。

下钻（index.html:369-393、legacy.css:2427-2433）：
- 点击任一行，在该行之后插入下钻面板；同一时间只有一个面板，插入前先删旧的。
- 标题「<dim_name || dim_id> · 指标明细」，右侧「✕」只移除面板。
- 六格：调用次数 `fmtNum(calls)`、消耗金额 `fmtUSD(quota_usd)`、Token `fmtNum(tokens)`、错误数 `fmtNum(errors)`、成功率与失败率（`fmtRate`）。
- 再次点击同一行会重建面板，不会收起。切换指标或维度、重新加载数据时 `#dimBody` 被整体重写，面板随之消失（index.html:331、index.html:368）。

### 3.7 时间趋势（index.html:396-436）

- 选「时间趋势」时隐藏指标切换（index.html:330）。
- 接口：`GET /f/dashboard/api/series?station=<id>&range=<range>&user_id=<curUser>`（index.html:398）。
- 响应：`{points:[{ts,calls,quota,quota_usd,errors}]}`。`ts` = UTC 日序号 × 86400（`created_at/86400` 分桶），升序，只含有数据的天（seed.go:312-331、query.go:188-217）。页面只用 `ts`、`calls`、`errors`。
- 点数：今日通常 1 个；近7天通常 8 个、近30天通常 31 个，首尾是不完整的 UTC 日（query.go:37-48、seed.go:314）。
- 点数 ≤ 1 时显示「当前范围数据点不足（建议切换到近7天 / 近30天查看趋势）」（index.html:410-412）。
- 图形：
  - SVG `viewBox="0 0 1000 200"`，`preserveAspectRatio="none"`，CSS 高 220px，内边距 30（index.html:414、index.html:427、legacy.css:2424）。
  - 两条折线各自按自身最大值归一化：调用次数蓝 `#2563eb`，错误数红 `#dc2626`，每个点画 r=3 圆点。没有 Y 轴、数值标注和 tooltip（index.html:415-433）。
  - 每个点一个 X 轴标签 `M/D`，取浏览器本地时区的 `getMonth()+1` 与 `getDate()`，字号 10，颜色 `#94a3b8`（index.html:422-425）。
  - 图例「调用次数」（蓝）、「错误数」（红）（index.html:434）。

## 4. 筛选与控件：类型、默认值、可选项、是否持久化、变化时触发什么请求

本页没有任何持久化：不读写 localStorage/sessionStorage，不读写 URL（index.html:90-468）。外壳自己持久化侧栏分组折叠 `ops-nav-collapsed` 与关联站点缓存 `ops-portal-sites:<category>`，与本页无关（shell-nav.js:266-289、shell-nav.js:509-516）。

| 控件 | 类型 | 默认 | 选项 | 变化时 | 来源 |
|---|---|---|---|---|---|
| 站点 `#station` | `<select>` | `/api/stations` 首项（浏览器默认选第一项，不读注册表 `Default()`） | 每站一项，value 为 id；接口失败时只有 `cn` | 先 `await loadUsers()`，再 `reloadAll()` | index.html:163-170、index.html:445、registry.go:61-72 |
| 时间 `#rangeTabs` | 3 个 `<span>` | 今日 | `today` 今日 / `7d` 近7天 / `30d` 近30天 | `loadUsers()` 与 `reloadAll()` 同时发起；点击已选中项也会重新加载 | index.html:25-29、index.html:448-453 |
| 用户 `#userSel` | `<select>` | 全部用户 `0` | 见 3.3 | `reloadAll()` | index.html:31、index.html:446 |
| 刷新 `#refresh` | 按钮「↻ 刷新」 | — | — | `loadUsers()` 与 `reloadAll()` 同时发起 | index.html:32、index.html:447 |
| 维度 `#dimTabs` | 5 个 `<span>` | 渠道维度 | `channel` / `user` / `token` / `model` / `time` | 只执行 `loadDim()`，请求 rank 或 series；点击已选中项也会重新加载 | index.html:63-69、index.html:454-459 |
| 指标 `#metricSwitch` | 4 个 `<span>` | 消耗金额 | `quota` / `calls` / `tokens` / `errors` | 只在前端 `renderRank()` 重排，不发请求；切换维度后保留 | index.html:74-79、index.html:460-465 |
| 分区 `#dashViewTabs`（仅移动端） | 3 个 `<button>` | 排行榜 | `ranking` / `overview` / `alerts` | 只切换显隐，不发请求 | index.html:14-18、index.html:313-323 |

- `reloadAll()` 先清空 `#msg`，再同时执行 `loadKPI`、`loadHealth`、`loadDim`（index.html:439-442）。所以切时间或用户也会重新拉余额告警，尽管告警不受这两个条件影响。
- 告警里只有用户余额卡受站点影响；渠道余额卡是全局数据（index.html:293、index.html:299）。
- dashboard 接口的 `station` 参数直接拼进 URL，没有编码；只有 watches 请求用了 `encodeURIComponent`（index.html:173、index.html:188、index.html:299、index.html:334、index.html:398）。
- `station()` 在下拉值为空时回退为 `'cn'`（index.html:182）。
- 用户下拉重建后执行 `$('#userSel').value = curUser`，尝试保留原选中用户（index.html:179）。

## 5. 操作：按钮、API、确认、提示、权限

- 本页没有写操作：不发 POST/PUT/DELETE，没有确认弹窗，不调用 `OpsUI.toast/confirm/alert`，没有 `data-ops-write` 元素（index.html:90-468）。因此没有 danger 标志，也没有成功提示。
- 可点击的操作都是只读：↻ 刷新、时间/维度/指标/分区切换、点击排行行下钻、「✕」关闭下钻、两张余额卡的跳转链接（index.html:14-18、index.html:25-32、index.html:51、index.html:55、index.html:63-79、index.html:369-393）。失败文案见第 7 节。
- 权限：
  - 页面不调用 `OpsPerm`，read 与 write 用户看到的页面完全一样（index.html:90-468）。
  - 服务端 RBAC：非超管访问 `/f/dashboard/` 及其 API 需要 dashboard 读权限（server.go:191-211）。渠道余额卡请求 `/f/datasource/...`，需要 datasource 读权限；用户余额卡请求 `/f/userbalance/...`，需要 userbalance 读权限。缺权限时接口返回 403 纯文本，对应卡片显示「暂不可用」，徽章变为「<n> · 部分不可用」或「不可用」（server.go:209-211、index.html:217-224、index.html:306-307）。
  - `/api/stations` 不在 `/f/` 下，任何登录用户都可访问（server.go:184-188）。
  - 侧栏只对有 dashboard 权限的用户显示本页（server.go:323-343）。

## 6. 自动刷新/轮询间隔、请求并发与竞态处理

- 本页没有自动刷新、轮询或定时器。唯一的 `setTimeout` 在未被调用的 `toast()` 中（index.html:107-110）。
- 外壳定时任务只在非 iframe 模式运行：
  - 会话保活 `GET /api/session/keepalive`，每 5 分钟一次，页面重新可见时也会触发；返回 401 时顶层跳转 `/login?expired=1`（shell-nav.js:69-87）。
  - 顶栏时钟每秒刷新，格式 `toLocaleString("zh-CN")`（shell-nav.js:732-737）。
- 请求编排（index.html:439-467）：
  - 首次加载：`loadStations()`、`loadUsers()`、`reloadAll()` 依次执行；最后一步同时发 KPI、targets、watches、rank（或 series）4 个请求。
  - 切站点：users 返回后再发上述 4 个。切时间或刷新：users 与 4 个请求同时发。切用户：4 个。切维度：1 个。切指标：0 个。
- 竞态处理：
  - KPI 用 `kpiSeq`，排行与趋势共用 `dimSeq`，余额告警用 `balanceSeq`。响应到达时如果序号已不是最新，直接丢弃；成功和失败分支都检查（index.html:101-102、index.html:186-205、index.html:215、index.html:286-305、index.html:328-342、index.html:396-405）。
  - `loadUsers` 没有序号，晚到的旧响应可能覆盖新列表（index.html:171-181）。
  - 不使用 AbortController，旧请求不会被取消（index.html:90-468）。
- 服务端耗时：KPI 两次 SQL 串行；渠道维度额外分页拉 `GET /api/channel/`；SQL 模板超时 8000ms；上游 HTTP 客户端超时 60s（query.go:89-97、query.go:164-166、seed.go:217、serve.go:108）。

## 7. 状态：加载中、空数据、错误、部分失败

| 区域 | 加载中 | 空数据 | 错误 | 来源 |
|---|---|---|---|---|
| 站点下拉 | 空下拉 | `stations` 为空时下拉为空，请求按 `cn` 发出 | 请求或 JSON 解析失败：只剩选项 `cn`，无提示 | index.html:163-170、index.html:182 |
| 用户下拉 | 只有「全部用户」 | 只有「全部用户」 | 静默忽略，保留旧选项 | index.html:171-181 |
| KPI | 初始为「—」；之后切条件时保留旧值，没有加载态 | 全 0：数值「0」或「$0.00」，成功率「0.0%」，失败率「—」，环比「较上周期持平」 | 过滤栏 `#msg` 红色加粗「KPI 加载失败：<message>」，旧值不清空 | index.html:39-43、index.html:111-113、index.html:204-207、shell.css:220 |
| 余额卡 | 数量「—」，列表「加载中…」 | 「全部余额正常 ✓」 | 「暂不可用」，数量「—」；具体错误不显示 | index.html:233-242、index.html:257-259 |
| 告警徽章 | 「—」灰 | 「0」红 | 见 3.5 的表 | index.html:263-283 |
| 排行 | 「加载中…」 | 「该范围暂无数据」 | 「排行加载失败：<message>」，灰色小字，与加载中同样式 | index.html:331、index.html:342、index.html:348 |
| 趋势 | 「加载中…」 | 点数 ≤ 1：「当前范围数据点不足（建议切换到近7天 / 近30天查看趋势）」 | 「趋势加载失败：<message>」 | index.html:331、index.html:405、index.html:411 |

- `<message>` 的来源：接口非 2xx 时为「kpi <status>」「rank <status>」「series <status>」，响应体的 `error` 字段被忽略；网络错误或 JSON 解析失败时为浏览器原生错误信息（index.html:189、index.html:335、index.html:399）。
- 会话过期时，接口被 302 到登录页 HTML，`r.ok` 为真但 JSON 解析失败，页面显示 JSON 解析错误文本（middleware.go:57-67）。
- 移动端 KPI 错误显示在过滤栏，三个分区都能看到（index.html:21、legacy.css:2452）。
- 余额卡用 `fetchDashboardJSON`：非 2xx 时用 `body.error` 或「HTTP <status>」构造错误，但只用于判定失败，文案不展示（index.html:217-224）。
- 部分失败：
  - KPI、两张余额卡、维度区彼此独立，任一失败不影响其他区域（index.html:439-442）。
  - 余额 partial：渠道侧有 `state==='unknown'`，或用户侧有启用项 `state` 为空时，列表追加「部分对象状态暂不可用」，徽章变橙色（index.html:254-256、index.html:268-282）。
  - 渠道名补齐失败时排行仍成功，名称退化为渠道 id（query.go:171-175）。
- 外壳级：非 iframe 模式下点击同源链接，主内容区显示「正在切换页面…」骨架（shell-nav.js:27-66）。

## 8. 跳转与深链

| 位置 | 文案 | 目标 | 说明 | 来源 |
|---|---|---|---|---|
| 渠道余额卡头 | 余额监控 → | `/f/datasource/monitor` | 普通 `<a>`，当前窗口 | index.html:51 |
| 用户余额卡头 | 用户余额 → | `/f/userbalance/` | 普通 `<a>`，当前窗口，不带当前 station | index.html:55 |

- 排行行、下钻面板、趋势图都没有链接（index.html:356-393、index.html:426-435）。页面没有外部地址链接。
- 在 SPA iframe 中点击上面两个链接，只有 iframe 内部跳到旧页面；SPA 的 hash 与侧栏高亮仍停在渠道健康。SPA 的 iframe `onLoad` 只检查是否跳到了登录页、挂载移动端高度同步，不会把 iframe 内的新地址同步回 hash（main.tsx:371、main.tsx:381-396）。
- 外壳导航（不属于本页逻辑）：侧栏各 feature；顶栏关联系统 TAB 跳 `/f/datasource/view?id=<id>`；「退出登录」先 `POST /logout` 再进入 `/login`（shell-nav.js:739-745、shell-nav.js:808-813）。

## 9. 依赖的外壳全局对象与语义

- `window.OPS_ACTIVE = "dashboard"`（index.html:91）：外壳据此高亮侧栏项、查找顶栏标题；`OpsPerm` 据此推断当前 feature id（shell-nav.js:527-531、shell-nav.js:596-606、shell-nav.js:613-615）。
- `OpsTable.esc`：本页唯一直接使用的外壳 API（index.html:94），转义 `& < > " '`（shell-table.js:16-20）。名称类字段都经过它；渠道余额的 `balance`、`threshold` 没有经过（index.html:246-247）。
- `OpsTable.render`：未使用。本页没有表格，也就没有列定义和 `mobile` 字段。排行与下钻是手写 DOM，移动端两层布局完全由 legacy.css:2470-2480 定义：第一层「名次、名称 + id 徽标、当前值」，第二层「进度条、错误/成功率」。
- `OpsUI`：本页不调用。外壳在底部 tab「大屏」被点击时调用 `OpsUI.toast("数据大屏开发中")`（shell-nav.js:438、shell-nav.js:459-468）。本页自带的 `toast()` 与 `#toast` 是死代码（index.html:86、index.html:107-110）。
- `OpsPerm`：本页不调用。外壳 `render()` 通过 `OpsPerm.ready()` 拉 `/api/nav`；当前用户有 datasource 级别时，顶栏渲染关联站点 TAB（shell-nav.js:521-578、shell-nav.js:588-591、shell-nav.js:783-814）。
- `OpsSubview`：未使用。移动端分段条是本页静态 DOM 加 CSS，不是外壳 `.ops-subbar`，不会给 body 加 `ops-has-subbar`（index.html:14-18、shell-nav.js:387-426）。
- `OpsClearable`：自动扫描 `.ops-filter-bar` 内的文本类 input；本页过滤栏只有 select，所以没有效果（shell-nav.js:191-253）。
- `body[data-ops-page="dashboard"]` 是本页全部样式的作用域；`body.ops-shell` 启用外壳布局（index.html:10、legacy.css:2360-2483）。
- iframe 模式：在 SPA 中运行时，外壳设置 `window.OPS_EMBED_NO_CHROME = true` 与 `body.ops-embed`，不渲染侧栏、顶栏、底部 tab，不运行保活与跳转遮罩，只预取权限并启用弹窗滚动锁（shell-nav.js:850-869、shell.css:345-357）。移动端 SPA 给 iframe 的 body 加 `ops-auto-size`，把 iframe 撑到内容高度，由外层页面滚动（mobile-frame.ts:24-31、mobile-frame.ts:65-80、shell.css:361-368）。
- 外壳 CSS 变量：`--m-topbar-h: 52px` 用作分段条吸顶偏移，`--m-tap: 40px` 用作触控最小高度（shell.css:18、shell.css:21）。
- 外壳样式类：`.ops-filter-bar`、`.ops-field-label`、`.ops-btn.ops-btn-sm`、`.ops-err`（红色加粗）、`.ops-table-count`（灰色 12px，`#msg` 无错误时使用）、`.ops-toast`（shell.css:163、shell.css:184、shell.css:193、shell.css:203、shell.css:220、shell.css:294-297）。

## 10. 已知怪癖或看起来像 bug 的行为（只记录，不修）

1. 「今日」从 UTC 0 点算起，即北京时间 08:00。北京时间 00:00–08:00 打开时，看到的是前一天 08:00 至今的数据。趋势按 UTC 日分桶，每个「天」对应北京时间 08:00 到次日 08:00（query.go:46、seed.go:314）。
2. 「vs 上周期」对比紧邻的等长窗口，不是昨日同时段。例如 UTC 10:00 时，今日对比的是昨天 UTC 14:00–24:00。上期为 0 时显示「↑ 100.0% vs 上周期」（query.go:30-33、query.go:112-120）。
3. 排行只在按调用次数取出的前 50 个对象里按所选指标重排，再取 15 个。按金额、Token、错误数排行时，可能漏掉调用少但该指标大的对象，例如只有错误、没有成功调用的渠道（seed.go:229、index.html:334、index.html:347）。
4. 移动端指标切换的设计是 4 等分网格（`2026-11-13-dashboard-mobile-alerts-design.md:116`「等宽分段控件」），但 `loadDim()` 每次（包括首次加载）都给 `#metricSwitch` 写行内 `display:flex`，覆盖了 `display:grid`，选项按内容宽度排列（index.html:330、legacy.css:2468）。
5. 下钻面板插在 `.rank` 的两行之间，前三名配色按 `.rank-row:nth-child(1..3)` 计算，会随之错位。在第 1 名下钻后，第 2 名显示成第 3 名的粉色，第 3 名变灰；在第 2 名下钻后第 3 名变灰。在最后一行下钻时，最后一行多出下边框（index.html:391、legacy.css:2404-2409）。
6. 维度请求未返回时切换指标，或维度请求失败后切换指标，会把上一个维度的 `rankRows` 渲染到新维度标题下（index.html:338、index.html:346-348、index.html:460-465）。
7. 切时间或站点后，若原选中用户不在新列表中，用户下拉变成未选中（显示空白），但 `curUser` 不变，KPI 与排行仍按旧用户过滤。切站点时，用户 id 也会被带到另一个站（index.html:179、index.html:445-452）。
8. 用户下拉只列出窗口内有成功消费的用户，只有错误日志的用户选不到。按 `(user_id, username)` 分组，用户改名后可能出现两项；用户、令牌维度排行同理（seed.go:252、seed.go:275、seed.go:336-337）。
9. KPI：无样本时成功率显示「0.0%」而失败率显示「—」。成功率底条在数据到达前是 HTML 写死的 97%，无数据时是 2%。其他四张卡的底条宽度是写死的装饰值 100%、88%、72%、28%，与数据无关（index.html:39-43、index.html:195、index.html:202-203）。
10. KPI 加载失败时旧数值不清空，用户看到的是上一组条件的数字，旁边一条红色错误（index.html:204-207）。
11. 渠道余额卡请求 targets 时没有带 `view=monitor`，拿到的是全部目标（含已停用）和真实站点名；余额监控页带 `view=monitor`，只显示启用目标并以别名脱敏。后果：
    - 已停用目标的旧余额若低于阈值，会计入告警。
    - 从未查询成功的目标（包括已停用的）会让卡片一直显示「部分对象状态暂不可用」。
    - 该响应还包含 `alias` 原文与 rpa 站点余额页明文地址，页面不使用。
    （targets.go:142-167、targets.go:196-216、monitor.html:273、index.html:293）
12. 渠道余额卡的余额与阈值直接输出原始浮点数，不四舍五入、不带货币符号，也没有转义（index.html:246-247）。
13. 用户余额卡对未设单条覆盖阈值的对象，`threshold_display` 为空，回退显示 `threshold` 原值，结果是「阈值 0」，不是实际生效的站点默认阈值（index.html:251、ub-handler.go:357-359、ub-model.go:43、ub-model.go:51）。
14. 余额卡数量是全部 below 个数，列表最多 6 条，没有「还有 N 条」之类的提示。数量胶囊和告警徽章为 0 时仍是红色（index.html:297、index.html:302、legacy.css:2382、legacy.css:2418）。
15. 改时间或用户会重新请求两个余额接口，而这两个接口不受时间和用户影响（index.html:441、index.html:446-452）。
16. 站点相关：dashboard 接口的 `station` 未做 URL 编码；下拉默认选列表首项，不是注册表的默认站；站点接口失败时静默按 `cn` 查询（index.html:168-169、index.html:182、registry.go:61-72）。
17. 趋势图：
    - 没有数据的天不补零，X 轴按点的序号等距排列，跨过的空白天被压缩。
    - 两条线各自归一化且没有刻度，只能比较形状。
    - `preserveAspectRatio="none"` 让圆点和标签文字随容器宽高比被拉伸或压扁，窄屏上尤其明显。
    - 只有 1 个有数据的天时，近7天、近30天也提示「建议切换到近7天 / 近30天」；完全没有数据时也是这条提示。
    - X 轴标签按浏览器本地时区解释 UTC 0 点，UTC+8 下日期正确，负时区会显示前一天。
    （index.html:410-425、seed.go:320）
18. 模型维度 `dim_id` 等于模型名，名称后的徽标会重复一次模型名。渠道名补齐失败时，名称和徽标都显示渠道 id（index.html:353、index.html:359、seed.go:291、query.go:171-175）。
19. 行名称回退为 `dim_name || dim_id || '—'`，下钻标题回退为 `dim_name || dim_id`，两处不一致（index.html:353、index.html:379）。
20. KPI 与排行金额固定按 quota/500000 显示美元；用户余额卡按站点货币配置显示，两处货币口径可能不同（query.go:11、ub-poll.go:163-169）。
21. 移动端分段条的 `sticky` 偏移 52px 是给旧顶栏留的。在 SPA iframe 中，iframe 被撑到内容高度、由外层页面滚动，吸顶不生效（legacy.css:2438、mobile-frame.ts:24-31）。
22. 可交互元素多数是绑定点击的 `<span>`/`<div>`（时间 tab、维度 tab、指标选项、排行行、「✕」），不能聚焦，没有键盘操作和 ARIA 状态。只有分段条和「↻ 刷新」是 `<button>`，余额卡跳转是 `<a>`（index.html:15-17、index.html:25-29、index.html:32、index.html:63-79、index.html:356、index.html:382）。
23. 死代码与残留样式：`toast()` 与 `#toast` 未使用；`.dash-kpi.o`、`.hc-info`、`.hc-time`、`.hc-dot` 没有元素使用（已下线的被禁渠道与降级卡留下的）；移动端 `.rank-bar-wrap{display:none}` 的优先级低于 `.rank-meta .rank-bar-wrap{display:block}`，永远不生效（index.html:86、index.html:107-110、legacy.css:2373、legacy.css:2379、legacy.css:2389-2390、legacy.css:2477、legacy.css:2480）。
