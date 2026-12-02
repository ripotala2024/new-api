# 渠道余额监控（datasource-monitor）旧页对等清单

基线提交 `aa3c8f384`。本文记录 `/f/datasource/monitor` 在该提交时的实际行为，作为 React 原生页面的对齐基线。只记录现状，疑似缺陷集中写在第 10 节，不在此修复。

引用约定：
- `monitor.html` 指 `internal/feature/datasource/ui/monitor.html`，页面脚本全部内联在该文件 65–499 行。
- 不带目录的 `*.go`（`feature.go`、`upstream_handler.go`、`monitor_handler.go`、`balance_job.go`、`consume_job.go`）指 `internal/feature/datasource/` 包；`upstream_store.go`、`alert_state_store.go` 指 `internal/shell/datasourcestore/` 下的文件。
- `userbalance/handler.go`、`userbalance/types.go`、`userbalance/model.go` 指 `internal/feature/userbalance/` 下的文件。
- `shell-nav.js`、`shell-table.js`、`shell.css` 在 `internal/shell/server/static/`；`server.go`、`group.go` 在 `internal/shell/server/`；`authz/perm.go` 在 `internal/shell/`。
- `legacy.css` 指 `web/src/legacy.css`，本页样式在 2500–2562 行；`dashboard/ui/index.html` 指 `internal/feature/dashboard/ui/index.html`。

通用口径：
- 金额一律写成 `'$' + 数值.toFixed(2)`，没有千分位，null 显示 `—`（monitor.html:109、112、128、153）。负数显示为 `$-12.34`。
- 页面直接 `fetch`，先 `await r.json()` 再看 `r.ok`，失败抛 `d.error || '加载失败'` 等兜底文案（monitor.html:273-275）。后端错误体为 `{"error":"…","code":"upstream_error"}`（upstream_handler.go:749-751）。外壳 403 是纯文本 `forbidden`（server.go:209-211），数据源存储不可用时接口回纯文本 503（feature.go:211-213），二者都不是 JSON。
- 时间：「最近检查」用相对时间；移动端分段里的「最近检查」用 `toLocaleString('zh-CN')`，按浏览器本地时区。

## 1. 页面目的与入口（含 URL query 参数、默认值）

- 用途：查看被监控上游站点（渠道供应商）的余额、消耗、阈值与告警状态；点行展开近 7 日趋势；单站或全部即时测余额；配置告警阈值与联系人；静默告警。副标题原文：「5 分钟采集一次余额 · 低于阈值钉钉通知 · 点击行展开 7 日趋势 · 站点信息见「上游站点」页」（monitor.html:13）。
- 服务端：`GET /f/datasource/monitor` 返回 ui/monitor.html（feature.go:187），与 API 是否可用无关。数据源存储不可用（例如缺 `OPS_SECRET_KEY`）时，`GET /api/upstream/targets` 回 503 纯文本「datasource store unavailable (check OPS_SECRET_KEY)」，其余本页用到的接口不注册（feature.go:81-89、211-213）。
- 导航：不是独立 Feature，而是 `/api/nav` 注入的虚拟项，id `datasource-monitor`，标题「渠道余额监控」，路径 `/f/datasource/monitor`，放在「监控」组。只有当前用户能看到 `datasource` 时才注入，权限级别复用 `datasource` 的 level（server.go:375-390；group.go:28）。
- 页标题「渠道余额监控 · ops-site」（monitor.html:6），body `data-ops-page="datasource-monitor"`（monitor.html:10）。`window.OPS_ACTIVE = "datasource-monitor"` 在内联脚本里赋值，晚于 shell-nav.js 加载（monitor.html:62、66），见第 10 节。
- 移动端底部 tab「余额」的 href 就是本页，在本页与用户余额页都高亮（shell-nav.js:439）。
- 鉴权：页面与接口都在 `/f/datasource/` 下，读需要 `datasource` 读权限，写方法（POST/PUT/DELETE/PATCH）需要写权限（server.go:190-219）。移动端「用户余额」分段另外请求 `/f/userbalance/api/watches`，需要 `userbalance` 读权限。
- URL query：无。页面不读 query。
- 默认值：按「当前余额」降序；没有展开行；没有筛选与分页（monitor.html:72）。

## 2. 布局分区（按显示顺序；PC 与 ≤768px 移动端差异；分段/子视图 tab）

PC 显示顺序：

1. 外壳侧栏与顶栏。顶栏标题「渠道余额监控」来自 `/api/nav`（shell-nav.js:596-606）。
2. 页头 `.ops-page-lead`（monitor.html:12-17）：左侧副标题；右侧「⟳ 刷新」按钮，title「立即重新拉取余额与消耗」，按钮内 `#refreshAgo` 显示上次加载距今时间（legacy.css:2503-2508）。
3. 表格卡（monitor.html:19-38）：卡头左「被监控站点」，右侧固定说明「点击表头排序 · 点击行展开趋势」（不是行数）。手写 `<table>`，10 列，`<tbody id="tbody">` 由脚本整体重写。
4. 展开行：点击某行后紧跟一行 `.detail-row`，内部双栏，左为趋势图，右为风险跑道、四格指标、说明与联系人（monitor.html:139、155-177；legacy.css:2522-2523）。同一时间最多展开一行。
5. 配置模态 `#cfgModal`（monitor.html:41-60）。

≤768px 差异：
- 外壳：侧栏变抽屉，出现底部 tab 栏。
- 分段条：`OpsSubview.init` 在页面加载时视口 ≤768px 才安装（shell-nav.js:387-392），插在内容区上方，两段「渠道余额」「用户余额」，默认选中左段（monitor.html:463-498；shell-nav.js:403-424）。
  - 「渠道余额」是 `keep:true`，即本页原生内容；切回时不重绘，排序与展开状态保留（shell-nav.js:347-371）。
  - 「用户余额」每次点选都重新请求 `/f/userbalance/api/watches`，用 OpsTable 卡片渲染进分段挂载点，同时隐藏原生内容（shell.css:551-552）。
- 主表仍是表格，卡片容器可横向滚动（shell.css:463-464；legacy.css:2797-2805）。表头排序和点行展开照常可用。
- 展开面板在 ≤820px 时改为单栏（legacy.css:2556）。
- 外壳把按钮与输入框最小高度抬到 40px（shell.css:665-677）。

## 3. 每个分区展示的数据

### 3.1 站点列表

- 接口：`GET /f/datasource/api/upstream/targets?view=monitor`（monitor.html:270-283；upstream_handler.go:142-167）。手动刷新时带 `cache:'no-store'`，其余调用用默认缓存策略（monitor.html:273）。
- `view=monitor` 的后端口径（upstream_handler.go:142-167、194-261）：
  - 只返回启用的站点，按 id 升序（upstream_store.go:224-227）。
  - `name` 在设置了渠道别名时换成别名，否则用真实站点名；不下发别名原文（upstream_handler.go:125-132、212-216）。
  - `base_url_masked` 只保留协议、顶级域名和端口，形如 `https://***.com`；RPA 站点在此视图下同样打码（upstream_handler.go:106-123、205-211）。
- 响应 `{targets:[…]}`，每项字段（upstream_handler.go:54-80）：`id`、`name`、`base_url_masked`、`sk_masked`、`threshold`、`enabled`、`balance`（可为 null）、`state`、`today_consumed`、`last7_consumed`、`month_consumed`、`total_consumed`、`last_checked`、`user_id`、`contact_type`、`contact`、`invoice_type`、`star_marked`、`site_type`、`rpa_currency`、`rpa_adapter`、`alerts`（无告警时省略；每项 `type`、`sent_count`、`acked`、`last_at`，upstream_handler.go:82-88）。页面不使用 `sk_masked`、`user_id`、`rpa_currency`、`rpa_adapter`。
- 取值口径：
  - `balance`、`last_checked` 来自最近一次成功采集；new-api 站点余额是 quota/500000 的美元数（upstream_handler.go:217-225；balance_job.go:80-82）。
  - `state`：没有成功采集为 `unknown`；阈值 ≤0 为 `ok`；余额 < 阈值为 `below`（upstream_handler.go:199、222；balance_job.go:70-78）。
  - 消耗：今日、近 7 日（含今天的 7 个自然日）、本月来自消耗采集任务，只对 new-api 站点运行；RPA 页面抓到的数值优先覆盖对应列（upstream_handler.go:226-253；consume_job.go:42）。日期按服务器本地时区切分（upstream_handler.go:137-140）。消耗字段是非空数值，没有数据时为 0。
- 列定义（monitor.html:25-35、125-138）：

  | 列标题 | 排序键 | 显示规则 |
  |---|---|---|
  | 站点 | `name` | `star_marked` 时前缀橙色「★」（title「重点渠道」）；粗体站点名；下方灰色小字 `base_url_masked`；再下方是行内测试结果区 |
  | 当前余额 | `balance` | `$x.xx` 或 `—`；`state==='below'` 或余额 <0 时红色，否则有值为绿色，无值无颜色（legacy.css:2516-2517） |
  | 阈值 | `threshold` | `$x.xx`，0 显示 `$0.00` |
  | 今日消耗 | `today` | `$x.xx` |
  | 近7日 | `last7` | `$x.xx` |
  | 本月 | `month` | `$x.xx` |
  | 累计 | `total` | `$x.xx` |
  | 最近检查 | `checked` | 相对时间「N秒前 / N分钟前 / N小时前 / N天前」，无值 `—`，灰色小字（monitor.html:123、133、145-151） |
  | 状态 | — | 徽标：`ok` 绿「正常」、`below` 红「⚠ 低于阈值」、`unknown` 灰「未知」，其他值原样；后接告警控件，见 5.4 |
  | 操作（右对齐） | — | 「刷新」（title「立即刷新该渠道余额」）、「配置」 |

- 排序（monitor.html:76-108）：
  - `star_marked` 的行永远排在最前，组内再按排序键。
  - 默认 `balance` 降序，表头初始就带 `sort-desc` 与「▼」（monitor.html:27、72）。
  - 点击当前列切换升降序，点击其他列改为该列升序；被点列箭头改为「▲」或「▼」，其他列的 class 被清掉（monitor.html:78-83）。
  - 取值：字符串用 `localeCompare`；`balance` 为 null 时取 -1；消耗类同样以 -1 兜底；`checked` 无值取 0（monitor.html:87-99）。
  - 「状态」「操作」列不可排序。
- 行样式：`enabled` 为假的行半透明（monitor.html:125）；行内测试中加 `is-testing`，浅黄底加左侧橙色竖条（legacy.css:2519）。
- 没有分页，一次渲染全部行。

### 3.2 展开面板（近 7 日趋势）

- 接口：`GET /f/datasource/api/upstream/targets/{id}/trend`（monitor.html:250-266；upstream_handler.go:364-380）。同一站点结果缓存在 `trendCache`，再次展开不再请求（monitor.html:73、254、259）。
- 响应（upstream_handler.go:396-431）：
  - `name`：别名脱敏后的名称。
  - `current_balance`：最近一次成功余额，没有为 0。
  - `today_consumed`：日表最后一行的 `Consumed`。
  - `avg_daily`：日表 `Consumed` 平均值。
  - `days_left`：`current_balance / avg_daily`，`avg_daily ≤ 0` 时为 null。
  - `daily[]`：日表行，日期 ≥ 服务器当前日期往前 7 天，字段是大写开头的 `Date`、`OpenBalance`、`CloseBalance`、`Consumed`、`Recharged`、`MinBalance`（结构体没有 json tag，upstream_store.go:81-88；upstream_handler.go:377）。
  - `history[]`：近 7×86400 秒内的成功采集点，字段 `ts`、`balance`（upstream_handler.go:378、390-394；upstream_store.go:284-294）。
- 左栏趋势图（monitor.html:159-166、206-248）：
  - 标题「近 7 日趋势」，图例「余额」（蓝）与「日消耗」（浅靛）。
  - 内联 SVG，viewBox 520×150，宽度自适应（legacy.css:2532）。日消耗为底部对齐的柱子，最高占绘图区 55%，按最大值归一；余额为蓝色折线加渐变面积，按最小到最大归一并留 10% 顶部余量，末点画实心圆。
  - X 轴只标首尾两个 `Date`。没有 Y 轴刻度，没有悬浮提示。
  - 未缓存时先显示「加载中…」；两组数据都为空时显示「暂无采集数据」；请求失败时显示红字「趋势加载失败：{error}」。
- 右栏风险跑道（monitor.html:179-197）：
  - 余额 `bal` 取趋势的 `current_balance`，否则取行的 `balance`（null 视为 0）；今日消耗取趋势的 `today_consumed`，否则取行的 `today_consumed`。
  - 已欠费：行 `balance` 不为 null 且 `bal ≤ 0`。此时大字「已欠费」（20px），说明「请尽快充值」，进度条满格红色。
  - 否则可用天数取趋势 `days_left`，没有趋势时用 `bal / 今日消耗`（今日消耗为 0 时为空）。大字为取整天数加小字「天」，或「—」；说明「预计可用」。
  - 进度条以 30 天为满格，最少 4%；颜色：<7 天红 `#dc2626`，<15 天橙 `#ea580c`，其余绿 `#16a34a`，未知灰 `#94a3b8`。
  - 跑道下方小字：`按近 7 日均耗 {$avg}/日 · 当前余额 {$bal}`，`avg` 取趋势 `avg_daily`，为 0 或缺失时取今日消耗。
- 四格指标（monitor.html:198-203）：「今日消耗」（同跑道的今日消耗）、「近 7 日消耗」「本月消耗」「累计消耗」（取行数据）。
- 说明条：`site_type` 非空且不是 `new-api` 时显示「站点类型「{site_type}」暂不采集真实消耗，消耗数据为空属预期。」（monitor.html:157、169）。
- 联系人行：任一字段非空时显示，依次为「联系方式 {contact_type}」「联系人 {contact}」「开票 {invoice_type}」，空字段不显示（monitor.html:170-174）。

### 3.3 移动端「用户余额」分段

- 接口：`GET /f/userbalance/api/watches`，无参数（monitor.html:469；userbalance/handler.go:324-383）。
- 响应 `{watches:[…]}`，每项为名单字段 `id`、`station_id`、`kind`、`object_id`、`object_name`、`owner`、`threshold`、`expiry_days`、`enabled`、`created_at`（userbalance/model.go:44-55），加上 `state`、`expiry_state`、`balance`、`balance_display`、`threshold_display`、`currency_symbol`、`last_checked_at`、`alert_sent_count`、`alert_acked`（userbalance/types.go:92-103）。
  - `state`、`balance`、`last_checked_at` 来自后台采集任务的最近一次结果，从未采集时为空串或 0。
  - `threshold_display` 只在名单设置了覆盖阈值时有值。
  - `expiry_state` 来自过期告警的收敛记录（`soon`/`expired`），没有记录时为空（userbalance/handler.go:357-379）。
- 卡片（monitor.html:473-494）：标题「用户余额监控」，空态「暂无监控名单。到「用户余额监控」页添加对象后在此查看。」。

  | 列 | 层级 | 显示 |
  |---|---|---|
  | 对象 `object_name` | primary（卡片标题） | 转义原值 |
  | 余额 `balance_display` | primary（右侧数值） | `balance_display`，为空时 `String(balance)`，再为空 `—` |
  | 类型 `kind` | secondary | 「用户」/「令牌」，其他原样 |
  | 站点 `station_id` | secondary | 站点 ID 原值 |
  | 状态 `state` | secondary | `ok` 绿「正常」、`below` 红「⚠ 低于阈值」，其他灰色原值或「未知」 |
  | 阈值 `threshold_display` | fold | 原值或「未设置」 |
  | 归属 `owner` | fold | 原值或「—」 |
  | 过期 `expiry_state` | fold | 原值或「—」 |
  | 最近检查 `last_checked_at` | fold | `toLocaleString('zh-CN')` 或「—」 |

## 4. 筛选与控件

- 没有筛选、站点下拉、搜索或分页。
- 表头排序见 3.1，宽屏与窄屏都可用（窄屏表格横向滚动）。
- 点行切换展开：点已展开的行收起，点其他行改为展开该行（monitor.html:251-253）。操作列整格阻止冒泡，点按钮不会展开（monitor.html:135）；「🔕 静默」按钮自身也阻止冒泡（monitor.html:121）。
- 移动端分段切换见第 2 节。
- 持久化：无。排序、展开行、分段选择都不写 localStorage 或 URL；刷新后回到默认（「渠道余额」分段、余额降序）。

## 5. 操作

### 5.1 顶部「刷新」（全部站点即时测余额）

- 流程（monitor.html:362-415）：
  1. 已在刷新时直接返回；否则置灰按钮、图标旋转。
  2. `load(true)` 拉最新列表并清空趋势缓存。
  3. 对列表中 `enabled` 为真的站点**逐个顺序**调用 `POST /f/datasource/api/upstream/test-connection`，体 `{id}`。
  4. 每个站点开始时：行加 `is-testing`，行内结果区显示灰字「测试中 ({i}/{N})…」。
  5. 结果：成功显示绿字「✓ 余额 ${x.xx}」，5 秒后清空；失败显示红字「✗ {error 或 未知错误}」，8 秒后清空；请求异常显示红字「✗ 网络错误」，8 秒后清空。
  6. 全部完成后再 `load(true)` 一次。
  7. toast：全部成功为「已刷新，全部采集成功」，否则为「刷新完成，{n} 个站点采集失败」，均为中性样式。
  8. 恢复按钮。
- 接口响应（upstream_handler.go:433-481）：始终 HTTP 200，成功 `{ok:true, balance, base_url, used_saved_url}`，失败 `{ok:false, error, base_url, used_saved_url}`。测余额结果不写库。
- 按钮没有 `data-ops-write`，不受前端权限限制。

### 5.2 行内「刷新」（单站即时测余额）

- 流程（monitor.html:298-360）：
  1. 置灰该按钮，行加 `is-testing`，行内结果区灰字「刷新中…」。
  2. `POST /f/datasource/api/upstream/test-connection`，体 `{id}`。
  3. 成功：把余额写回内存里的该行，`last_checked` 设为当前时间，状态按「余额 < 阈值 ? below : ok」在前端重算；清掉该站趋势缓存，若该行正展开则先重新拉趋势；整表重绘；行内显示绿字「✓ 余额 ${x.xx}」；toast「已刷新」（中性）。
  4. 失败（`ok` 为假）：行内红字「✗ {error 或 未知错误}」，toast 为错误文本或「刷新失败」。
  5. 请求异常：行内红字「✗ 网络错误」，toast「网络错误」。
  6. 结束时恢复按钮，行内结果 5 秒后淡出清空。
- 失败与异常的 toast 传的是 `{type:'error'}`，外壳只认 `err`，因此显示为中性样式（monitor.html:318、346；shell-nav.js:110）。
- 按钮没有 `data-ops-write`。

### 5.3 行内「配置」（监控配置模态）

- 打开（monitor.html:425-436）：在内存列表里找该站，找不到时 toast「未找到该站点」（err）。标题「监控配置：{name}」；回填 `threshold||0`、`contact_type`、`contact`、`invoice_type`（缺失为空串）。HTML 初始标题「监控配置」会被覆盖（monitor.html:44）。
- 字段（monitor.html:45-54）：
  - 「告警阈值」：number，step 0.01，无 min；提示「余额低于此值钉钉通知；0=不告警」。
  - 「联系方式」：占位「如：微信」。
  - 「联系人」：占位「如：wxid_xxx」。
  - 「开票方式」：占位「如：在线」。
- 保存（`#cfgSave`，带 `data-ops-write`）：`PUT /f/datasource/api/monitor/config/{id}`，体 `{threshold: parseFloat||0, contact_type, contact, invoice_type}`，三个文本去首尾空格（monitor.html:441-450）。前端不校验，后端也不校验数值范围，负数可保存（monitor_handler.go:27-47）。
- 成功：关闭模态，toast「已保存」（中性），重新拉列表（非手动，不清趋势缓存）（monitor.html:453）。失败：toast「保存失败：{error}」（err），模态保持打开（monitor.html:454）。后端错误为路径 id 解析错误、请求体解析错误或存储错误的原文（monitor_handler.go:29-45）。
- 「取消」关闭（monitor.html:437-438）。遮罩不绑定关闭事件（monitor.html:439），没有 ESC 处理，没有右上角关闭键。
- 「配置」按钮本身没有 `data-ops-write`，只读用户能打开模态，但「保存」被置灰。

### 5.4 告警控件（状态列）

- 规则（monitor.html:116-122）：`alerts` 中存在 `acked` 为假的项时，显示小按钮「🔕 静默」（title「静默该站点当前全部告警，恢复后自动重置」）；`alerts` 非空且全部已确认时显示灰徽标「已确认」（title「告警已人工确认，恢复后自动重置」）；没有告警时不显示。
- 静默（monitor.html:285-296）：
  - 二次确认 `OpsUI.confirm('确认静默该站点当前全部告警？条件恢复后自动重置，下次再触发会重新提醒。')`，默认标题「请确认」，确认按钮红色。
  - 确认后 `POST /f/datasource/api/monitor/ack/{id}`，无请求体；后端把该站全部收敛记录置为已确认，站点不存在回 404「target {id} not found」（monitor_handler.go:49-66；alert_state_store.go:59-63）。
  - 要求 `r.ok && d.ok`。成功 toast「已确认静默」（中性）并重新拉列表；失败 toast 错误文本或「操作失败」，同样传了 `{type:'error'}`，显示为中性样式。
- 按钮没有 `data-ops-write`。

### 5.5 权限控制

- 带 `data-ops-write` 的元素只有模态里的「保存」（monitor.html:57）。
- 页面脚本末尾调用一次 `OpsPerm.applyReadonly()`，作用于整个文档，feature id 为 `datasource-monitor`，level 继承自 `datasource`（monitor.html:458；server.go:380-381；shell-nav.js:527-574）。之后重绘的行内按钮不会再施加只读，它们本来也没有标记。
- 服务端：本页的 POST/PUT 都要求 `datasource` 写权限（server.go:203-212，authz/perm.go:11-31）。只读用户的实际表现：
  - 顶部「刷新」：列表能加载，每个测余额请求收到纯文本 403，`r.json()` 抛错，每行显示「✗ 网络错误」，最后 toast「刷新完成，{N} 个站点采集失败」。
  - 行内「刷新」：显示「✗ 未知错误」，toast「刷新失败」。
  - 「🔕 静默」：toast「操作失败」。

## 6. 自动刷新/轮询间隔、请求并发与竞态处理

- 页面没有数据轮询，只有 `#refreshAgo` 每 15 秒重算：小于 5 秒「刚刚」，小于 60 秒「N秒前」，否则「N分钟前」（monitor.html:417-423）。表格里的「最近检查」相对时间只在重绘时更新。
- 后端任务：`balance.poll` 余额采集每 5 分钟，`datasource.consume` 消耗采集每 5 分钟，`balance.daily` 日聚合每小时（feature.go:18-22、136-140）。
- 初始化：脚本执行到末尾时调用一次 `load()`，再施加只读，再安装移动端分段（monitor.html:457-498）。
- 并发与竞态：
  - 顶部「刷新」有 `refreshing` 标志与置灰防重入，测余额请求严格串行（monitor.html:364-376）。
  - 刷新进行中，行内「刷新」「配置」、点行展开仍可操作。任何一次整表重绘（行内刷新、展开或收起、静默后的重新加载）都会清掉其他行的进度文字；最后一次 `load(true)` 重绘也会立即清掉所有行内结果。
  - 行内「刷新」只置灰自己的按钮。
  - 展开趋势：返回时只在该行仍处于展开状态才重绘；失败文案写进当前存在的图表容器（monitor.html:255-265）。
  - `load()` 没有序号或取消。
  - 移动端分段有序号防竞态，慢请求返回时已切走就丢弃（shell-nav.js:365-382）。

## 7. 状态：加载中、空数据、错误（文案）、部分失败

- 加载中：
  - 列表：没有加载提示，首次加载完成前表体为空。
  - 趋势：「加载中…」（monitor.html:164）。
  - 移动端分段：「加载中…」（shell-nav.js:373）。
- 空数据：
  - 列表：「暂无被监控站点，先去「上游站点」添加」（monitor.html:141）。
  - 趋势：「暂无采集数据」（monitor.html:211）。
  - 移动端分段：「暂无监控名单。到「用户余额监控」页添加对象后在此查看。」（monitor.html:475）。
- 错误：
  - 列表：表体替换成一行红字错误，文本为后端 `error`、兜底「加载失败」或非 JSON 响应时的浏览器解析错误（monitor.html:282）。内存中的旧数据保留，下次重绘会恢复旧行。
  - 趋势：「趋势加载失败：{error}」（monitor.html:262）。
  - 移动端分段：错误卡，红字「加载失败」、下一行「接口返回 {状态码}」或网络错误文本、按钮「重试」；会先清空旧数据（shell-nav.js:328-345、379-381）。
- 部分失败：单个站点没有成功采集时该行余额「—」、状态「未知」，其他行正常。全部刷新时单站失败只体现在行内结果与最终计数。

## 8. 跳转与深链

- 没有 query 深链。数据源余额告警的钉钉文案不带链接（只有报错与延迟告警带「查看详情」）。
- 入站：
  - 渠道健康总览卡片头「余额监控 →」链接到本页（dashboard/ui/index.html:51）。
  - 移动端底部 tab「余额」（shell-nav.js:439）。
  - 侧栏「监控」组的虚拟项（server.go:375-390）。
- 出站：副标题与空态提到「上游站点」页，移动端空态提到「用户余额监控」页，都只是文字，不是链接（monitor.html:13、141、475）。
- 其他接口消费者：渠道健康总览也调用 `GET /f/datasource/api/upstream/targets`（不带 `view=monitor`，dashboard/ui/index.html:293）；上游站点登记页同样调用 `test-connection`（internal/feature/datasource/ui/upstream.html:294、311）。

## 9. 依赖的外壳全局对象与语义

- `OpsUI.toast(text, {type})`：`type` 只认 `ok`、`err`，其他值（含本页用的 `error`）都是中性样式，默认 2200ms（shell-nav.js:106-117）。
- `OpsUI.confirm(message)`：字符串形式，默认标题「请确认」、按钮「确认」「取消」、红色危险样式；点遮罩被吞掉，ESC 视为取消，Enter 视为确认（shell-nav.js:119-172）。
- `OpsPerm.applyReadonly()`：等 `/api/nav` 后对文档内 `[data-ops-write]` 置灰，feature id 取 `OPS_ACTIVE`，即 `datasource-monitor`（shell-nav.js:521-578）。
- `OpsSubview.init({tabKey, views})`（shell-nav.js:320-430）：
  - 宽屏不安装；重复调用不叠加。
  - `keep:true` 的视图不请求、不重绘。
  - 其他视图用严格请求，非 2xx 抛「接口返回 {status}」；显示「加载中…」；失败显示错误卡与「重试」；带序号防竞态。
  - 切换只改 body 的 `ops-subview-alt` class，不改 URL。
  - 本页传的 `tabKey:'balance'` 未被使用。
- `OpsTable.render(host, {title, empty, columns, rows})`：只在移动端分段里使用，列带 `mobile` 字段（shell-table.js:10-14、126-218）。
- `window.OPS_ACTIVE = "datasource-monitor"`：侧栏高亮、顶栏标题、权限、底部 tab「余额」高亮。
- 滚动锁：`.ops-modal-overlay` 与 `.ops-confirm-overlay` 在全站滚动锁选择器内（shell-nav.js:821-848）。
- 未使用：OpsClearable（页面没有筛选栏）、OpsPortalSites、OpsUI.alert。

## 10. 已知怪癖或看起来像 bug 的行为（只记录，不修）

1. 顶部「刷新」的测余额结果不写库。最后一次 `load(true)` 显示的是库里最近一次定时采集的值，可能与刚测到的「✓ 余额」不同；这次重绘还会立即清掉所有行内结果（monitor.html:405-409；upstream_handler.go:433-481）。注释「采集完成后重新加载列表以显示最新数据」与实际不符。
2. 行内「刷新」只改内存数据，下一次 `load()` 会还原成库里的值。前端重算状态的规则与后端不一致：后端阈值 ≤0 恒为 `ok`，前端在阈值为 0、余额为负时算成 `below`（monitor.html:321-326；balance_job.go:70-78）。
3. 金额一律按美元 `$` 显示，忽略 `rpa_currency`。RPA 站点币种为 CNY 时符号错误。金额没有千分位，负数显示为 `$-12.34`（monitor.html:109、112、128、153；upstream_store.go:29）。
4. 失败 toast 传 `{type:'error'}`，外壳只认 `err`，错误提示显示为中性样式（monitor.html:295、318、346；shell-nav.js:110）。
5. 行内「刷新」「配置」「🔕 静默」与顶部「刷新」都没有 `data-ops-write`，只读用户可以点击，得到的是误导性的「✗ 网络错误」「✗ 未知错误」「操作失败」（见 5.5）。
6. 列表只含启用站点，`enabled` 为假的半透明样式和顶部刷新里的 `filter(t => t.enabled)` 实际不起作用（monitor.html:125、373；upstream_handler.go:152-153）。
7. 消耗字段后端恒为数值，`?? -1` 排序兜底与 `—` 显示分支实际不可达；无数据时显示 `$0.00`（monitor.html:92-95、109；upstream_handler.go:63-66）。
8. 展开面板里的「今日消耗」用趋势接口的日表最后一行（余额差推算，最后一行不一定是今天），表格「今日消耗」列用消耗任务或 RPA 抓取值，两处数字可能不同（monitor.html:182、199；upstream_handler.go:413-416、226-253）。
9. 「近 7 日趋势」的日表从「当前日期往前 7 天」起取，最多含 8 个自然日（upstream_handler.go:377）。
10. RPA 站点即使抓到了消耗数值，展开面板仍显示「暂不采集真实消耗，消耗数据为空属预期。」（monitor.html:157、169；upstream_handler.go:239-253）。
11. CSS 定义了展开行高亮 `tbody tr.is-open td`，脚本从不添加该 class，展开的行没有高亮（legacy.css:2518）。
12. 「最近检查」相对时间只在重绘时更新，停留久了会与右上角「N分钟前」不一致（monitor.html:123、417-423）。
13. `OPS_ACTIVE` 在 shell-nav.js 加载之后才赋值，与另外两个页面「必须先赋值」的约定相反。目前能工作，是因为外壳在 `DOMContentLoaded` 之后才初始化（monitor.html:62、66；shell-nav.js:871-875）。
14. 数据源存储不可用时，列表接口返回纯文本 503，表体显示的是浏览器 JSON 解析错误文本，而不是可读的原因（feature.go:211-213；monitor.html:274、282）。
15. 移动端「用户余额」分段的问题：
    - 「站点」显示 `station_id` 原值；
    - 「过期」显示 `soon`/`expired` 英文原值；
    - 只用站点默认阈值的对象显示「未设置」；
    - 从未采集过的对象余额显示「0」，状态显示「未知」（monitor.html:478-491；userbalance/handler.go:357-364）。
16. 分段条只在页面加载时视口已 ≤768px 才安装，从宽屏拖窄不会出现（shell-nav.js:391）。
17. 当前用户有 `datasource` 权限但没有 `userbalance` 权限时，「用户余额」分段固定报「加载失败 / 接口返回 403」（server.go:203-212；shell-nav.js:330）。
18. 保存配置、静默后的重新加载不清趋势缓存，展开面板不会反映新阈值以外的变化，直到手动刷新（monitor.html:294、453）。
19. 消耗的「今日」「本月」按服务器本地时区切日（upstream_handler.go:137-140）。latmon 代码注释说明容器默认 UTC（internal/feature/latmon/handler.go:109-110），据此推断国内运维看到的「今日」可能按 UTC 零点切分，未实测。
