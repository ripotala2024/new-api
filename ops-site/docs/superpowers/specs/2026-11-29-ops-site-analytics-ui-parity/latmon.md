# 延迟预警（latmon）旧页对等清单

基线提交 `aa3c8f384`。本文记录 `/f/latmon/` 在该提交时的实际行为，作为 React 原生页面的对齐基线。只记录现状，疑似缺陷集中写在第 10 节，不在此修复。

引用约定：
- `index.html`、`app.js` 指 `internal/feature/latmon/ui/` 下的文件；不带目录的 `*.go`（`feature.go`、`handler.go`、`model.go`、`query.go`、`store.go`、`overview.go`、`poll_job.go`、`migrations.go`、`alert_gate.go`）指 `internal/feature/latmon/` 包。
- `shell-nav.js`、`shell-table.js`、`shell.css` 在 `internal/shell/server/static/`；`server.go`、`group.go` 在 `internal/shell/server/`；`authz/perm.go` 在 `internal/shell/`。
- `legacy.css` 指 `web/src/legacy.css`，latmon 样式块在 1330–1695 行，块内没有任何 `@media` 规则。
- `alert.go` 指 `internal/feature/alert/alert.go`；`errmon/ui/app.js` 指 `internal/feature/errmon/ui/app.js`；`main.tsx`、`mobile-frame.ts` 在 `web/src/`。

通用口径：
- 后端时间均为 Unix 秒。前端 `fmtTime` 用 `new Date(sec*1000)` 按**浏览器本地时区**输出 `YYYY-MM-DD HH:mm:ss`，值 ≤0 显示 `-`（app.js:39-46）。
- 延迟统一用 `fmtLatency`：≤0 或非数字显示 `-`，<1000 显示 `Nms`，否则 `(ms/1000).toFixed(1)+'s'`，例如 30000 → `30.0s`（app.js:32-37）。
- 计数原样输出，无千分位。
- 请求统一走 `api()`：`credentials:'same-origin'`，响应先按文本读再尝试 JSON；非 2xx 抛 `data.error || 'HTTP <status>'`（app.js:19-28）。后端错误体为 `{"error":"…"}`（handler.go:296-298）。外壳 403 是纯文本 `forbidden`（server.go:209-211），所以页面上显示为 `HTTP 403`。

## 1. 页面目的与入口（含 URL query 参数、默认值）

- 用途：主站调用延迟监测。展示 KPI、当前判定规则、延迟事件列表，支持修改判定规则、处置事件、改回未处理、查看事件命中样本（app.js:1-2）。
- 副标题原文（index.html:14-18，含 `<code>`/`<strong>` 排版）：「主站调用延迟监测 · 定时拉主站 `type=2` 消费日志，按 `渠道 + 模型` 统计窗口内延迟超标占比，越线则合并为延迟事件。流式取**首字延迟**（`frt`），非流式取**请求耗时**（`use_time`）」。
- 服务端：`GET /f/latmon/` 返回内嵌 index.html（feature.go:80-83）；脚本 `/f/latmon/ui/app.js` 由 `/ui/` 文件服务提供（feature.go:85-89，index.html:175）。本地库不可用时 `GET /f/latmon/` 返回 503 纯文本 `latmon local db unavailable`，API 全部不注册（feature.go:44-53）。
- 导航：feature id `latmon`，标题「延迟预警」（feature.go:38-39），侧栏「监控」组（group.go:25）。页标题「延迟预警 · ops-site」（index.html:6），body `data-ops-page="latmon"`（index.html:12）。`window.OPS_ACTIVE = "latmon"` 必须在 shell-nav.js 之前赋值（index.html:7-8）。
- 移动端底部 tab「报错」在 latmon 页高亮，但其 href 是 `/f/errmon/`（shell-nav.js:440）。
- 当前 SPA 外壳用 iframe 加载 `item.path`，即不带 query 的 `/f/latmon/`（main.tsx:371、412-418）。
- URL query：只读 `event=<id>`。值为正整数时，初始化完成后自动打开该事件的样本抽屉（app.js:518-521、529）。没有默认值。其余筛选既不读 URL，也不写回 URL。
- 默认值：状态 `unhandled`（app.js:8，HTML 中「未处理」胶囊带 `active`，index.html:57）；第 1 页；每页 20 条（app.js:9-10）；其余筛选为空。

## 2. 布局分区（按显示顺序；PC 与 ≤768px 移动端差异；分段/子视图 tab）

PC 显示顺序：

1. 外壳侧栏与顶栏（shell-nav.js:580-815）。顶栏标题取 `/api/nav` 里该项的 title「延迟预警」（shell-nav.js:596-606）。
2. 副标题 `.ops-page-sub`（index.html:14-18）。
3. KPI 五卡 `.ops-stats-grid.lm-kpi-grid`（index.html:20-46）：

   | 标签 | 值元素 | 小字说明 | 值颜色 |
   |---|---|---|---|
   | 未处理事件 | `#kpi-unhandled` | 仍在累加新超标样本 | 红 `.lm-danger` |
   | 今日新增事件 | `#kpi-today` | 今日零点起新建 | 默认 |
   | 累计超标调用 | `#kpi-calls` | 未处理事件命中样本数 | 默认 |
   | 最大延迟 | `#kpi-maxlat` | 未处理事件峰值 | 红 `.lm-danger` |
   | 受影响用户 | `#kpi-users` | 未处理事件跨事件去重 | 默认 |

   初始值都是 `-`（index.html:23、28、33、38、43）。红色为 `#dc2626`（legacy.css:1334、1350）。
4. 判定规则条 `.lm-cfg-bar`（index.html:48-53）：粗体「判定规则」、规则摘要（初始「加载中…」）、主按钮「修改规则」。
5. 筛选条 `.ops-filter-bar.lm-filter`（index.html:55-77），控件见第 4 节；最右侧 `#msg` 状态文字（index.html:76）。
6. 事件表挂载点 `#listMount`（index.html:79），由 OpsTable 渲染成卡片，卡片标题「延迟事件」（app.js:264）。
7. 分页条 `.lm-pager`（index.html:81-85）：「← 上一页」、`#pageInfo`（初始「第 1 页」）、「下一页 →」，靠右排列（legacy.css:1473-1480）。
8. 浮层：规则弹窗 `#cfgModal`（index.html:89-129）、处置弹窗 `#handleModal`（index.html:132-150）、命中样本右侧抽屉 `#sampleDrawer`（index.html:153-170）。另有一个未被使用的 `#toast`（index.html:172）。

分段/子视图：本页不调用 OpsSubview。样本抽屉内有两个 tab：「当前窗口」（规则加载后改写成「近N 分钟」）和「全部」（index.html:159-162，app.js:356-362）。

≤768px 差异：
- 外壳：侧栏变抽屉，点汉堡「☰」打开，点遮罩关闭（shell-nav.js:700-717）；出现底部 tab 栏（shell-nav.js:436-470）。
- KPI 网格：页面规则 `repeat(auto-fit, minmax(160px, 1fr))`（legacy.css:1340-1342）的选择器优先级高于外壳移动端的两列规则（shell.css:648），推断窄屏上按 160px 自适应排列，约两列。实际列数需浏览器确认。
- 事件表：OpsTable 改渲染卡片（shell-table.js:143-147）。COLUMNS 没有写 `mobile` 字段，所以首列 ID 升为卡片标题，标题下方小字「ID」；其余 11 列（含操作按钮）全部进「详情」折叠区，点「详情」展开、文字变「收起」（shell-table.js:32-40、75-87、96-108）。
- 筛选条只是换行，没有抽屉化；外壳把按钮、输入框、下拉的最小高度抬到 40px（shell.css:643、665-677）。
- 弹窗宽 520px，`max-width: calc(100vw - 32px)`（legacy.css:1495-1504）；抽屉宽 860px，`max-width: 100vw`，手机上铺满全屏（legacy.css:1607-1618）。
- 抽屉内样本表是普通 `<table>`，不会转卡片（app.js:384-385、404）。

## 3. 每个分区展示的数据

### 3.1 KPI

- 接口：`GET /f/latmon/api/overview`，无参数（app.js:152-161；handler.go:100-107）。
- 响应字段（overview.go:10-16）：`unhandled`、`today_new`、`hit_calls`、`max_lat_ms`、`users`。
- 口径（overview.go:20-53）：`unhandled` 为未处理事件数；`hit_calls` 为未处理事件 `hit_count` 之和；`max_lat_ms` 为未处理事件 `max_latency_ms` 最大值；`users` 为未处理事件下样本的去重 `username` 数，排除空用户名；`today_new` 为 `created_at` ≥ 今天零点的事件数，不分状态，零点按 CST（UTC+8）计算（handler.go:111-115）。
- 格式：计数用 `?? 0` 原样输出；最大延迟用 `fmtLatency`（app.js:155-159）。
- KPI 是全站全局值，不受筛选影响，翻页、切状态、点查询都不刷新 KPI。

### 3.2 判定规则摘要

- 接口：`GET /f/latmon/api/config`（app.js:61-68；handler.go:53-60）。
- 响应字段（model.go:33-41）：`threshold_ms`、`ratio_pct`、`window_sec`、`poll_sec`、`min_samples`、`updated_at`、`updated_by`。页面不用后两个。
- 后端兜底：库里无配置或某列为 0 时回落默认值，阈值 30000ms、占比 20、窗口 300 秒、周期 60 秒、最小样本 5（model.go:24-30、56-74；store.go:41-55）。
- 摘要模板（app.js:81-83）：`近 {win}内，同一渠道+模型的调用中延迟 ≥ {fmtLatency(threshold_ms)} 的占比 超过 {ratio_pct}% 即建事件（窗口内至少 {min_samples} 次调用才判定，每 {poll_sec} 秒检查一次）`。
- `windowLabel`：秒数能被 60 整除时写「N 分钟」，否则写「N 秒」，≤0 返回空串（app.js:71-75）。默认配置下摘要为「近 5 分钟内，同一渠道+模型的调用中延迟 ≥ 30.0s 的占比 超过 20% 即建事件（窗口内至少 5 次调用才判定，每 60 秒检查一次）」。

### 3.3 事件表

- 接口：`GET /f/latmon/api/events?{query}`（app.js:165-183、250-277；handler.go:118-146）。query 参数见第 4 节，固定带 `page` 与 `page_size=20`。
- 响应：`{items, total, page, page_size}`。`items[]` 字段（model.go:138-168）：`id`、`merge_key`、`station_id`、`channel_id`、`channel_name`、`model_name`、`threshold_ms`、`ratio_pct`、`sample_total`、`sample_hit`、`max_latency_ms`、`hit_count`、`stream_hits`、`nonstream_hits`、`first_seen`、`last_seen`、`status`、`resolution`、`handled_by`、`handled_at`、`created_at`、`token_count`、`avg_latency_ms`。
- 排序：服务端固定 `last_seen DESC, id DESC`（query.go:111-113）。表头不可点，前端不排序。
- 聚合字段：`token_count` 是该事件样本的去重 `token_id` 数，`avg_latency_ms` 是样本平均延迟取整（query.go:159-175）。`ratio_pct`、`sample_hit`、`sample_total` 是最近一次越线判定时的窗口快照（store.go:188-198）。
- 列定义（app.js:223-248）：

  | 列标题 | key | 宽度 | 显示规则 |
  |---|---|---|---|
  | ID | `id` | 64px | 原值 |
  | 主站 | `station_id` | 110px | 站点 ID 原值，不换成名称 |
  | 渠道 | `channel_name` | max 180px，可换行 | 转义后的渠道名，后接灰色小字「 #{channel_id}」 |
  | 模型 | `model_name` | max 200px，可换行 | 转义原值 |
  | 超标占比 | `ratio_pct` | 130px | 见下方「占比列」 |
  | 延迟(最大/平均) | `max_latency_ms` | 140px | `fmtLatency(max_latency_ms)`，后接灰色「 / {fmtLatency(avg_latency_ms)}」 |
  | 命中构成 | `stream_hits` | 190px | `stream_hits>0` 显示标签「流式首字 N」，`nonstream_hits>0` 显示标签「非流式耗时 N」，两者都为 0 显示 `-` |
  | 累计/令牌 | `hit_count` | 110px | 「{hit_count} 次」后接灰色「 / {token_count} 个」 |
  | 最近触发 | `last_seen` | 150px | `fmtTime` |
  | 状态 | `status` | 96px | 徽标：`unhandled` 红「未处理」、`handled` 绿「已处理」、`ignored` 灰「不需要处理」；其他值原样转义 |
  | 处置说明 | `resolution` | max 200px，可换行 | 转义原值，空即空白 |
  | 操作 | `_act` | 170px | 见第 5 节 |

- 占比列：标题在每次加载列表时按规则窗口改写为「近{windowLabel}超标占比」，例如「近5 分钟超标占比」（「近」与数字之间没有空格）；规则未加载时为「超标占比」（app.js:255-260）。单元格为 `{ratio_pct}%`，≥50 红（`#dc2626`）、≥30 橙（`#d97706`）、其余灰（`#64748b`），后接小字 `{sample_hit}/{sample_total}`（app.js:193-198；legacy.css:1331-1335、1429-1431）。
- 卡片头：左「延迟事件」，右「共 {当前页行数} 条」，没有数据时为空（shell-table.js:137-141）。

### 3.4 分页信息

- 每次加载成功后 `#pageInfo` 写成 `第 {page} / {pages} 页 · 共 {total} 条`，`pages = max(1, ceil(total/20))`（app.js:267-269）。

### 3.5 命中样本抽屉

- 接口：`GET /f/latmon/api/events/{id}/samples?scope=window|all&page=N&page_size=20`（app.js:364-411；handler.go:167-200）。后端只认 `scope=window`，其他值都按全部处理。
- `scope=window` 时只返回 `created_at ≥ 服务器当前时间 - window_sec` 的样本，`window_sec` 取实时配置（handler.go:176-186）。
- 响应：`{items, total, page, page_size, window_sec}`，`window_sec` 在非 window 范围时为 0。`total` 是当前范围内的总数（query.go:177-183）。
- `items[]` 字段（model.go:118-135）：`id`、`station_id`、`src_log_id`、`created_at`、`ingested_at`、`username`、`token_id`、`token_name`、`model_name`、`channel_id`、`channel_name`、`request_id`、`latency_ms`、`is_stream`、`group`、`event_id`。页面只用 `created_at`、`latency_ms`、`is_stream`、`username`、`token_name`、`request_id`。
- 排序：`created_at DESC, id DESC`（query.go:207）。
- 表头：时间、延迟、类型、用户、令牌、请求 ID（app.js:404-406）。时间用 `fmtTime(created_at)`；延迟用 `fmtLatency`（红色加粗样式 `.lm-lat-max`）；类型为标签「流式首字」或「非流式耗时」；用户、令牌、请求 ID 为空显示 `-`；请求 ID 等宽字体（app.js:386-396）。
- 表上方说明：`{scopeNote}共 {total} 条，按时间倒序显示第 {from}-{to} 条`。`scopeNote` 在 window 范围为 `近{windowLabel(window_sec) || '一个窗口'}内`，在全部范围为「全部历史」（app.js:397-403）。例：「近5 分钟内共 37 条，按时间倒序显示第 1-20 条」。
- 抽屉标题「事件 #{id} 的命中样本」（app.js:349）。

## 4. 筛选与控件

| 控件 | 类型 | 默认 | 可选项 / 取数 | 请求参数 | 变化时 |
|---|---|---|---|---|---|
| 状态（index.html:56-60） | 4 个 `div.lm-pill` | 未处理 | 未处理 `unhandled` / 全部 `''` / 已处理 `handled` / 不需要处理 `ignored` | `status`，全部时不传 | 点击即切换高亮、回到第 1 页并请求列表（app.js:431-439） |
| 主站 `#f-station`（index.html:62-63） | select | 「全部」（值 `''`） | 见下方「站点下拉」 | `station` | 改变不触发请求，点「查询」才生效 |
| 渠道 ID `#f-channel`（index.html:64-65） | number，占位「如 12」 | 空 | 自由输入 | `channel_id`（原样字符串，后端非整数或 ≤0 时忽略，handler.go:123，query.go:44） | 同上 |
| 模型 `#f-model`（index.html:66-67） | text，占位「模型名（模糊匹配）」 | 空 | 自由输入，前后去空格 | `model`，后端 `LIKE %x%` 且转义 `\ % _`（query.go:48-55、76-80） | 同上 |
| 最慢超过 `#f-minlat`（index.html:68-69） | number，占位「秒」 | 空 | 秒 | 仅 >0 时传 `min_latency_ms = round(秒×1000)`，后端筛 `max_latency_ms ≥`（app.js:174-175，query.go:64-67） | 同上 |
| 最近触发 `#f-start` / 至 `#f-end`（index.html:70-73） | datetime-local，title「最近一次触发的起始时间」/「最近一次触发的结束时间」 | 空 | 浏览器本地时区解析成 Unix 秒，空值不传（app.js:49-53） | `start`、`end`，后端筛 `last_seen ≥ start`、`last_seen ≤ end`（query.go:56-63） | 同上 |
| 查询 `#btn-query` | 主按钮 | — | — | — | 回到第 1 页并请求列表（app.js:441-444） |
| 重置 `#btn-reset` | 按钮 | — | — | — | 清空渠道 ID、模型、最慢超过、两个时间与主站，回到第 1 页并请求列表；**不重置状态胶囊**（app.js:446-453） |

- 站点下拉取数：`GET /f/latmon/api/stations` 返回 `{items:[{id,name}]}`，只列注册表里标记为主站（`IsMain`）的站点，名称为空时用 id（handler.go:34-50）。不过滤「延迟预警定时拉取」已关闭的站。请求失败时静默，下拉只剩「全部」（app.js:137-148）。
- 回车：输入框没有键盘事件，回车不会查询。
- 逐项清空：外壳 OpsClearable 认 `.lm-filter` 容器，给 text、number、datetime-local 输入框加「×」按钮，有值时显示，`aria-label` 为「清空」+占位文字（无占位为「清空输入」）。点「×」清空、派发 input/change 事件，并点击 `#btn-query`，即回到第 1 页重新查询（shell-nav.js:191-253）。select 不加「×」。
- 分页：每页固定 20 条（app.js:10）。「← 上一页」在第 1 页时不响应；「下一页 →」在 `page×20 ≥ total` 时不响应（app.js:455-465）。两个按钮从不置灰。后端事件接口 `page_size` 合法范围 1–100，越界回落 20（handler.go:15-18、266-276）。
- 持久化：无。没有 localStorage，也不写 URL，刷新页面后全部回到默认值。
- 抽屉 tab：每次打开抽屉都重置为 window 范围第 1 页（app.js:345-353）。点另一个 tab 时回到第 1 页并重新请求；点当前 tab 不响应（app.js:477-485）。抽屉每页 20 条（app.js:342）；总页数 ≤1 时隐藏页脚；页脚显示「第 p / P 页」，「上一页」「下一页」在边界处置灰（app.js:414-421、487-497）。

## 5. 操作

### 5.1 修改规则

- 入口：规则条主按钮「修改规则」，带 `data-ops-write`（index.html:51-52）。规则未加载成功时点击无任何反应（app.js:86-89）。
- 弹窗标题「修改判定规则」（index.html:91）。字段（index.html:93-117）与回填（app.js:90-95）：

  | 标签 | 单位文案 | 回填值 | HTML 属性（不会被校验） |
  |---|---|---|---|
  | 延迟阈值 | 秒 | `round(threshold_ms/1000)` | min=1 step=1 |
  | 超标占比门槛 | %（严格大于才建事件） | `ratio_pct` | min=1 max=100 step=1 |
  | 判定窗口 | 分钟 | `round(window_sec/60)` | min=1 step=1 |
  | 轮询周期 | 秒 | `poll_sec` | min=10 max=3600 step=1 |
  | 最小样本数 | 次（窗口内调用不足此数不判定） | `min_samples` | min=1 max=10000 step=1 |

- 提示文案（index.html:118-121）：「最小样本数是防误报的关键：窗口里只有 1 次调用且刚好超阈值，占比就是 100%，据此报警是纯噪声。改动立即对下一轮判定生效，无需重启。」
- 提交「保存」：请求体 `{threshold_ms: round(秒×1000), ratio_pct, window_sec: round(分钟×60), poll_sec, min_samples}`，不传 `operator`（app.js:105-113）。`PUT /f/latmon/api/config`，`Content-Type: application/json`（app.js:122-126）。
- 前端校验：任一字段转换后为 0、空或 NaN 时，在弹窗内红字区 `#cfgErr` 显示「所有字段均需填写正整数」，不发请求（app.js:114-120）。打开弹窗时清空该区（app.js:95）。
- 后端校验（model.go:79-96，handler.go:76-91），失败为 400，文案显示在 `#cfgErr`（app.js:130-131）：
  - 「请求体解析失败」
  - 「延迟阈值需在 1..86400000 毫秒之间」
  - 「命中占比需在 1..100 之间」
  - 「判定窗口需在 60..86400 秒之间」
  - 「轮询周期需在 10..3600 秒之间」
  - 「最小样本数需在 1..10000 之间」
- 成功：关闭弹窗，toast「规则已保存，下一轮判定生效」（ok），重新读取规则并刷新摘要（app.js:127-129）。列表、KPI 不刷新。
- 「取消」关闭弹窗（app.js:468）。遮罩没有点击处理，点遮罩不关闭；没有 ESC 处理；没有右上角关闭键。「保存」按钮本身没有 `data-ops-write`，只靠入口按钮置灰拦截。

### 5.2 处置

- 入口：`status === 'unhandled'` 的行显示主按钮「处置」，带 `data-ops-write`（app.js:213-215）。
- 弹窗标题「处置事件 #{id}」（app.js:287）。单选「已处理」（默认选中）/「不需要处理」（index.html:136-139，app.js:289-290）。文本框占位「填写处理方案，或不需要处理的原因（必填）」，每次打开清空（index.html:140，app.js:288）。说明文案：「处置后该事件不再累加新样本；同一渠道模型再次超标会新建独立事件，不带入本次结论。」（index.html:141-143）。
- 前端校验：说明去空格后为空时 toast「请填写处理方案或原因」（err），不发请求（app.js:302-306）。
- 请求：`POST /f/latmon/api/events/{id}/handle`，体 `{status: 'handled'|'ignored', resolution}`，不传 `operator`（app.js:309-313）。
- 成功：关闭弹窗，toast「已处置」（ok），并行刷新 KPI 与列表（app.js:314-316）。
- 失败：toast「处置失败：{error}」（err），弹窗保持打开（app.js:317-319）。后端可能的文案（handler.go:211-232，query.go:230-252）：「id 非法」「请求体解析失败」「latmon: 非法处置状态 "…"」「latmon: 处理方案或原因必填」「latmon: 事件不存在或已被处置」（400）。
- 「取消」关闭弹窗并清掉当前事件 id（app.js:294-297、471）。确认按钮文案为「确认」（index.html:147）。遮罩与 ESC 都不关闭。

### 5.3 改回未处理

- 入口：非未处理状态的行显示按钮「改回未处理」，带 `data-ops-write`（app.js:216-219）。
- 二次确认：`OpsUI.confirm({title:'改回未处理', message:'事件 #{id} 将重新开始接收新的超标样本，告警收敛也会重置。确认？', danger:false})`，按钮为默认「取消」/「确认」，确认按钮为主色而非红色（app.js:323-327；shell-nav.js:121-139）。
- 请求：`POST /f/latmon/api/events/{id}/reopen`，无请求体（app.js:330）。
- 成功：toast「已改回未处理」（ok），并行刷新 KPI 与列表（app.js:331-332）。失败：toast「操作失败：{error}」（err）（app.js:333-335）。后端文案：「事件不存在」（404）、「latmon: 事件已是未处理态」「latmon: 该组合已有未处理事件，无需改回」（400）（handler.go:236-251，query.go:259-284）。

### 5.4 查看样本

- 每行都有「样本」按钮，不受权限限制（app.js:212）。点击打开抽屉，范围重置为 window、第 1 页（app.js:345-353）。
- 关闭方式：右上「关闭」按钮，或点抽屉外的遮罩（只在点到遮罩本体时关闭，点内容区不关）（index.html:157，app.js:474、498-501）。没有 ESC 处理。抽屉是纯展示，不受铁律 12 约束。

### 5.5 权限控制

- 带 `data-ops-write` 的元素：「修改规则」（index.html:51-52）、行内「处置」「改回未处理」（app.js:214-218）。
- 初始化末尾对整页调用 `OpsPerm.applyReadonly(document.body)`（app.js:527-528），每次列表重渲染后对 `#listMount` 再调用一次（app.js:271-272）。当前用户对 `latmon` 的级别不是 `write` 时（含缺失），这些按钮被设为 `disabled`、加 `.ops-readonly-disabled`，没有 title 时补 title「只读权限，无法操作」（shell-nav.js:549-574）。
- 只读用户仍可查看列表、KPI、规则摘要和样本抽屉。
- 服务端：`/f/latmon/` 下 POST/PUT/DELETE/PATCH 要求 write 级别，否则回 403 纯文本 `forbidden`（server.go:203-212，authz/perm.go:11-31），页面显示为 `HTTP 403`。

## 6. 自动刷新/轮询间隔、请求并发与竞态处理

- 页面没有任何轮询或定时器。数据只在这些时机刷新：初始化；切状态、查询、重置、翻页（只刷新列表）；处置或改回成功（KPI 与列表）；保存规则（只刷新规则摘要）（app.js:279-281、523-530）。
- 后端判定任务：调度器每 10 秒唤醒一次，按配置的 `poll_sec`（默认 60 秒）真正执行（poll_job.go:31-36、58-69；feature.go:60-68）；只拉标记为主站且未关闭延迟预警的站点（poll_job.go:110-113）。新事件要等用户操作后才出现在页面上。
- 外壳：每 5 分钟调用 `/api/session/keepalive`，返回 401 时整页跳 `/login?expired=1`（shell-nav.js:69-87）；顶栏时钟每秒刷新（shell-nav.js:732-737）。
- 初始化顺序：绑定事件 → 并行读规则与站点列表 → 并行读 KPI 与列表 → 整页施加只读 → 处理深链（app.js:523-530）。规则在首次渲染列表前已加载，所以首屏占比列标题就带窗口长度。
- 竞态：列表请求没有序号或取消，快速切换胶囊或连续点查询时，先发后到的响应会覆盖后发的结果（app.js:250-277）。样本请求同样没有保护，快速切 tab、翻页或连续打开不同事件时可能显示旧结果（app.js:364-411）。
- 重复提交：「保存」「确认」在请求期间不置灰，可重复提交。重复处置时第二次会得到「latmon: 事件不存在或已被处置」。

## 7. 状态：加载中、空数据、错误（文案）、部分失败

- 加载中：
  - 列表：筛选条右侧 `#msg` 显示「加载中…」，成功或失败后清空（app.js:251、270、274）。表格在加载期间保留旧内容。
  - 规则摘要：初始「加载中…」（index.html:50）。
  - KPI：初始 `-`（index.html:23 等）。
  - 抽屉：「加载中…」（app.js:367）。
- 空数据：
  - 列表：「暂无延迟事件」（app.js:265）。
  - 抽屉 window 范围：「当前窗口内没有超标调用（该事件可能已恢复，切「全部」看历史）」（app.js:380）。
  - 抽屉全部范围：「暂无样本」（app.js:381）。
- 错误：
  - 列表：toast「加载失败：{error}」（err），表格与分页文字保持上一次内容（app.js:273-276）。
  - 规则：摘要处显示「规则读取失败：{error}」（app.js:65-67）。
  - KPI：静默失败，保持 `-`（app.js:160）。
  - 站点下拉：静默失败（app.js:147）。
  - 抽屉：「加载失败：{error}」（app.js:408-410）。
- 部分失败：KPI、规则、站点、列表四路互相独立，任一路失败不影响其他路渲染。
- 会话失效：接口被 302 到登录页，`api()` 拿到 200 的 HTML，JSON 解析被静默吞掉，返回 `null`（app.js:20-27）。结果是列表报 toast「加载失败：」加浏览器 TypeError 文本，规则摘要停在「加载中…」。整页跳登录要等外壳 keepalive 发现 401。

## 8. 跳转与深链

- 入站深链：钉钉延迟告警末行「[查看详情]」链接为 `{OPS_SITE_BASE_URL}/f/latmon/?event={id}`（poll_job.go:281，alert.go:217-235，feature.go:24-28）。未配置 `OPS_SITE_BASE_URL` 时是相对路径，钉钉里不可点。
- 深链行为（app.js:516-521）：初始化结束后对该 id 调用 `openSamples`，抽屉打开在 window 范围第 1 页。
  - 不校验事件是否存在。样本接口不检查事件，id 不存在时显示 window 空态文案。
  - 不改列表筛选（列表仍是「未处理」第 1 页），不高亮对应行。
  - 不从 URL 移除 `event`，刷新页面会再次打开抽屉。
  - `GET /f/latmon/api/events/{id}`（handler.go:149-164）存在，但页面没有调用。
- 在 SPA iframe 内访问时 iframe src 不带 query（main.tsx:371），深链只在直接打开 `/f/latmon/?event=…` 时生效。
- 出站：页面本身没有指向其他页面的链接，只有外壳导航。
- 其他消费者：errmon 列表页移动端子视图「延迟预警」调用 `GET /f/latmon/api/events?page_size=50`，用 OpsTable 卡片渲染，标题「延迟预警事件」，空态「暂无延迟预警事件。采样未触发阈值时此处为空。」（errmon/ui/app.js:398-432）。改接口字段时需同时考虑它。

## 9. 依赖的外壳全局对象与语义

- `OpsTable.render(mount, {columns, rows, title, empty})`（shell-table.js:126-218）：列支持 `key`、`title`、`width`、`maxWidth`、`className`、`render(value,row)`；`render` 返回的 HTML 由调用方负责转义，无 `render` 时组件转义 `row[key]`（shell-table.js:28-30）。宽屏渲染表格，空数据时整行显示 `empty`（默认「暂无数据」）。窄屏（`max-width: 768px`）渲染三层卡片，按 `mobile` 字段分层，缺省进折叠区，没有 primary 时首列作标题（shell-table.js:10-14、32-40）。跨断点时用上次参数自动重渲染（shell-table.js:110-124），重渲染不会调用 OpsPerm。卡片头右侧计数是 `rows.length`（shell-table.js:140）。
- `OpsTable.esc`：转义 `& < > " '`，null 转空串（shell-table.js:16-20）。
- `OpsUI.toast(text, {type})`：写入动态创建的 `#ops-shared-toast`，`type` 只认 `ok` 与 `err`，其他值为中性样式；默认 2200ms 后消失（shell-nav.js:95-117）。
- `OpsUI.confirm({title, message, danger, confirmText, cancelText})` 返回 `Promise<boolean>`：默认标题「请确认」、按钮「确认」「取消」；`danger` 只有显式 `false` 才是主色按钮，否则红色；点遮罩被吞掉不关闭；按 ESC 视为取消，按 Enter 视为确认；打开后焦点在确认键（shell-nav.js:119-172）。
- `OpsPerm.applyReadonly(root, featureId?)`：等 `/api/nav` 加载完，feature id 缺省从 `OPS_ACTIVE` 取冒号前部分；只有 `write` 放行（shell-nav.js:521-578）。`/api/nav` 的 level：超管或未启用 Authz 时全部 `write`，其他用户取角色权限（server.go:323-343）。
- `OpsClearable`：自动增强，规则见第 4 节（shell-nav.js:191-253）。
- `window.OPS_ACTIVE = "latmon"`：用于侧栏高亮、顶栏标题、权限 feature id、底部 tab 高亮。
- 全站弹窗滚动锁只观察 `.ops-modal-overlay`、`.ops-confirm-overlay`、`.ops-drawer-overlay` 与 `.drawer`（shell-nav.js:821-848），不包括 latmon 的 `.lm-modal-overlay`、`.lm-drawer-overlay`。
- iframe 嵌入时（SPA 外壳）：不渲染侧栏顶栏，body 加 `ops-embed`，仍加载权限缓存（shell-nav.js:850-867）；窄屏自适应高度模式下 `.lm-modal-overlay`、`.lm-drawer-overlay` 按外层可见区域定位（shell.css:376-384）。
- 未使用：OpsSubview、OpsPortalSites、OpsUI.alert。

## 10. 已知怪癖或看起来像 bug 的行为（只记录，不修）

1. 「改回未处理」确认文案说「告警收敛也会重置」，但 `ReopenEvent` 只更新 `lat_event`，不删除 `lat_alert_state`；`alertGate.Resolve` 没有调用方。改回后的事件已有收敛记录，不会再推钉钉（app.js:325；query.go:280-283；alert_gate.go:53-58；poll_job.go:253）。
2. 唯一索引 `uq_lat_event_open ON lat_event(merge_key, status)` 覆盖全部状态，不是只约束未处理态（migrations.go:100-103）。按定义推断（未实测）：同一渠道+模型的第二个事件被处置为与前一个事件相同的状态时，UPDATE 会违反唯一约束，toast 显示「处置失败：」加 SQLite 原始错误文本。现有测试没有覆盖这一路径。
3. 存储层在「不存在或已被处置」时返回普通 error，handler 的 `sql.ErrNoRows` 分支不会命中，实际返回 400，文案带「latmon: 」前缀（handler.go:223-230；query.go:248-250）。
4. 规则弹窗把阈值按秒、窗口按分钟取整回填。库里是 1500ms 时弹窗显示 2，原样保存就变成 2000ms（app.js:90-92、108-110）。
5. 占比、周期、最小样本数填小数时，请求体带小数，Go 按 int 解析失败，提示「请求体解析失败」；负数能通过前端非零检查，由后端报范围错误（app.js:109-118；handler.go:77-79）。
6. 后端校验文案按毫秒和秒写（如「判定窗口需在 60..86400 秒之间」），表单填的是秒和分钟；文案里的「命中占比」与表单标签「超标占比门槛」不一致（model.go:80-94；index.html:94-116）。
7. 保存规则后只刷新摘要，占比列标题要等下一次列表请求才更新为新窗口（app.js:127-129、255-260）。
8. 占比列标题「近N 分钟超标占比」暗示实时值，实际是最近一次越线时的快照。事件恢复后不再越线，快照不再更新（store.go:188-198；poll_job.go:150-153）。
9. 「主站」列显示 `station_id` 原值，而站点下拉显示名称（app.js:225、141-145）。
10. 卡片头「共 N 条」是当前页行数，分页条「共 total 条」是总数，两个数字不同（shell-table.js:140；app.js:268-269）。
11. 跨 768px 断点时 OpsTable 自动重渲染，不会重新施加只读，「处置」「改回未处理」对只读用户重新可点；点击后服务端回 403，提示「处置失败：HTTP 403」或「操作失败：HTTP 403」（shell-table.js:115-124；app.js:24-26）。
12. latmon 的弹窗与抽屉不在全站滚动锁的选择器里，打开时 body 不加 `ops-modal-open`，背景可滚动；嵌入 SPA 时外层也读不到锁定状态（shell-nav.js:823；mobile-frame.ts:16）。
13. 页面自带的 `<div class="ops-toast" id="toast">` 从未使用，OpsUI 另建 `#ops-shared-toast`（index.html:172；shell-nav.js:95-104）。
14. 规则读取失败时，「修改规则」点击无反应也无提示（app.js:86-89）。
15. 「重置」不重置状态胶囊；KPI 不随筛选、翻页刷新（app.js:446-453）。
16. 状态胶囊是 `div`，不能用键盘聚焦或触发（index.html:57-60）。
17. `fmtLatency` 对 ≤0 显示 `-`，后端告警的 `formatLatency` 显示 `0ms`，而代码注释称两者同口径（app.js:30-37；alert.go:268-276）。
18. 页面时间按浏览器本地时区显示，「今日新增」和钉钉告警按 CST 计算（app.js:39-46；handler.go:109-115；poll_job.go:307）。
19. 保存规则和处置都不传 `operator`，`updated_by`、`handled_by` 恒为空；页面也不展示这两个字段（app.js:107-113、312；handler.go:62-71、202-207）。
20. errmon 移动端子视图把状态 `open` 映射为「⚠ 未处理」、`handled` 映射为「已处理」，latmon 实际返回 `unhandled`/`ignored`，这两种状态会显示原始英文值加灰色徽标（errmon/ui/app.js:417-420；model.go:12-16）。
21. 站点下拉包含已关闭「延迟预警定时拉取」的主站，选了也只会查到历史事件（handler.go:41；poll_job.go:111）。
22. 深链指向不存在的事件时显示「当前窗口内没有超标调用（该事件可能已恢复，切「全部」看历史）」，不提示事件不存在（handler.go:167-200；app.js:378-381）。
23. 「上一页」「下一页」从不置灰，到边界时点击无反馈（app.js:455-465）。
