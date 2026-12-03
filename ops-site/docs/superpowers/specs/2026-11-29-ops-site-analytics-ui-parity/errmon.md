# 报错监控（errmon）旧页对等清单

基线提交 `aa3c8f384`。本文记录列表页、事件详情页、日志抽屉在该提交时的实际行为，作为 React 原生页面的对齐基线（规格 B-4）。只记录现状，疑似缺陷集中写在每个视图的第 10 节，不在此修复。

引用约定：
- 不带目录的文件名指 `internal/feature/errmon/` 下的文件：`index.html`、`app.js`、`detail.html`、`detail.js`、`log-drawer.js` 在 `ui/`，`*.go` 在包根。
- `shell-nav.js`、`shell-table.js`、`shell.css` 在 `internal/shell/server/static/`；`server.go`、`group.go` 在 `internal/shell/server/`；`auth/…`、`authz/…`、`station/…`、`upstream/…` 在 `internal/shell/` 下。
- `logaggr/…`、`latmon/…` 指 `internal/feature/` 下对应包。
- `legacy.css` 指 `web/src/legacy.css`。errmon 样式在 40–546 行；794–1300 行的 errmon-detail 块与之逐行相同，只是作用域换成 `body[data-ops-page="errmon-detail"]`。

通用口径（两页一致）：
- 后端时间均为 Unix 秒，前端用 `new Date(sec*1000)` 按**浏览器本地时区**格式化；值为 0 时显示 `-`。
- 计数原样输出，无千分位（抽屉除外）。
- 接口错误体统一为 `{"error":"…"}`（handler.go:393-395）。外壳的 403 是纯文本 `forbidden`（server.go:209-211），会话失效是 302 到登录页（auth/middleware.go:57-74），二者都不是 JSON。
- 前端读错误的方式：先 `await r.json()`，`!r.ok` 时抛 `j.error || 'HTTP <status>'`（app.js:100-101，detail.js:38-44）。

---

## 一、列表页 `/f/errmon/`

### 1. 页面目的与入口

- 用途：按事件浏览业务站报错（一张卡片对应一个合并后的事件），处置或改回未处理，进入详情。页标题「报错监控 · ops-site」（index.html:6），body `data-ops-page="errmon"`（index.html:10）。
- 服务端：`GET /f/errmon/` 返回内嵌的 index.html（feature.go:109-112）；脚本 `/f/errmon/ui/app.js` 由 `/ui/` 文件服务提供（index.html:96，feature.go:121-125）。本地库不可用时 `GET /f/errmon/` 返回 503 纯文本 `errmon local db unavailable`，API 不注册（feature.go:62-71）。
- URL query：无。页面不读 query，也不把筛选写回 URL。
- 默认值：状态 `unhandled`（app.js:12-13；HTML 中 active 胶囊 index.html:42 与之一致，由 mount_test.go:362 的 TestDefaultStatusPillMatchesJS 锁定）；第 1 页；每页 20 条（app.js:8-9）；其他筛选为空。
- 入口：侧栏「监控」组的「报错监控」（group.go:6, 23）；移动端底部 tab「报错」，在 errmon 与 latmon 页都高亮（shell-nav.js:440）；详情页「← 返回报错列表」（detail.html:13）。

### 2. 布局分区

PC，按显示顺序：
1. 页说明 `.ops-page-sub`（index.html:12-15）：「业务站报错日志本地归集 · 每分钟拉各业务站 `type=5` 错误日志，按 `站点 + 渠道 + 模型 + 状态码` 合并为报错事件；跨站链路实时查主站，不落本地表」。
2. KPI 四格 `.em-kpi-grid`，4 列（index.html:17-38，legacy.css:73）。
3. 筛选栏 `.em-filter`，flex 换行（index.html:40-61，legacy.css:51）。
4. 事件卡片流 `#listMount`，纵向间距 10px（index.html:63，legacy.css:80）。
5. 分页条 `.ops-pager`，右对齐，带内联 `display:flex`（index.html:65-69）。
6. 处置弹窗 `#handleModal`，位于 `<main>` 之外（index.html:73-91）。

外壳 chrome（非 iframe 嵌入时）：侧栏、顶栏、窄屏底部 tab 由 shell-nav.js 注入（shell-nav.js:580-815）。

≤768px：
- errmon 自身没有窄屏规则。legacy.css 的 errmon 块里唯一的媒体查询是抽屉网格的 ≤560px（legacy.css:459）。KPI 仍为 4 列，卡片主栏/右侧栏仍左右并排，信息网格仍为 4 列（legacy.css:73, 91-93, 116-117）。
- 外壳通用窄屏规则生效：顶栏 52px、汉堡唤出侧栏抽屉、底部 6 项 tab、`.ops-card` 横向可滚、按钮与输入框最小高 40px、toast 左右拉通（shell.css:438-679，其中 463, 581, 658-659, 665-677）。
- 二级分段条：只在页面加载时 `matchMedia('(max-width: 768px)')` 为真才安装（shell-nav.js:391），插在 `<main>` 之前（shell-nav.js:411-415）。
  - 「报错监控」：`keep:true`，即本页原生内容；切走只隐藏，切回不丢筛选与分页（app.js:398-401，shell-nav.js:367-371）。
  - 「延迟预警」：body 加 `ops-subview-alt`，隐藏 `<main>` 的原生子元素，在 `.ops-subview-host` 里渲染延迟预警卡片列表（app.js:402-430，shell-nav.js:355-357，shell.css:551-552）。
  - 切换不改 URL、不 pushState，刷新回「报错监控」（shell-nav.js:322）。加载后从宽屏拖到窄屏不会补装分段条；从窄屏拖到宽屏时分段条被 CSS 隐藏，原生内容恢复（shell.css:413-418）。

### 3. 各分区展示的数据

#### 3.1 KPI（index.html:17-38，app.js:114-130）

接口 `GET /f/errmon/api/overview?station=<下拉值>`，下拉为空时不带参数（app.js:116-119，handler.go:123-131）。响应 `{unhandled, today_new, aff_calls, aff_users, aff_tokens}`（overview.go:13-19）。

| 标题 | 值 | 副文案 | 后端口径 |
|---|---|---|---|
| 未处理事件（值红色） | `unhandled` | 仍在接收新报错日志 | status=unhandled 的事件数（overview.go:30-34） |
| 今日新增事件 | `today_new` | 今日零点起新建 | 事件 `created_at >= now - now%86400`（overview.go:36-41），见 §10 |
| 影响调用次数 | `aff_calls` | 未处理事件去重请求数 | 未处理事件下日志的去重非空 request_id（overview.go:46-53） |
| 受影响用户 / 令牌 | `${aff_users} / ${aff_tokens}` | 未处理事件跨事件去重 | 去重非空 username、去重非零 token_id |

- 初值 `-`（index.html:20, 25, 30, 35）；数字原样写入（app.js:123-126）。
- KPI 只受站点影响；状态、状态码、时间、请求 ID 不影响 KPI（app.js:116-118）。

#### 3.2 事件卡片（app.js:154-233）

接口 `GET /f/errmon/api/events?p=<page>&page_size=20` 加可选 `station`、`status_code`、`request_id`、`last_from`、`last_to`、`status`（app.js:59-78, 98-99；handler.go:175-199）。响应 `{items: Event[], total, page, page_size}`（handler.go:196-198）。Event 字段见 model.go:73-103，其中 user_count、token_count、ip_count、call_count 是查询时的实时去重计数（store.go:246-254）。排序由后端决定：`last_seen DESC, id DESC`（store.go:204-205）。

卡片内容，自上而下：
- 左侧红色色条，与状态无关恒为红（app.js:187，legacy.css:86-88）。
- 标题行（app.js:191-197）：`channel_name || '未记录渠道'`；`channel_id` 非零时追加灰字 `(#<channel_id>)`；灰标签显示 `station_id`（站点 ID，不是站点名）；状态标签；`user_count > 1` 时蓝标签「影响 N 个用户」。
- 状态标签（app.js:18-19, 155-156）：`unhandled`→红「未处理」，`handled`→绿「已处理」，`ignored`→灰「不需要处理」，未知值原样灰色。
- meta 行（app.js:198-202）：「事件ID <id>」「影响调用 <call_count>」「累计报错 <log_count>」（数值红色）。
- 请求 ID 行（app.js:140-152）：`first_request_id` 与 `first_upstream_request_id` 都为空时整行不出。「请求ID <first_request_id || '—'>」；有上游 ID 时「上游 <first_upstream_request_id>」；`call_count > 1` 时灰字「等 N 个请求」。ID 用等宽字体，最宽 260px 省略号，title 放全文（legacy.css:409-413）。
- 信息四列（app.js:160-164）：「触发用户」= `username`、`token_name` 中非空项以「 · 」连接，全空显示 `-`；「影响令牌」= `<token_count> 个`；「请求模型」= `model_name || '-'`；「影响用户」= `<user_count> 个`。
- 报错块（app.js:205-212）：大号红字 `status_code || '—'`；`first_content || '（无报错内容）'`，等宽字体，最高 60px，超出裁掉（legacy.css:125-136）。
- 右侧栏：
  - 「首次 MM-DD HH:mm:ss」「最近 MM-DD HH:mm:ss」，不含年份（app.js:21-26, 215-216）。
  - 「持续 HH:mm:ss」，小时不折算成天，可大于 24（app.js:29-33）。未处理事件为 `当前时间 - first_seen`，每秒刷新；已处置事件为 `last_seen - first_seen`，固定不动（app.js:180-182, 217-220, 272-281）。
  - 状态徽（app.js:166-168）：未处理为脉冲红点「未处置」，其他为「✓ 已收口」。
- 底栏：
  - 左侧处置说明（有 `resolution` 才出）：handled 前缀「处理方案：」，其余前缀「原因：」，单行省略，title 放全文（app.js:170-173，legacy.css:160-163）。
  - 右侧按钮：未处理事件为主按钮「处理」，其他为「改回未处理」；另有「查看详情 →」（app.js:175-177, 226-229）。
- 卡片未使用的 Event 字段：`merge_key`、`handled_by`、`handled_at`、`created_at`、`ip_count`。

#### 3.3 分页条（index.html:65-69，app.js:103）

请求成功后文案为 `第 <page> 页 · 共 <total> 条`（page 取响应值）；页面初始静态文案「第 1 页」。按钮「← 上一页」「下一页 →」。

#### 3.4 「延迟预警」子视图（仅 ≤768px，app.js:402-430）

接口 `GET /f/latmon/api/events?page_size=50`，不带站点与状态（app.js:404）；latmon 按 `last_seen DESC, id DESC` 返回（latmon/query.go:111-113），页面不分页。用 OpsTable 卡片态渲染（shell-table.js:42-92, 143-147）：标题「延迟预警事件」，有数据时标题右侧「共 N 条」（shell-table.js:140），空态「暂无延迟预警事件。采样未触发阈值时此处为空。」（app.js:410-411）。

| 列名 | 字段 | 卡片位置 | 格式 |
|---|---|---|---|
| 模型 | `model_name` | primary，作卡片标题 | 原样 |
| 峰值延迟 | `max_latency_ms` | primary，右侧数值 | `N ms`，null 显示 `—` |
| 渠道 | `channel_name` | secondary 徽章行 | 原样 |
| 站点 | `station_id` | secondary | 原样 |
| 状态 | `status` | secondary | `open`→红「⚠ 未处理」，`handled`→灰「已处理」，其他原样或「未知」灰（见 §10） |
| 阈值 | `threshold_ms` | fold | `N ms` |
| 命中次数 | `hit_count` | fold | 原样 |
| 采样总数 | `sample_total` | fold | 原样 |
| 最近发生 | `last_seen` | fold | `toLocaleString('zh-CN')`，0 显示 `—` |

fold 区由卡片上的「详情」/「收起」按钮切换（shell-table.js:75-78, 96-107）。卡片不可点击，无跳转。

### 4. 筛选与控件

| 控件 | 类型与默认 | 请求参数 | 触发 |
|---|---|---|---|
| 状态胶囊（标签「状态」）：未处理 `unhandled`（默认高亮）/ 全部 `''` / 已处理 `handled` / 不需要处理 `ignored` | 组内单选（index.html:41-45） | `status`，空串不带；请求 ID 有值时也不带（app.js:76） | 点击即回第 1 页查询（app.js:355-363） |
| 业务站 `#f-station` | select，首项「全部」值 `''`（index.html:47-48） | `station` | 没有 change 监听，需点「查询」 |
| 状态码 `#f-code` | number，placeholder「如 502」（index.html:49-50） | `status_code`；后端大于 0 才过滤（handler.go:181，store.go:289-292） | 回车即第 1 页查询（app.js:387） |
| 最近触发 `#f-start`，至 `#f-end` | datetime-local，精度到分钟；title「最近一次触发的起始时间」「最近一次触发的结束时间」（index.html:51-54） | `last_from` = 起始秒；`last_to` = 结束秒 + 59（app.js:68-73）；后端 `last_seen` 落在区间内（store.go:303-310） | change 即第 1 页查询（app.js:382-383） |
| 请求 ID `#f-request` | text，trim；placeholder「请求 ID / 上游请求 ID，定位所属事件」（index.html:55-57） | `request_id`；精确匹配事件下任一日志的 request_id 或 upstream_request_id（store.go:282-288） | 回车即第 1 页查询（app.js:386） |
| 「查询」（主按钮） | | | 第 1 页查询（app.js:365） |
| 「重置」 | | 清空 5 个输入；状态回 `unhandled` 并把高亮移回「未处理」 | 第 1 页查询（app.js:369-380） |

- 站点下拉取数：`GET /f/errmon/api/stations` → `{stations:[{id, name}]}`，只含非主站的业务站，按注册表原顺序（handler.go:107-119，station/registry.go:99-109）。option 文案 `name || id`，value 为 `id`（app.js:37-47）。不用外壳的 `/api/stations`，因为它含主站（app.js:35-36）。接口失败时静默，只保留「全部」。初次进入时先等站点加载完再查列表（app.js:393）。
- 时间输入按本地时区解析（app.js:49-57）。起始晚于结束时不发请求，列表区显示提示（app.js:82-95）。
- 请求 ID 反查不叠加状态过滤，命中的事件可能已处置（app.js:74-76）。
- 后端还支持 `start`/`end`（存续期重叠：`last_seen>=start AND first_seen<=end`，store.go:170-173, 293-300），页面未使用。
- 分页：页码参数名为 `p`，每页固定 20（后端默认 20、上限 100，handler.go:17-20, 363-371）。「← 上一页」仅在 page>1 时减一；「下一页 →」不检查上限直接加一（app.js:388-389）。
- 清空按钮（外壳 OpsClearable，shell-nav.js:191-253）：`.em-filter` 内的 number、text、datetime-local 输入有值时右侧出现「×」，aria-label 为「清空」加 placeholder，无 placeholder 时为「清空输入」（shell-nav.js:230）。点击后清空、派发 input 与 change 事件，再点击 `#btn-query`（shell-nav.js:206-217）。下拉框没有「×」。
- 持久化：无 localStorage、无 URL。重新进入页面（包括从详情页返回链接）时全部回到默认值。

### 5. 操作

#### 5.1 处理（仅未处理事件）

- 入口：卡片「处理」→ `openHandle(id)`（app.js:176, 298-304）。
- 弹窗（index.html:73-91）：标题 `处置事件 #<id>`；单选「已处理」（`handled`，默认选中）/「不需要处理」（`ignored`）；textarea placeholder「填写处理方案，或不需要处理的原因（必填）」；提示「处置后该事件不再接收新报错日志；同类问题再次发生会新建独立事件，不带入本次结论。」；按钮「取消」「确认」（主按钮）。每次打开清空 textarea 并复位到「已处理」（app.js:300-301）。
- 关闭方式：只有「取消」和提交成功。遮罩点击、ESC 都没有绑定处理。
- 校验：trim 后为空时 toast「请填写处理方案或原因」（err），不发请求（app.js:313-317）。
- 请求：`POST /f/errmon/api/events/<id>/handle`，`Content-Type: application/json`，body `{"status":"handled"|"ignored","resolution":"<trim 后>"}`，不发 `operator`（app.js:319-323，handler.go:304-308）。
- 成功：toast「已处置」（ok），关闭弹窗，按当前页重新加载列表（app.js:326-328）。失败：toast「处置失败：<错误>」（err），弹窗保留（app.js:330）。
- 后端错误文案：400「请求体解析失败」、400「非法处置状态: <status>」、400「处理方案/原因为必填」、404「事件不存在」（handler.go:318-330，store.go:383-388）。后端不检查事件当前状态，对已处置事件再次提交会覆盖说明与时间（store.go:397-399）。处置同时删除该事件的告警收敛记录（store.go:406）。

#### 5.2 改回未处理（已处理或不需要处理的事件）

- 入口：卡片「改回未处理」（app.js:177）。
- 确认框：调用 `OpsUI.confirm({title:'改回未处理', body:'改回后该事件将重新接收满足合并键的新报错日志。改回前已进入其他事件的日志不会迁回。'})`（app.js:335-339）。未传 `danger`，按外壳默认显示危险样式：红色「确认」与「取消」（shell-nav.js:125-139）。正文实际不显示，见 §10。
- 请求：`POST /f/errmon/api/events/<id>/reopen`，无 body（app.js:342）。
- 成功：toast「已改回未处理」（ok），重新加载列表（app.js:345-346）。失败：toast「操作失败：<错误>」（err）（app.js:348）。
- 后端错误：409「该合并键已有未处理事件，无法改回；请先处置那一个」、404「事件不存在」（store.go:428-430，handler.go:341-349）。改回会清空 resolution、handled_by、handled_at，并删除告警收敛记录，之后再次触发会重新告警（store.go:424-437）。

#### 5.3 查看详情

「查看详情 →」按钮、点击卡片任意非按钮区域、或聚焦卡片后按 Enter/空格，都执行 `location.href = '/f/errmon/detail?event=' + encodeURIComponent(id)`（app.js:228, 251-269, 292-294）。按钮区阻止冒泡（app.js:226）。页面有文本选区时点击卡片不跳转，便于复制 request_id（app.js:257-258）。卡片带 `role="link"`、`tabindex="0"`、title「点击查看详情」（app.js:185-186）。

#### 5.4 权限

- 页面不调用 OpsPerm，元素上也没有 `data-ops-write`。只读账号同样看到「处理」「改回未处理」，并能打开弹窗。
- 服务端：`/f/errmon/` 下的 POST 需要 level=write，read 级返回 403 纯文本 `forbidden`；没有 errmon 权限的账号连 GET 也是 403（server.go:190-212，authz/perm.go:21-31）。被放行的写请求（含超管）由外壳写入 ops_audit（server.go:173-179, 214-217, 225-248）。

### 6. 自动刷新、并发与竞态

- 没有轮询。只在初次进入、筛选或翻页、处置/改回成功后刷新。后端采集间隔默认 60s（`OPS_ERRMON_POLL_SEC`，feature.go:28-40），页面不跟随刷新。
- 唯一的定时器每秒刷新未处理卡片的持续时长（app.js:272-281）；每次渲染先清旧定时器，空列表和区间非法时停止（app.js:93, 240）。
- 初次加载顺序：stations → events → overview。overview 在 events 成功后发出，不等待其返回（app.js:105, 393）。
- 列表请求没有取消、没有序号保护，查询期间按钮不禁用。快速连点胶囊或翻页时，较早发出但较晚返回的响应会覆盖新结果。处置「确认」可重复点击。
- 分段条切换有序号保护：慢响应返回时若已切走则丢弃（shell-nav.js:365-382）。每次切到「延迟预警」都重新请求，不缓存。

### 7. 状态

- 加载中：筛选栏右侧 `#msg` 显示「加载中…」（app.js:96, index.html:60）；列表保留旧内容，不清空。
- 空数据：「暂无报错事件。业务站每分钟采集一次，新发生的报错将自动出现在这里。」（app.js:238-239）。
- 时间区间非法：「开始时间晚于结束时间，请调整筛选区间。」（app.js:91-92），KPI 与分页文案不更新。
- 列表失败：清空 `#msg`，toast「加载失败：<错误或 HTTP 状态>」（err）；列表与分页文案保留上次内容，首次失败时列表区为空白（app.js:106-109）。
- 部分失败：overview 失败静默，KPI 保留旧值或 `-`（app.js:121, 127-129）；stations 失败静默（app.js:44-46）。
- 子视图：加载中「加载中…」；失败时清空旧数据并显示「加载失败」、原因（`接口返回 <status>` 或网络错误文案）和「重试」按钮（shell-nav.js:328-345, 373-382）。

### 8. 跳转与深链

- 列表 → 详情：`/f/errmon/detail?event=<id>`，同窗口（app.js:292-294）。页面没有其他链接。
- 在外层 SPA 的 iframe 中，这次跳转发生在 iframe 内部，外层 hash 不变（web/src/main.tsx:360-421 只在 onLoad 时处理登录页检测与窄屏高度）。

### 9. 依赖的外壳全局对象与语义

- `window.OPS_ACTIVE = "errmon"`（app.js:3）：决定侧栏高亮、顶栏标题（取 `/api/nav` 中 id=errmon 的 title）、底部 tab「报错」高亮（shell-nav.js:440, 596-606, 614）；OpsPerm 的默认 feature id 也由它解析（shell-nav.js:527-531）。其他 `OPS_*` 全局（`OPS_PORTAL_SITES`、`OPS_REFRESH_ACTIVE`）页面不使用；`OPS_EMBED_NO_CHROME` 由外壳在 iframe 中自行设置（shell-nav.js:853-858）。
- `OpsTable.esc`：HTML 转义，null/undefined 转为空串（shell-table.js:16-20）。`OpsTable.render`：子视图使用，≤768px 输出卡片态（shell-table.js:126-148）。
- `OpsUI.toast(text, {type})`：`ok` 绿、`err` 红、其他中性，默认显示 2200ms，单例元素 `#ops-shared-toast`（shell-nav.js:95-117）。页面自带的 `<div id="toast">` 未被使用（index.html:93）。
- `OpsUI.confirm(cfg)`：读取 `title`（默认「请确认」）、`message`、`confirmText`（默认「确认」）、`cancelText`（默认「取消」）、`danger`（默认 true）；返回 Promise<boolean>；遮罩点击被吞掉；ESC 返回 false，Enter 返回 true；打开时聚焦确认按钮（shell-nav.js:121-172）。
- `OpsClearable`：见 §4。
- `OpsSubview.init({tabKey, views})`：见 §2。`tabKey` 不被读取（shell-nav.js:387-426）。
- `OpsPerm`：外壳会拉 `/api/nav` 填充权限缓存（shell-nav.js:542-547），本页不消费。
- iframe 嵌入时 body 加 `ops-embed`，不渲染侧栏、顶栏、底部 tab，也不做会话保活；OpsUI、OpsClearable、OpsSubview、滚动锁照常工作（shell-nav.js:850-869）。
- 非嵌入时：每 5 分钟及页面重新可见时 `GET /api/session/keepalive`，401 跳 `/login?expired=1`（shell-nav.js:69-87）；有 datasource 权限的账号在顶栏标题右侧会多出关联系统站点 TAB（shell-nav.js:783-814）。
- 滚动锁只识别 `.ops-modal-overlay`、`.ops-confirm-overlay`、`.ops-drawer-overlay`、`.drawer`（shell-nav.js:823-826）。

### 10. 已知怪癖或疑似 bug

1. 改回确认框正文丢失：页面传 `body`，OpsUI.confirm 只读 `message`，弹窗只显示标题「改回未处理」（app.js:335-339，shell-nav.js:124）。按钮为危险样式（shell-nav.js:129）。
2. 「下一页 →」无上限，翻过末页会显示空态文案（app.js:389）。请求失败时 page 已改而分页文案未更新，页码与显示不一致（app.js:106-109, 388-389）。
3. 切换业务站下拉不触发查询，KPI 也不变，必须点「查询」。
4. 请求 ID 反查时不带 status，但胶囊高亮不变：显示「未处理」，结果里却可能有已处置事件（app.js:76）。
5. 「今日新增事件」用 `now - now%86400` 取 UTC 零点，东八区相当于 08:00，代码注释写的是「本地零点」；且按事件 `created_at`（等于首条日志的入库时间，store.go:129-139）统计，补拉的旧日志也会算进今日（overview.go:36-41）。
6. 空态文案说「新发生的报错将自动出现在这里」，页面实际没有自动刷新。
7. 页说明称按「站点 + 渠道 + 模型 + 状态码」合并，实际合并键还包含报错文案特征 errSig（index.html:13-14，model.go:123-126）。
8. 卡片只显示 `station_id`，不显示站点名（app.js:194）。
9. 非 JSON 错误响应（read 级账号写操作得到的 403 `forbidden`、会话失效后重定向到的登录页 HTML）会让 `r.json()` 抛 SyntaxError，toast 显示浏览器的 JSON 解析报错，而不是可读原因（app.js:100, 324, 343）。只读账号点「确认」或「改回未处理」就会遇到。
10. 「延迟预警」子视图按 `open` 判断未处理，而 latmon 的状态值是 `unhandled`/`handled`/`ignored`（latmon/model.go:13-15）。未处理事件显示成灰色原文 `unhandled`，红色「⚠ 未处理」永远不会出现（app.js:417-421）。
11. 切到「延迟预警」后分页条可能仍然显示：隐藏规则 `display:none` 没有 `!important`，分页条的内联 `display:flex` 优先（index.html:65，shell.css:551）。此条按 CSS 层叠规则推断，未在浏览器验证。点击它会翻页已隐藏的报错列表。
12. 用「×」清空时间输入会查询两次：派发的 change 事件触发 onchange 查询，随后又点击「查询」（shell-nav.js:210-216，app.js:382-383）。
13. 处置弹窗打开时背景仍可滚动，滚动锁选择器不含 `.em-modal-overlay`（shell-nav.js:823）。
14. 窄屏没有专属布局（KPI 与信息网格都是 4 列），见 §2。
15. 处置请求不带 `operator`，`handled_by` 恒为空，详见详情页 §10-1。

---

## 二、详情页 `/f/errmon/detail?event=<id>`

### 1. 页面目的与入口

- 用途：单个报错事件的排查与处置，包括事件头、影响范围统计、三个视角 Tab、处理记录。页标题「报错事件详情 · ops-site」（detail.html:6），body `data-ops-page="errmon-detail"`（detail.html:10）。`OPS_ACTIVE` 同为 `"errmon"`（detail.js:4），侧栏、顶栏标题、底部 tab 都显示为「报错监控」。
- 服务端：`GET /f/errmon/detail` 返回 detail.html（feature.go:115-118）。脚本顺序 shell-nav.js → shell-table.js → log-drawer.js → detail.js，抽屉脚本必须先加载（detail.html:161-165）。
- URL query：`event`，必填，事件 id（detail.js:9）。
  - 缺失：标题位显示「缺少 event 参数」，不发请求（detail.js:49-52）。
  - 非数字或 ≤0：「加载失败：非法事件 ID」（handler.go:354-361）。
  - 不存在：「加载失败：事件不存在」（handler.go:208-210）。
- 入口：列表页卡片与「查看详情 →」；钉钉告警里的链接 `OPS_SITE_BASE_URL + /f/errmon/detail?event=<id>`，未配置 base URL 时为相对路径（poll_job.go:241, 263-265，feature.go:42-46）。

### 2. 布局分区

按显示顺序，PC 与窄屏相同：
1. 返回链接「← 返回报错列表」（detail.html:12-14）。
2. 事件头卡 `#headCard`，左侧 3px 红边（detail.html:17-33，legacy.css:260）：标题行（标题、状态标签、实时徽）、meta 行、处置说明（默认隐藏）、右侧「处理」「改回未处理」按钮（默认都隐藏）。
3. 「影响范围统计」6 格（detail.html:36-39，legacy.css:283-286）。
4. Tab 卡（detail.html:42-119）：「① 本次调用链」（t1，默认）、「② 影响范围」（t3）、「③ 渠道情况」（t4）。点击只切换 class，不改 URL，不记忆（detail.js:506-513）。三个 Tab 的数据在页面加载时全部请求，不按需加载（detail.js:63-66）。
5. 「处理记录」时间线（detail.html:122-125）。
6. 处置弹窗（detail.html:128-146）与日志抽屉（detail.html:149-158）。

≤768px：本页不调用 OpsSubview，没有分段条。没有专属窄屏规则：统计仍为 6 列（legacy.css:284），表格在 `.em-tablewrap` 内横向滚动（legacy.css:335-339），其余为外壳通用窄屏规则（shell.css:438-679）。

### 3. 各分区展示的数据

时间格式：`fmtTime` 为 `YYYY-MM-DD HH:mm:ss`（detail.js:17-23）；`fmtShort` 为 `MM-DD HH:mm:ss`（detail.js:25-30）；`fmtDur` 为 `HH:mm:ss`（detail.js:32-36）。

#### 3.1 事件头（detail.js:69-104）

接口 `GET /f/errmon/api/events/<event>`，路径段经 `encodeURIComponent`（detail.js:38-44, 54），返回单个 Event，含实时去重计数（store.go:232-254）。

- 标题：`<status_code || '—'> 报错事件`，后接灰字 ` （<channel_name || '未记录渠道'>[ #<channel_id>]）`（detail.js:71-74）。
- 状态标签同列表页；实时徽：未处理为「未处置」脉冲点，其他为「✓ 已收口」（detail.js:75-79）。
- meta（detail.js:84-91）：「事件ID <id>」「业务站 <station_id>」「请求模型 <model_name || '-'>」「首次报错 <fmtTime(first_seen)>」「持续时长 <HH:mm:ss>」「首个请求ID <first_request_id || '-'>」（11px 等宽）「合并键 <merge_key>」（11px 等宽）。持续时长规则同列表页，未处理时每秒刷新（detail.js:81-83, 106-113）。
- 处置说明：状态不是 unhandled 且有 resolution 时显示。粗体前缀 handled 为「处理方案：」，ignored 为「不需要处理的原因：」，后接 resolution 和灰字 `　（<handled_by || '-'> · <fmtTime(handled_at)>）`（detail.js:93-98）。
- 按钮：unhandled 显示「处理」（主按钮），其他显示「改回未处理」（detail.js:100-101）。

#### 3.2 影响范围统计（detail.js:115-128）

| 数值 | 标签 | 样式 |
|---|---|---|
| `fmtShort(last_seen)` | 最近发生时间 | 小号字 |
| `log_count` | 累计报错条数 | 红色 |
| `call_count` | 影响调用次数 | |
| `user_count` | 影响用户数 | |
| `token_count` | 影响令牌数 | |
| `ip_count` | 影响 IP 数 | |

#### 3.3 Tab「① 本次调用链」（detail.js:132-248）

说明文案（detail.html:50-53）：「创建本事件的首次业务站调用及其跨站链路。上方为命中的站点节点，点击节点筛选下方日志；主站数据由 **日志归集** 实时查询，不落本地表，查不到即显示占位而非报错。」

- 日志：`GET /f/errmon/api/events/<event>/logs?page_size=100`（detail.js:134）→ `{items: ErrorLog[], total, page, page_size}`，按 `created_at ASC, id ASC`（store.go:336-339）。`items[0]` 视为创建本事件的调用；全部 items 以 `src_log_id` 为键写入抽屉缓存 `window.logsById`（detail.js:142-145）。
- 节点条 `#t1Hops`（detail.js:154-168）：
  - 左节点（fault + active 样式）：「业务站 · <station_id>」/ `channel_name || '未记录渠道'` / `<status_code || '—'> · <fmtShort(created_at)>`。
  - 箭头「→」。
  - 右节点初始：「上游」/「实时查询中…」/「经日志归集按 upstream_request_id 追溯」。
- 链路：`GET /f/logaggr/api/trace?station=<station_id>&request_id=<request_id || ''>&upstream_request_id=<upstream_request_id || ''>&id=<src_log_id || ''>`（detail.js:179-186；logaggr/handler.go:94-150）。响应 `{nodes: TraceNode[], errors?: [{station_id, station_name, source, message}]}`；TraceNode 含日志字段及 `station_id`、`station_name`、`source`、`kind`（local/main/missing）、`depth`（0/1）、`is_current`、`note`（logaggr/types.go:70-101）。两个请求 ID 都为空时后端直接返回空 nodes。
- 链路卡 `#t1Trace`：标题「跨站调用链路 · request_id <request_id || '（缺失）'>」（detail.js:174-176）。逐个节点渲染（detail.js:221-240）：
  - `kind === 'missing'`：缩进、灰色斜体，「上游」+ `note || '上游日志未获取'`。
  - 其他节点：角色为 `depth ? (station_name || station_id || '主站') : '业务站'`；`type === 5` 显示红字「报错」，否则绿字「正常」；随后 ` · <fmtShort(created_at)> · <model_name || '-'> · 渠道 <channel_name || '-'>[ (#<channel_id>)] · 耗时 <use_time || 0>s`；有 content 时显示报错框；末行灰色等宽 `rid <request_id || '-'> → up <upstream_request_id || '-'>`。depth=1 的节点缩进并带蓝色左边（legacy.css:210）。
  - `errors` 非空时底部黄色提示「部分主站不可达：<station_name || station_id>（<message>）」，多条以「；」连接（detail.js:244-248）。
- 右节点回填（detail.js:198-215）：取 `depth === 1 && kind !== 'missing'` 的节点。
  - 没有：「上游」/「无记录」（灰）/「日志已清理 / 主站未标记 / 查询超时」。
  - 有：以最后一个为准，角色 `station_name || station_id || '主站'`，名称 `channel_name || '-'`，副行 `<N> 次尝试 · 含报错` 或 `· 正常`；任一为 type=5 时加 fault 样式。

#### 3.4 Tab「② 影响范围」（detail.js:260-388）

说明文案（detail.html:59-62）：「本事件影响到的全部用户与全部报错调用。合并键不含用户维度，故同一处故障的所有受影响用户都归在这里；点击任意一行看该次调用的完整日志详情。」

并行请求两个接口（detail.js:274）：`GET /f/errmon/api/events/<event>/users` 与 `GET /f/errmon/api/events/<event>/calls?p=1&page_size=20[&request_id=<生效筛选词>]`。

统计 4 格（detail.js:279-284），取事件级聚合而不是当前页：

| 数值 | 标签 |
|---|---|
| `users.length` | 受影响用户数 |
| `ev.call_count` | 报错调用数 |
| `ev.token_count` | 涉及令牌数 |
| `ev.ip_count` | 涉及 IP 数 |

「受影响用户」表（detail.html:65-73，detail.js:286-295）：
- 数据：`{items:[{username, token_names, log_count, call_count, first_seen, last_seen}]}`，按 `COUNT(*) DESC, username ASC`（detail.go:12-20, 160-188）。不分页。
- 列：用户（`username || '-'`，title 全名）| 令牌（`token_names` 按逗号拆成标签，空为灰 `-`，detail.js:252-258）| 调用次数 `call_count` | 报错条数 `log_count`（红）| 首次 `fmtShort(first_seen)` | 最近 `fmtShort(last_seen)`。
- 空：「暂无用户记录」。

「全部报错调用（点击查看详情）」表（detail.html:75-97，detail.js:342-366）：
- 数据：`{items, total, page, page_size}`；一行对应一个 request_id，同站重试合并并记 `attempts`，空 request_id 合为一行；按该调用首次时间倒序（detail.go:22-41, 55-114）。
- 列：时间 `fmtShort(first_seen)` | 用户 `username || '-'` | 令牌（单个标签或灰 `-`）| request_id（11px 等宽，空为「（缺失）」）| IP（等宽，空为 `-`）| 渠道 / 模型（`channel_name || '-'` + 灰字 ` / <model_name || '-'>`）| 状态码（红，0 为 `—`）| 尝试 `<attempts> 次` | 报错内容（`content || '-'`，宽列最多 420px，title 全文）| 灰字「查看详情 →」。
- 单元格不换行，最宽 260px 省略号（legacy.css:343-348）。整行可点，打开日志抽屉（见第三部分）。
- 筛选：输入框 placeholder「按 request_id / 上游请求 ID 筛选，支持片段」；按钮「筛选」（主按钮）、「清空」；回车等同「筛选」（detail.html:77-82，detail.js:525-534）。后端做子串匹配，同时比对 request_id 与 upstream_request_id，`%`、`_`、`\` 按字面处理（detail.go:61-70, 194-198）。提交后回到第 1 页。生效词与输入框分开保存，翻页沿用生效词，直到再次提交（detail.js:268-270）。
- 分页：每页 20（detail.js:266-267）。文案 `第 <当前> / <总页数> 页 · 共 <total> 次调用`；到头的按钮 disabled；总页数 ≤1 时整条隐藏（`.is-hidden`）（detail.js:317-326，legacy.css:519-523）。翻页只重拉调用表（detail.js:329-338）。初始 HTML 文案「第 1 页」（detail.html:95）。

#### 3.5 Tab「③ 渠道情况」（detail.js:392-414）

- 说明「本事件涉及的业务站路由渠道及其报错事实。」及黄色提示（detail.html:101-108）：「一期仅展示**业务站侧路由渠道**：上游实际承接渠道需跨站追溯获得（见「本次调用链」），未落本地表；渠道在各分组中的优先级 / 权重需要「渠道配置快照」表，一期未采集，故不展示。本页只回显报错事实，不推断未报错渠道是否正常。」
- 接口 `GET /f/errmon/api/events/<event>/channels` → `{items:[{channel_id, channel_name, model_name, status_code, log_count, call_count, user_count, first_seen, last_seen}]}`，按渠道 ID、渠道名、模型、状态码分组，报错条数倒序（detail.go:119-157）。合并键已固定渠道、模型、状态码，通常只有 1 行。
- 列：渠道（`channel_name || '未记录'` + 灰色等宽 ` #<channel_id>`）| 模型 `model_name || '-'` | 状态码（红，0 为 `—`）| 报错条数（红）| 影响调用 | 影响用户 | 首次 | 最近（`fmtShort`）。
- 空：「暂无渠道记录」。

#### 3.6 处理记录（detail.js:420-448）

由事件字段推导，没有独立流水接口。时间用 `fmtTime`。

| 圆点 | 标题 | 时间 | 描述 |
|---|---|---|---|
| 红 | 事件创建 | `first_seen` | `首条业务站报错日志触发，合并键 <merge_key>` |
| 蓝 | 最近一次报错 | `last_seen` | `累计 <log_count> 条报错日志 · <call_count> 次调用 · <user_count> 个用户` |
| 绿（仅非 unhandled 且 handled_at>0） | 标记为已处理 / 标记为不需要处理 | `handled_at` | `<resolution || '-'>　（操作人 <handled_by || '-'>）` |

### 4. 筛选与控件

- 页面级筛选：无。
- Tab 切换：见 §2。
- 调用表的筛选与分页：见 §3.4。
- 持久化：无 localStorage、无 URL（Tab、调用表页码、筛选词都不保存）。
- 调用表输入框没有 OpsClearable 的「×」，因为 `.em-calls-filter` 不在其容器列表中（shell-nav.js:196-198）；清空靠显式「清空」按钮。

### 5. 操作

- 「处理」：弹窗文案、校验、请求、提示与列表页相同，标题为 `处置事件 #<ev.id>`（detail.js:452-484）。成功后 `loadAll()` 重新拉取事件头、统计、时间线和三个 Tab（detail.js:480）；Tab② 回到第 1 页并保留生效筛选词（detail.js:274）。
- 「改回未处理」：确认框与列表页相同（同样只显示标题）；`POST /f/errmon/api/events/<ev.id>/reopen`；成功 toast「已改回未处理」后 `loadAll()`；失败 toast「操作失败：<错误>」（detail.js:486-502）。
- 打开日志抽屉：点击调用表的行（detail.js:353, 372-388）。
- 权限：与列表页相同。页面不看 OpsPerm，写按钮对只读账号可见，服务端返回 403。

### 6. 自动刷新、并发与竞态

- 没有轮询。唯一的定时器在未处理时每秒刷新「持续时长」，每次渲染先清旧定时器（detail.js:106-113）。
- 加载顺序：先请求事件，失败即停止；成功后渲染事件头、统计、时间线，再同时启动 Tab①（logs → trace 串行）、Tab②（users 与 calls 并行）、Tab③（detail.js:48-67, 274）。各 Tab 独立成败。
- 调用表翻页与筛选没有序号保护，快速连点时旧响应可能覆盖新结果；`callsPage` 在请求发出前就已改写（detail.js:307）。

### 7. 状态

- 事件加载中：标题位「加载中…」（detail.html:21），其他区域空白，按钮隐藏。
- 事件加载失败：标题位改为「加载失败：<错误>」，其他区域保持空白（detail.js:55-58）。
- Tab①：
  - 无日志：「暂无日志」，不渲染节点条（detail.js:136-139）。
  - logs 失败：「加载失败：<错误>」（detail.js:147-149）。
  - 链路加载中：「加载中…」（detail.js:177）。
  - 链路失败：「链路查询失败：<错误>」（detail.js:192-194）。
  - 链路为空：「无链路记录（该日志缺 request_id，或上游日志已清理）」（detail.js:218-220）。
  - 部分主站失败：底部「部分主站不可达：…」（detail.js:244-248）。
- Tab②：
  - users 或 calls 任一失败，错误统一写进「受影响用户」表：「加载失败：<错误>」（detail.js:298-301）。
  - 翻页或筛选失败写进调用表：「加载失败：<错误>」（detail.js:334-337）。
  - 调用为空：「暂无报错调用」；有筛选词无命中：「没有匹配「<词>」的调用，试试更短的片段」（detail.js:344-351）。
- Tab③：空「暂无渠道记录」；失败「加载失败：<错误>」（detail.js:396-399, 411-413）。
- 表格加载期间没有加载提示，tbody 为空。

### 8. 跳转与深链

- 返回：「← 返回报错列表」是普通链接 `/f/errmon/`，列表回到默认筛选（detail.html:13）。非嵌入时外壳拦截同源链接点击，显示「正在切换页面…」过渡层（shell-nav.js:27-66）。
- 钉钉深链 `/f/errmon/detail?event=<id>`：未登录时 302 到 `/login?expired=1&return=<原地址>`，登录后回到详情（auth/middleware.go:57-74）；没有 errmon 权限时返回 403 纯文本。
- 跨功能依赖：Tab① 和抽屉都调用 `/f/logaggr/api/trace`，按 logaggr 的权限鉴权。没有 logaggr 读权限的账号这一请求得到 403（server.go:190-212），Tab① 显示 JSON 解析错误，抽屉显示「链路加载失败：请求失败」。
- 在外层 SPA 的 iframe 中进入详情时，外层 hash 仍是报错监控；刷新外层回到列表（web/src/main.tsx:123-129, 360-421）。

### 9. 依赖的外壳全局对象与语义

- `OPS_ACTIVE = "errmon"`（detail.js:4）、`OpsTable.esc`（detail.js:6）、`OpsUI.toast`、`OpsUI.confirm`，语义同列表页 §9。
- `window.logsById`：由 log-drawer.js:495 初始化，detail.js 写入（detail.js:142, 383）。
- `openDetail`、`closeDetail` 是 log-drawer.js 的全局函数，detail.js 与 detail.html 的内联 onclick 直接调用（detail.html:150, 154）。
- 两个脚本共享 detail.js 定义的顶层 `$` 与 `esc`（detail.js:6-7），抽屉函数在调用时读取。mount_test.go:444 禁止两个脚本定义同名顶层符号。
- 本页不使用 OpsSubview、OpsClearable、OpsPerm。

### 10. 已知怪癖或疑似 bug

1. `handled_by` 恒为空：前端处置时不发 `operator`，后端只用请求体里的 operator（app.js:322，detail.js:474，handler.go:322）。头部处置说明与时间线里的操作人都显示 `-`；真实操作人只在外壳审计 ops_audit 里。
2. 改回未处理后，头部旧的处置说明不会消失：renderHead 只在已处置时设置并显示 `#hNote`，没有隐藏分支（detail.js:93-98）。
3. 改回确认框正文丢失，同列表页 §10-1。
4. Tab① 说明写「点击节点筛选下方日志」，节点没有点击行为，只有 `cursor:pointer` 样式（detail.html:51，legacy.css:385-388）；链路节点也不能打开日志抽屉。
5. 链路请求失败时右节点一直停在「实时查询中…」，失败分支不回填（detail.js:192-194）。
6. 同一条链路在两处的判定不同：Tab① 只把 `type === 5` 当报错，也不高亮 `is_current`；抽屉还认 `parsed_other.error/is_error/frt_error`，并高亮当前节点（detail.js:227，log-drawer.js:439-443, 482-485）。
7. Tab② 用 Promise.all：calls 失败会连带丢弃已成功的 users 数据和统计，错误显示在用户表而不是调用表（detail.js:274, 298-301）。
8. 计数口径不一致：「受影响用户数」是 `users.length`，空用户名也算一组，头部「影响用户数」不计空用户名；分页「共 N 次调用」把空 request_id 算作一组，「报错调用数」不计空 request_id，两者可能差 1（detail.js:281-282，detail.go:76-78, 162-168，store.go:248-252）。
9. 调用表翻页失败后 `callsPage` 已改变，分页条却未更新，再点翻页会跳过一页（detail.js:307-313, 329-337）。
10. 令牌名本身含逗号时会被拆成多个标签（GROUP_CONCAT 用逗号拼接，detail.js:253，detail.go:163）。
11. 头部只显示 `station_id`，不显示站点名；也不显示触发用户与首条报错内容（detail.js:84-91）。
12. 非 JSON 错误响应导致 SyntaxError 文案，同列表页 §10-9（detail.js:40-41, 476, 495）。

---

## 三、日志抽屉（详情页内）

### 1. 页面目的与入口

- 用途：展示一次报错调用的完整日志，渲染代码整块搬自「日志归集」页，以保证两处字段与口径一致（log-drawer.js:1-9）。
- 唯一入口：详情页 Tab② 调用表的行 → `openLogDetail(src_log_id)`（detail.js:353, 372-388）。
- 无 URL 参数，不能深链。

### 2. 布局分区

- 右侧滑出：遮罩 `rgba(15,23,42,.45)`，面板宽 920px、最大 96vw、整面板纵向滚动，入场 0.25s 平移（legacy.css:168-176, 421-422）。
- 头部吸顶：标题「日志详情」与「关闭」按钮（detail.html:152-155，legacy.css:177-181）。
- 主体卡片按顺序（log-drawer.js:357-366），没有内容的卡片整张省略：
  1. 两列网格（≤560px 变单列，legacy.css:458-459）：「基础信息」「计费与性能」「Token 用量」。
  2. 「请求标识」：request_id 与 upstream_request_id 都空时不出。
  3. 「请求链路」：同上条件。
  4. 「倍率与价格」「管理员信息」「其他信息」：依赖 `parsed_other`，见 §10。
  5. 折叠块「原始 content」「原始 other」，默认收起。
- ≤768px：除面板受 96vw 限制外无差异。

### 3. 展示的数据

数据来源：
- 日志行：优先取详情页缓存 `logsById[src_log_id]`（Tab① 预填的前 100 条）；未命中时 `GET /f/errmon/api/events/<event>/logs/<src_log_id>` 取单条 ErrorLog（detail.js:377-384，handler.go:244-264，store.go:366-378）。错误：400「非法日志 ID」、404「日志不存在」。
- ErrorLog 的 JSON 字段（model.go:41-70）：`id`、`station_id`、`src_log_id`、`created_at`、`ingested_at`、`username`、`token_id`、`token_name`、`ip`、`model_name`、`channel_id`、`channel_name`、`request_id`、`upstream_request_id`、`status_code`、`content`、`other`、`event_id`、`type`、`quota`、`prompt_tokens`、`completion_tokens`、`use_time`、`is_stream`、`group`。没有 `parsed_other`、`type_name`。
- 汇率：每个站点首次打开时 `GET /f/errmon/api/currency?station=<station_id>`（credentials same-origin）→ `{quota_per_unit, quota_display_type, usd_exchange_rate, custom_currency_symbol, custom_currency_exchange_rate}`，只用 `quota_per_unit` 与 `usd_exchange_rate`（log-drawer.js:81-101，handler.go:269-285，upstream/upstream.go:183-189）。成功后按站缓存；失败置 0 且不缓存，下次打开重试。后端错误：503「上游不可用」、400「未知业务站」、502 透传上游错误。抽屉在这次请求完成后才渲染（log-drawer.js:355）。

各卡片：
- 基础信息（log-drawer.js:181-200）：

  | 行 | 值 |
  |---|---|
  | 日志 ID | `id`（本地主键，见 §10） |
  | 时间 | `created_at`，`YYYY-MM-DD HH:mm:ss` |
  | 类型 | `type_name` |
  | 用户 | `username` |
  | 令牌 | `token_name (#token_id)`；无名有 ID 时 `#token_id` |
  | 模型 | `model_name` |
  | 渠道 | `channel_name (#channel_id)`，规则同令牌 |
  | 分组 | `group` |
  | IP | `ip` |

  空值（undefined、null、空串）显示 `-`（log-drawer.js:11-13）。
- 计费与性能（log-drawer.js:202-225）：
  - 额度（重点行）：quota>0 时琥珀色 `quota.toLocaleString('zh-CN')`，有汇率时同行追加 `¥<quota / quota_per_unit * usd_exchange_rate>`，保留 2–4 位小数；没有汇率只显示额度；quota 为 0 显示灰 `-`（log-drawer.js:15-29）。
  - 耗时（重点行）：`use_time` > 0 时彩色标签 `<x.x>s` 加灰字「总」，<10s 绿、<30s 黄、其他红；`parsed_other.frt` > 0 时追加 `<x.x>s` 加「首字」，<5s 绿、<10s 黄、其他红；都没有时显示 `-`（log-drawer.js:44-52, 104-119, 210-218）。
  - 流式：标签「流式」（绿）或「非流」（灰）。
- Token 用量（log-drawer.js:228-244）：重点行「输入 / 输出」为 `入 <prompt_tokens> → 出 <completion_tokens>  共 <两者之和>`，千分位，0 显示为 `0`。缓存写入、命中大于 0 时追加「缓存创建（写入）」「缓存读取（命中）」，数据取自 `parsed_other`（log-drawer.js:56-64）。
- 请求标识（log-drawer.js:246-254）：`request_id`、`upstream_request_id` 两行，有值时带「复制」按钮，复制后按钮显示「已复制」1.2 秒；clipboard API 不可用时退回 execCommand，失败静默（log-drawer.js:133-163）。
- 请求链路（log-drawer.js:377-479）：初始「链路加载中…」。请求 `GET /f/logaggr/api/trace?station=<station_id>&id=<src_log_id || id>`，request_id、upstream_request_id 非空才带（log-drawer.js:389-395）。渲染为竖向时间线：
  - 部分失败：头部「部分主站查询失败（不影响已命中节点）」，每站一行「· <station_name || station_id || '?'>：<message || '未知原因'>」。
  - 空：「未查到关联日志。可能日志已清理，或上游请求 ID 对应的主站未在站点管理中标记为「主站」。」
  - missing 节点：缩进、虚线框，「↳ <note || '上游日志未获取'>」。
  - 普通节点头部：类型徽 `type_name || '未知'`（type 2 绿、5 红）；「渠道 <channel_name || #channel_id>」；来源徽，主站节点为蓝色「主站 <station_name || station_id>」（title「按上游请求 ID 在主站命中」），其他为灰色「本站 发起」；`is_current` 时绿色「当前」；右侧完整时间。主站节点（`kind` 或 `source` 为 main）缩进为子级。
  - 错误节点（type=5，或节点 parsed_other 含 error/is_error/frt_error）标红，明细行 `HTTP <status_code> · code=<error_code> · <error_type>`（取节点 parsed_other），再显示 content。
  - 节点 `admin_info.use_channel` 多于 1 个时显示「降级路径：a → b → c」。
  - 失败：「链路加载失败：<错误 || '请求失败'>」。
- 倍率与价格（log-drawer.js:257-285）：模型倍率 `model_ratio`、补全倍率 `completion_ratio`、分组倍率 `group_ratio`、用户分组倍率 `user_group_ratio`、模型价格 `model_price`、缓存倍率 `cache_ratio`（数值按 6 位小数去浮点尾噪）、推理力度 `reasoning_effort`；`is_model_mapped` 时「映射后模型」= `upstream_model_name`；`billing_mode` 时「计费模式」。
- 管理员信息（log-drawer.js:287-313）：「实际渠道链」标签组；「多 Key」`是 · index <multi_key_index>`；「本地计 token」`是`；其余 admin_info 键原样列出，对象值 JSON 化。
- 其他信息（log-drawer.js:316-334）：parsed_other 中未被以上卡片使用的键。
- 原始 content、原始 other（log-drawer.js:337-348）：`<details>` 默认收起；内容以 `{` 或 `[` 开头时尝试格式化为缩进 JSON；空值显示「（空）」。

### 4. 筛选与控件

无筛选。控件：「关闭」按钮；点击遮罩本身关闭（`event.target === this`，detail.html:150）；复制按钮；两个折叠块。没有键盘监听，ESC 不关闭。

### 5. 操作

- 只读，没有写操作，不涉及 OpsPerm。
- 调用缺少 `src_log_id` 时 toast「该调用缺少上游日志 ID，无法查看详情」，type 为 `warn`，OpsUI 没有这个类型，按中性样式显示（detail.js:373-376，shell-nav.js:110）。
- 单条明细拉取失败：toast「日志明细加载失败：<错误>」（err）（detail.js:385-386）。

### 6. 自动刷新、并发与竞态

- 没有轮询。每次打开都重新渲染并重新请求链路。
- 打开顺序：缓存未命中时先拉单条日志 → 该站首次时拉汇率 → 渲染并显示 → 异步拉链路（detail.js:377-384，log-drawer.js:350-373）。
- 链路结果返回时只检查 `#traceBody` 是否存在（log-drawer.js:396-402），没有请求序号。连续打开两条日志时，前一条较慢的链路结果可能写进后一条的链路卡。

### 7. 状态

- 打开前的日志与汇率请求期间没有任何加载提示，抽屉在请求完成后才出现。
- 链路的加载中、空、部分失败、失败文案见 §3。
- 汇率失败静默，只是不显示人民币。
- 缓存中找不到行时 `openDetail` 直接返回，无提示（log-drawer.js:351-352）。

### 8. 跳转与深链

无链接、无 URL 状态。关闭时先移除 `show` 类，250ms 后 `display:none`（log-drawer.js:487-491）。

### 9. 依赖的外壳全局对象与语义

- detail.js 定义的全局 `$` 与 `esc`（即 `OpsTable.esc`）（log-drawer.js:128, 367-368）。
- 遮罩是 `.ops-drawer-overlay`，打开时外壳滚动锁给 body 加 `ops-modal-open`（shell-nav.js:823, 834-840）。
- 样式类 `ops-detail-*`、`ops-trace-*`、`ops-kv-tag`、`ops-copy-btn` 由 legacy.css:415-516 提供。

### 10. 已知怪癖或疑似 bug

1. errmon 的日志接口不返回 `parsed_other` 与 `type_name`（model.go:41-70）。因此「类型」恒为 `-`；首字耗时、缓存 token、「倍率与价格」「管理员信息」「其他信息」三张卡永远不出现，这些信息只能在「原始 other」里看（log-drawer.js:192, 211, 232, 356）。mount_test.go:317-330 的测试夹具手工塞了 parsed_other，掩盖了这一点。
2. 「日志 ID」显示的是本地 error_log 主键 `id`，不是主站日志 ID `src_log_id`，与日志归集页对不上（log-drawer.js:190）。
3. 人民币换算忽略 `quota_display_type`，一律用 `usd_exchange_rate` 乘出 `¥`（log-drawer.js:22-29）。
4. 存量日志采集时没有计费与性能列，`is_stream` 为零值，抽屉显示「非流」，可能误导（model.go:61-69）。
5. 链路结果串写，见 §6。

---

## 附：页面使用的接口

| 方法 | 路径 | 参数或请求体 | 使用处 |
|---|---|---|---|
| GET | `/f/errmon/api/stations` | 无 | 列表页站点下拉 |
| GET | `/f/errmon/api/overview` | `station` | 列表页 KPI |
| GET | `/f/errmon/api/events` | `p`、`page_size`、`station`、`status`、`status_code`、`request_id`、`last_from`、`last_to`（后端另有未用的 `start`、`end`） | 列表页 |
| POST | `/f/errmon/api/events/{id}/handle` | `{status, resolution}`（后端可选 `operator`，页面未发） | 列表页、详情页 |
| POST | `/f/errmon/api/events/{id}/reopen` | 无 | 列表页、详情页 |
| GET | `/f/errmon/api/events/{id}` | 无 | 详情页 |
| GET | `/f/errmon/api/events/{id}/logs` | `p`、`page_size`（页面用 100） | 详情页 Tab① |
| GET | `/f/errmon/api/events/{id}/logs/{logID}` | `logID` 为 `src_log_id` | 日志抽屉 |
| GET | `/f/errmon/api/events/{id}/users` | 无 | 详情页 Tab② |
| GET | `/f/errmon/api/events/{id}/calls` | `p`、`page_size`、`request_id` | 详情页 Tab② |
| GET | `/f/errmon/api/events/{id}/channels` | 无 | 详情页 Tab③ |
| GET | `/f/errmon/api/currency` | `station` | 日志抽屉 |
| GET | `/f/logaggr/api/trace` | `station`、`request_id`、`upstream_request_id`、`id` | 详情页 Tab①、日志抽屉 |
| GET | `/f/latmon/api/events` | `page_size=50` | 列表页窄屏「延迟预警」子视图 |
| POST | `/f/errmon/api/backfill` | `station`、`days` | 页面未使用（feature.go:108） |

路由注册见 feature.go:93-108。
