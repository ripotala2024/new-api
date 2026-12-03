# 用户余额监控（userbalance）旧页对等清单

基线提交 `aa3c8f384`。本文记录 `/f/userbalance/` 在该提交时的实际行为，作为 React 原生页面的对齐基线。只记录现状，疑似缺陷集中写在第 10 节，不在此修复。

引用约定：
- `index.html`、`app.js` 指 `internal/feature/userbalance/ui/` 下的文件；不带目录的 `*.go`（`feature.go`、`handler.go`、`types.go`、`model.go`、`collect.go`、`store.go`、`poll_job.go`、`alert_gate.go`）指 `internal/feature/userbalance/` 包。
- `shell-nav.js`、`shell-table.js`、`shell.css` 在 `internal/shell/server/static/`；`server.go`、`group.go` 在 `internal/shell/server/`；`upstream.go` 指 `internal/shell/upstream/upstream.go`；`authz/perm.go` 在 `internal/shell/`。
- `legacy.css` 指 `web/src/legacy.css`，userbalance 样式在 1847–1932 行；`mobile-frame.ts`、`main.tsx` 在 `web/src/`。
- `monitor.html` 指 `internal/feature/datasource/ui/monitor.html`；`dashboard/ui/index.html`、`dingtalk-miniapp/…` 按仓库相对路径。

通用口径：
- 本页不经统一请求函数，每处直接 `fetch`，先 `await r.json()` 再看 `r.ok`，失败抛 `d.error || <固定兜底文案>`（例如 app.js:210-212、237-239）。后端错误体为 `{"error":"…"}`（handler.go:491-494）。外壳 403 是纯文本 `forbidden`（server.go:209-211），会话失效是 302 到登录页，二者都不是 JSON，`r.json()` 会直接抛浏览器的 JSON 解析错误文本。
- 金额与额度：页面优先显示后端算好的展示文本（`*_display`），为空时退回 quota 整数加千分位（en-US），null 显示 `—`（app.js:16-23）。后端展示文本规则：TOKENS 模式为 quota 整数加千分位；其他模式为「货币符号 + 两位小数加千分位」，如 `$8,026.58`（poll_job.go:161-169，model.go:168-202）。换算：USD 用 `$` 且除以 `quota_per_unit`（缺省 500000）；CNY 用 `¥` 且按 `usd_exchange_rate`；CUSTOM 用自定义符号（缺省 `¤`）与自定义汇率（upstream.go:202-251）。
- 时间：`fmtDate` 按浏览器本地时区输出 `YYYY-MM-DD HH:mm`（app.js:34-38）。

## 1. 页面目的与入口（含 URL query 参数、默认值）

- 用途：跨全部运营站点查看用户额度、令牌额度与令牌过期时间；配置每站默认阈值；把对象加入或移出监控名单、设置对象覆盖阈值、静默告警（app.js:1-3）。
- 副标题原文（index.html:13-16）：「跨全部运营站点采集用户额度与令牌额度/过期时间 · 名单内对象低于阈值或临近过期时钉钉通知 · 数据全部经官方 REST 实时拉取，不落本地表」。
- 服务端：`GET /f/userbalance/` 返回内嵌 index.html，脚本 `/f/userbalance/ui/app.js` 由 `/ui/` 文件服务提供；页面与 API 是否可用无关，始终挂载（feature.go:77-88）。
- 降级：本地库、站点注册表或上游工厂任一缺失时，只注册 `GET /api/overview`、`GET /api/stations`、`GET /api/watches`，三者都回 503 `{"error":"userbalance 本地库或站点注册表不可用"}`；写接口不注册（feature.go:43-52、103-105）。
- 导航：feature id `userbalance`，标题「用户余额监控」（feature.go:28-29），侧栏「监控」组（group.go:27）。页标题「用户余额监控 · ops-site」（index.html:6），body `data-ops-page="userbalance"`（index.html:10）。`window.OPS_ACTIVE = "userbalance"` 在 shell-nav.js 之前赋值（index.html:119-121）。
- 移动端底部 tab「余额」在本页高亮，但其 href 是 `/f/datasource/monitor`（shell-nav.js:439）。
- URL query：无。页面不读 query，也不把筛选写回 URL。
- 默认值：站点「全部站点」、类型「仅用户」（`user`）、状态「启用」（`1`）、两个勾选框不勾、名称与分组为空（index.html:29-52）；排序按剩余额度升序（app.js:13）；第 1 页，每页 50 条（app.js:11-13）。

## 2. 布局分区（按显示顺序；PC 与 ≤768px 移动端差异；分段/子视图 tab）

PC 显示顺序：

1. 外壳侧栏与顶栏。顶栏标题「用户余额监控」来自 `/api/nav`（shell-nav.js:596-606）。
2. 页头 `.ops-page-lead`（index.html:12-20）：左侧副标题；右侧「⟳ 刷新」按钮，title「重新拉取全部站点」，按钮内 `#refreshAgo` 显示上次加载距今时间。
3. 站点汇总卡网格 `#cards`（index.html:22）。PC 为 `repeat(auto-fill,minmax(230px,1fr))`（legacy.css:1856）；另有 `.ub-cards` 的 Tailwind 规则（legacy.css:2758-2761、2812-2814），两者叠加后的实际列数需浏览器确认。
4. 筛选栏 `#filterBar.ops-filter-bar`（index.html:27-58），控件见第 4 节；最右侧 `#msg` 状态文字。
5. 对象表挂载点 `#tableMount`（index.html:65），OpsTable 卡片标题「监控对象」（app.js:170）。
6. 总数行 `#cnt`，右对齐，初始「—」（index.html:66；legacy.css:1902）。
7. 分页卡：「← 上一页」、`#pageInfo`（初始「第 1 页」）、「下一页 →」，靠右（index.html:67-73；legacy.css:1893）。
8. 模态：站点阈值配置 `#cfgModal`（index.html:77-97）、对象监控设置 `#watchModal`（index.html:100-117）。

分段/子视图：本页不调用 OpsSubview。移动端「余额」tab 的「用户余额」分段在渠道余额监控页上，只展示名单（见 channel-balance.md）。

≤768px 差异：
- 外壳：侧栏变抽屉，出现底部 tab 栏。
- 「⚙ 筛选条件」触发按钮（index.html:25）只在窄屏显示，整宽（legacy.css:1901、1907）。
- 筛选栏变成底部抽屉：`position:fixed` 贴底，纵向排列，最高 82vh，可滚动，圆角顶边，默认移出视口，`body.ub-filter-open` 时滑入（legacy.css:1912-1924）。抽屉内多一个「取消」按钮（index.html:56；legacy.css:1908）。遮罩 `#filterOverlay` 只在窄屏打开时显示（legacy.css:1909-1910）。
- 对象表转三层卡片（列的 `mobile` 字段见 3.4）：主行左侧对象名作标题，右侧剩余额度作数值（下方小字「剩余额度」）；徽章行依次是类型、站点、状态、监控（按钮最小高度 40px，legacy.css:1931）；「详情」折叠区是已用、生效阈值、过期时间。窄屏没有表头，因此没有排序入口。
- 外壳把按钮、输入框、下拉最小高度抬到 40px（shell.css:665-677）。

## 3. 每个分区展示的数据

### 3.1 站点配置（下拉与汇总卡阈值行的数据源）

- 接口：`GET /f/userbalance/api/stations`（app.js:209-221；handler.go:263-284）。
- 响应：`{stations:[…]}`，每项（types.go:77-88）：`station_id`、`station_name`、`user_threshold`、`token_threshold`（quota 整数）、`user_threshold_disp`、`token_threshold_disp`（显示货币浮点数）、`currency_symbol`（空串表示 TOKENS 模式）、`display_type`（USD|CNY|TOKENS|CUSTOM）、`expiry_days`、`updated_at`。
- 站点范围是注册表全部站点（主站与业务站），不只主站（handler.go:264）。每次调用都会逐站查一次上游计费展示配置（handler.go:272）。
- 页面把结果存入 `stationCfg[station_id]`，供汇总卡阈值行与配置弹窗回填（app.js:213-215）。

### 3.2 看板主体

- 接口：`GET /f/userbalance/api/overview?{query}`，`cache:'no-store'`（app.js:223-253；handler.go:27-108）。参数见第 4 节。
- 响应：`{items, stations, errors, total}`（types.go:47-52）。
- 后端口径：
  - 每次请求都实时逐站拉取全部用户与令牌，每类每站最多 50 页 × 100 条（collect.go:10-19、116-154）。`station` 为空时拉全部站点（handler.go:248-259）。
  - 已禁用令牌（status=2）在采集时直接跳过，不进列表、不计数（collect.go:133-146）。
  - 用户名称在 `display_name` 与 `username` 不同时拼成「username（display_name）」（collect.go:157-161）。
  - 生效阈值：名单覆盖值优先，否则按类型取站点默认；未入名单的对象也按站点默认试算（handler.go:126-133，model.go:91-112）。
  - 余额态：阈值 ≤0 恒为 `ok`；quota < 阈值为 `below`；无限额度令牌恒为 `ok`（handler.go:134-138，model.go:114-125）。
  - 过期态（只对令牌）：过期时间为 -1、≤0 或生效天数 ≤0 时为 `ok`；已过当前时间为 `expired`；剩余时间不超过生效天数为 `soon`（handler.go:139-143，model.go:127-140）。
  - 告警摘要：两类告警（余额、过期）里取最大的已发次数作 `alert_sent_count`；任一类已人工确认即 `alert_acked=true`（handler.go:147-159）。
  - 服务端排序：处于任一告警态（余额不足、临期、已过期）的对象置顶，其余按 quota 升序（handler.go:95-103）。前端会重新排序，见 3.4。

### 3.3 站点汇总卡

- 数据：`stations[]`（types.go:56-66）字段 `station_id`、`station_name`、`user_count`、`token_count`、`below_count`、`expiring_count`、`currency_symbol`、`display_type`、`truncated`；`errors[]`（types.go:69-73）字段 `station_id`、`station_name`、`error`。阈值行读 3.1 的 `stationCfg`（app.js:58-61）。
- 计数在筛选前统计：类型、名称、分组、状态、两个勾选框都不影响卡片数字；站点筛选会让卡片只剩该站（handler.go:76-93、95）。`below_count` 与 `expiring_count` 统计所有对象，不只名单内对象；`expiring_count` 同时计临期与已过期（handler.go:83-88）。
- 正常卡内容（app.js:62-75）：
  - 头部：站点名（单行省略，`title` 为全名），右侧链接样式按钮「配置阈值」（带 `data-ops-write`）。
  - 数字行：「{user_count}用户」「{token_count}令牌」「{below_count}额度告警」（数字红 `#dc2626`）「{expiring_count}临期」（数字橙 `#ea580c`）（legacy.css:1862-1865）。
  - 阈值行：`用户 {X} · 令牌 {Y} · 临期 {expiry_days||0} 天`。X、Y 为 `user_threshold_disp`、`token_threshold_disp`：值为 0 或缺失显示「未设」；有货币符号时显示「符号 + 两位小数」，TOKENS 模式显示整数，均带 en-US 千分位（app.js:59-61）。
  - `truncated` 为真时追加「⚠ 对象数超过单轮上限，列表可能不完整」（app.js:74）。
- 失败卡（每个 `errors[]` 一张，排在正常卡之后，红边浅红底）：头部站点名（`station_name` 为空时用 `station_id`）与「配置阈值」，正文「采集失败：{error}」（app.js:77-87；legacy.css:1867-1868）。后端失败文案：「站点 "…" 未配置或不存在」「拉取用户失败: …」「拉取令牌失败: …」或本地库错误（collect.go:89-111；handler.go:66-74）。
- 无正常卡也无失败卡时：「暂无站点，请先在「数据源设置」添加运营站点」（app.js:88）。

### 3.4 对象表

- 行数据 `items[]` 字段（collect.go:23-44 与 types.go:15-39 合并）：`station_id`、`station_name`、`kind`、`object_id`、`name`、`owner`、`group`、`status`、`status_name`、`quota`、`used_quota`、`unlimited`、`expired_time`、`created_at`、`last_used_at`、`remark`、`watched`、`watch_id`、`watch_enabled`、`override_threshold`、`override_expiry_days`、`effective_threshold`、`effective_expiry_days`、`state`、`expiry_state`、`last_checked_at`、`balance_display`、`used_display`、`threshold_display`、`currency_symbol`、`override_threshold_input`、`alert_sent_count`、`alert_acked`。页面不使用 `created_at`、`last_used_at`、`remark`、`watch_enabled`、`effective_expiry_days`、`last_checked_at`。
- 列定义（app.js:175-195）：

  | 列标题 | key | 排序键 | mobile | 显示规则 |
  |---|---|---|---|---|
  | 对象 | `name` | `name` | primary | 粗体对象名；有 `owner` 时下方灰色小字「所属 {owner}」 |
  | 类型 | `kind` | — | secondary | 标签「用户」（靛蓝底）或「令牌」（绿底）（legacy.css:1890-1892） |
  | 站点 | `station_name` | `station` | secondary | 站点名，下方灰色小字为分组 `group` |
  | 剩余额度 | `quota` | `balance` | primary | 见「余额单元格」；表头 title「按各站显示口径换算，与用户在业务站看到的金额一致」 |
  | 已用 | `used_quota` | `used` | fold | `money(used_display, used_quota)` |
  | 生效阈值 | `effective_threshold` | `threshold` | fold | `effective_threshold>0` 时显示 `money(threshold_display, effective_threshold)`，有覆盖值时后接灰色「 (覆盖)」；否则灰色「未设」 |
  | 过期时间 | `expired_time` | `expire` | fold | 见「过期单元格」 |
  | 状态 | `state` | — | secondary | 见「状态徽标」 |
  | 监控 | `watched` | — | secondary | 见「监控单元格」，列带 class `ub-col-act` |

- 余额单元格（app.js:130-134；legacy.css:1882-1883）：`unlimited` 为真显示灰色「无限额度」；`state === 'below'` 为红色；否则绿色；文本为 `money(balance_display, quota)`。
- 过期单元格（app.js:40-52）：用户显示灰色「—」；令牌 `expired_time` 为 -1 或 0 显示灰色「永不过期」；`expiry_state==='expired'` 或已过当前时间显示红色「已过期」加灰色日期；否则显示「剩 {天} 天」加灰色日期，`expiry_state==='soon'` 时橙色加粗。天数为 `floor((expired_time-now)/86400)`，不足一天显示「剩 0 天」。
- 状态徽标（app.js:135-146）：`state==='below'` 加红「⚠ 额度不足」；`expiry_state==='expired'` 加红「已过期」，`soon` 加琥珀「临期」；都没有时，`status===1` 显示绿「正常」，否则灰色显示 `status_name`（用户：启用/禁用；令牌：启用/禁用/已过期/已耗尽；其他「未知(n)」，collect.go:183-207）。
- 监控单元格（app.js:150-167）：
  - 已在名单：琥珀标签「★ 已监控」（title「已加入告警名单」）+ 小按钮「阈值…」（title「设置该对象的独立阈值，或移出监控」，带 `data-ops-write`）。
  - 不在名单：小按钮「加入监控」（带 `data-ops-write`）。
  - 已在名单且 `alert_sent_count>0`：`alert_acked` 为真时追加灰徽标「已确认」（title「告警已人工确认，条件恢复后自动重置」）；否则追加琥珀标签「已提醒」（title「已发送提醒，恢复或人工确认前不再重发」）和小按钮「🔕」（title「静默该对象当前全部告警，恢复后自动重置」，带 `data-ops-write`）。
- 排序（app.js:91-123）：前端对整份结果重新排序，默认 `balance` 升序。取值：`name` 按对象名、`station` 按站点名（字符串 `localeCompare`）；`balance` 无限额度取 `Number.MAX_SAFE_INTEGER`，否则 quota；`used` 按 used_quota；`threshold` 按 effective_threshold；`expire` 在 `expired_time>0` 时取该值，否则排到最后。点击当前排序列切换升降序，点击其他列改为该列升序，并回到第 1 页（app.js:107-115）。可排序列表头带箭头：当前列「▲」或「▼」，其他列「▲▼」（shell-table.js:167-179）。
- 分页（前端）：每页 50 条（app.js:11、124-126）。`#cnt` 显示「共 {过滤后总数} 个对象」，`#pageInfo` 显示「第 {page} / {totalPages} 页」，上一页、下一页在边界置灰（app.js:198-201）。OpsTable 卡片头右侧另有「共 {当前页行数} 条」（shell-table.js:140）。
- 空表：「没有匹配的对象」（app.js:171）。

### 3.5 分组候选与刷新时间

- 分组输入框的 datalist 从当前结果的 `group` 去重排序生成（app.js:255-261）。
- `#refreshAgo`：首次加载成功后才有值，小于 5 秒「刚刚」，小于 60 秒「N秒前」，否则「N分钟前」；每 15 秒重算一次（app.js:306-312）。

## 4. 筛选与控件

| 控件 | 类型 | 默认 | 可选项 / 取数 | 请求参数 | 变化时 |
|---|---|---|---|---|---|
| 站点 `#f-station`（index.html:28-29） | select | 「全部站点」（`''`） | 3.1 的站点列表，值 `station_id`，文本 `station_name`；重建选项时保留当前值（app.js:216-220） | `station` | 回到第 1 页并请求看板（app.js:282） |
| 类型 `#f-kind`（index.html:30-36） | select | 「仅用户」`user` | 「仅令牌」`token`、「用户 + 令牌」`''` | `kind`，空不传 | 同上（app.js:283） |
| 名称 `#f-keyword`（index.html:37-38） | text，占位「用户名 / 令牌名」 | 空 | 自由输入 | `keyword`（去空格），后端对名称与所属用户名做不区分大小写的包含匹配（handler.go:214、237-241） | 回车才请求（app.js:287） |
| 分组 `#f-group`（index.html:39-41） | text + datalist，占位「分组」 | 空 | datalist 见 3.5 | `group`（去空格），后端精确匹配（handler.go:225） | 回车才请求（app.js:288） |
| 状态 `#f-status`（index.html:42-50） | select | 「启用」`1` | 「禁用」`2`、「已过期」`3`、「已耗尽」`4`、「全部」`''` | `status`，空不传（handler.go:216、228） | 回到第 1 页并请求（app.js:284） |
| 仅已监控 `#f-watched`（index.html:51） | checkbox | 不勾 | — | 勾选时 `only_watched=1` | 同上（app.js:285） |
| 仅告警 `#f-below`（index.html:52） | checkbox | 不勾 | — | 勾选时 `only_below=1`，后端按「余额不足或临期或已过期」过滤（handler.go:234-236，types.go:41-44） | 同上（app.js:286） |
| 查询 `#btn-query`（index.html:53） | 主按钮 | — | — | — | 回到第 1 页，收起窄屏抽屉，请求看板（app.js:263） |
| 清空 `#btn-clear`（index.html:54） | 按钮 | — | — | — | 只清空名称与分组，派发 input 事件，再点击「查询」（app.js:264-271） |
| 取消 `#btn-filter-cancel`（index.html:56） | 按钮，仅窄屏 | — | — | — | 收起抽屉，不请求（app.js:277、279） |

- 逐项清空：外壳 OpsClearable 认 `.ops-filter-bar` 容器，给名称、分组输入框加「×」，点击后清空并点击 `#btn-query`（shell-nav.js:191-253）。
- 窄屏抽屉：「⚙ 筛选条件」打开（app.js:276、278）；「取消」或「查询」收起；遮罩点击被吞掉，不关闭（app.js:280-281）。
- 排序：见 3.4，只在宽屏表头可用。
- 分页：前端分页，见 3.4（app.js:205-206）。
- 持久化：无。没有 localStorage，也不写 URL，刷新页面后回到默认值。

## 5. 操作

### 5.1 刷新

- 「⟳ 刷新」按钮（index.html:17-19）：点击后置灰并旋转图标，依次请求站点配置与看板；成功 toast「已刷新」（中性样式）；失败 toast「刷新失败：{error}」（err）；结束后恢复按钮（app.js:290-304）。不受权限限制。

### 5.2 站点阈值配置

- 入口：汇总卡与失败卡上的「配置阈值」，带 `data-ops-write`（app.js:65、83）。
- 打开（app.js:315-326）：标题「阈值配置：{station_name 或 station_id}」；回填 `user_threshold_disp||0`、`token_threshold_disp||0`、`expiry_days||0`；单位提示有货币符号时「阈值单位：{符号}（显示货币）」，否则「阈值单位：tokens」。HTML 初始标题「站点阈值配置」、初始提示「阈值单位：显示货币」会被覆盖（index.html:79、82）。
- 字段（index.html:83-90）：
  - 「用户额度阈值」：number，step 0.01，min 0；提示「用户剩余额度低于此值告警；0=不告警。按该站显示货币填（与业务站一致）」。
  - 「令牌额度阈值」：number，step 0.01，min 0；提示「令牌剩余额度低于此值告警；0=不告警」。
  - 「令牌临期提前告警（天）」：number，step 1，min 0；提示「令牌剩余天数少于此值时告警；0=不做临期告警。永不过期的令牌不参与」。
- 保存（`#cfgSave`，带 `data-ops-write`）：`PUT /f/userbalance/api/config`，体 `{station_id, user_threshold: parseFloat||0, token_threshold: parseFloat||0, expiry_days: parseInt||0}`（app.js:330-340）。前端不校验。后端把显示货币换算回 quota 存储（handler.go:311-316）；校验文案：「station_id 不能为空」「站点不存在：{id}」「阈值与天数不能为负」，请求体解析失败时为 Go 的原始错误文本（handler.go:295-310）。
- 成功：关闭弹窗，toast「已保存」（中性），重新请求站点配置与看板（app.js:343-346）。失败：toast「保存失败：{error}」（err），弹窗保持打开（app.js:347-349）。
- 「取消」关闭（app.js:327）。遮罩不绑定关闭事件（index.html:76，app.js:328），没有 ESC 处理，没有右上角关闭键。

### 5.3 加入监控

- 入口：不在名单的行「加入监控」（app.js:158）。
- 先在当前结果里按 `station_id|kind|object_id` 找对象，找不到时 toast「对象已失效，请刷新」（err）（app.js:353-360）。
- 请求：`POST /f/userbalance/api/watches`，体 `{station_id, kind, object_id, object_name: name, owner: owner||''}`，不带阈值与天数（app.js:362-368）。响应 `{ok, id}`。后端按 `station_id+kind+object_id` 唯一 upsert（store.go:95-123）。后端文案：「站点不存在：{id}」「object_id 必须为正整数」「阈值与天数不能为负」「kind 必须为 user 或 token，收到 "…"」（handler.go:396-421，store.go:97-102）。
- 成功 toast「已加入监控」（中性），重新请求看板；失败 toast「加入失败：{error}」（err）（app.js:369-375）。

### 5.4 对象监控设置（阈值…）

- 入口：名单内对象的「阈值…」（app.js:157）。找不到对象时 toast「对象已失效，请刷新」（err）（app.js:395）。
- 打开（app.js:393-405）：标题「监控设置：{name}」；「覆盖额度阈值」回填 `override_threshold_input||0`；「覆盖临期天数」回填 `override_expiry_days||0`，该行只对令牌显示；单位提示「阈值单位：{符号}（显示货币），0=用站点默认」或「阈值单位：tokens，0=用站点默认」。
- 字段（index.html:106-109）：「覆盖额度阈值」number step 0.01 min 0，提示「留空或 0 表示沿用所属站点的默认阈值。按该站显示货币填」；「覆盖临期天数」number step 1 min 0，提示「留空或 0 表示沿用站点默认；仅令牌有效」。
- 保存（`#wSave`，带 `data-ops-write`）：`PUT /f/userbalance/api/watches/{watch_id}`，体 `{threshold: parseFloat||0, expiry_days: parseInt||0, enabled: true}`（app.js:408-419）。后端文案：「id 非法，须为正整数」「阈值与天数不能为负」「名单条目不存在」「名单条目 {id} 不存在」（handler.go:425-460，types.go:9，store.go:137-139）。成功：关闭弹窗，toast「已保存」，重新请求看板；失败：toast「保存失败：{error}」（err）（app.js:420-427）。
- 移出监控（`#wRemove`，红字，靠左，带 `data-ops-write`，index.html:112）：二次确认 `OpsUI.confirm('确定把「{name}」移出监控名单？移出后不再对它告警。')`，标题为默认「请确认」，确认按钮为红色危险样式（app.js:433；shell-nav.js:121-129）。确认后 `DELETE /f/userbalance/api/watches/{watch_id}`；后端同时删除该对象的告警收敛与采集记录（store.go:159-189）。成功：关闭弹窗，toast「已移出监控」，重新请求看板；失败：toast「移出失败：{error}」（err）；后端文案「名单条目 {id} 不存在」（app.js:434-444，store.go:165-167）。
- 「取消」关闭（app.js:406）。遮罩与 ESC 都不关闭。

### 5.5 静默告警（🔕）

- 入口：名单内、已发过提醒且未确认的对象（app.js:160-165）。
- 二次确认：`OpsUI.confirm('确认静默该对象当前全部告警？条件恢复后自动重置，下次再触发会重新提醒。')`，默认标题「请确认」，红色确认按钮（app.js:380）。
- 请求：`POST /f/userbalance/api/ack/{watch_id}`，无请求体；后端把该对象全部告警类型置为已确认（handler.go:176-203，store.go:237-243）。响应体解析失败按空对象处理，要求 `r.ok && d.ok`（app.js:383-385）。
- 成功 toast「已确认静默」（中性），重新请求看板；失败 toast 直接显示错误文本（err），可能为「名单条目不存在」「告警收敛不可用」「id 非法，须为正整数」或兜底「操作失败」（app.js:386-390）。

### 5.6 权限控制

- 带 `data-ops-write` 的元素：卡片「配置阈值」、`#cfgSave`、行内「加入监控」「阈值…」「🔕」、`#wRemove`、`#wSave`（app.js:65、83、157-158、164；index.html:94、112、114）。
- 每次 `renderTable` 末尾对整页调用 `OpsPerm.applyReadonly()`（app.js:202）。非 `write` 级别时上述按钮置灰，补 title「只读权限，无法操作」（shell-nav.js:558-574）。刷新、筛选、排序、翻页不受限制。
- 服务端：`/f/userbalance/` 下写方法需要 write 级别，否则 403 纯文本 `forbidden`（server.go:203-212，authz/perm.go:11-31）。

## 6. 自动刷新/轮询间隔、请求并发与竞态处理

- 页面没有数据轮询，只有 `#refreshAgo` 每 15 秒重算（app.js:312）。
- 后端采集任务 `userbalance.poll` 默认每 5 分钟一次，可用 `OPS_USERBALANCE_POLL_SEC` 调整（feature.go:16-18、68-74、90-101）。它只为名单对象写采集结果与告警状态；看板接口本身每次实时拉取，不依赖该任务。
- 初始化：先请求站点配置（失败被吞掉），再请求看板（app.js:454-457）。
- 每次筛选变化、写操作成功后都会触发一次完整的跨站实时拉取（handler.go:64-93），耗时随站点和对象数增长。
- 竞态：看板请求没有序号或取消，先发后到的响应会覆盖后发的结果。只有「刷新」按钮在执行期间置灰；保存、加入、移出、静默按钮在请求期间不置灰，可重复提交。

## 7. 状态：加载中、空数据、错误（文案）、部分失败

- 加载中：`#msg` 显示「加载中…」（app.js:235）；卡片与表格保留旧内容；首次加载前卡片区为空，`#cnt` 为「—」。没有骨架屏。
- 空数据：表格「没有匹配的对象」（app.js:171）；卡片区「暂无站点，请先在「数据源设置」添加运营站点」（app.js:88）。
- 错误：`#msg` 显示红色错误文本（app.js:249-250），来源包括：
  - 502「没有可用站点，请先在「数据源设置」添加运营站点」（没有站点，或筛选的站点已不存在，handler.go:33-36）；
  - 503「userbalance 本地库或站点注册表不可用」（feature.go:103-105）；
  - 500 本地库错误原文（handler.go:39-57）；
  - 兜底「加载失败」，或非 JSON 响应时的浏览器解析错误文本。
  随后 app.js:251 会再抛一次错误，见第 10 节第 1 条。卡片与表格保持旧数据。
- 部分失败：单站采集失败时该站显示失败卡，其余站正常（app.js:77-87；handler.go:64-74）；单站对象数超上限时显示截断提示（app.js:74）。
- 站点配置在初始化时失败会被吞掉，卡片阈值行退化为「用户 未设 · 令牌 未设 · 临期 0 天」（app.js:58-61、455）。

## 8. 跳转与深链

- 无 query 深链，也没有钉钉告警链接指向本页（余额与临期告警文案不带链接，poll_job.go:150-158）。
- 入站：渠道健康总览卡片头「用户余额 →」链接到 `/f/userbalance/`（dashboard/ui/index.html:55）。
- 出站：页面内没有指向其他页面的链接；空态文案提到「数据源设置」，但不是链接。
- 其他接口消费者（React 化时不得改动接口）：
  - 渠道健康总览：`GET /f/userbalance/api/watches?station=…`（dashboard/ui/index.html:299）。
  - 渠道余额监控移动端「用户余额」分段：`GET /f/userbalance/api/watches`（monitor.html:463-498）。
  - 钉钉原生小程序：`GET /f/userbalance/api/overview`（dingtalk-miniapp/pages/balance/index.js:8，dingtalk-miniapp/pages/home/index.js:32）。

## 9. 依赖的外壳全局对象与语义

- `OpsTable.render(mount, {title, empty, sort:{key,dir}, columns, rows})`（shell-table.js:126-218）：列用到 `key`、`title`、`render`、`sortKey`、`titleAttr`、`className`、`mobile`。组件只渲染排序 DOM（`th.sortable[data-k]`、箭头、`sort-asc`/`sort-desc`），点击逻辑由页面在挂载点上做事件委托（app.js:105-115；shell-table.js:167-191）。窄屏按 `mobile` 分三层：`primary` 首列为标题、其余靠右作数值并带列名；`secondary` 进徽章行；缺省或 `fold` 进「详情」折叠区（shell-table.js:10-14、32-92）。跨 768px 断点自动用上次参数重渲染，不会调用 OpsPerm（shell-table.js:110-124）。
- `OpsUI.toast(text, {type})`：`type` 只认 `ok`、`err`，不传为中性样式，默认 2200ms（shell-nav.js:106-117）。本页成功提示都不传 type。
- `OpsUI.confirm(message)`：本页只用字符串形式，得到默认标题「请确认」、「确认」「取消」、红色危险样式；点遮罩被吞掉，ESC 视为取消，Enter 视为确认（shell-nav.js:119-172）。
- `OpsPerm.applyReadonly()`：无参数时作用于整个文档，feature id 取 `OPS_ACTIVE`（shell-nav.js:527-574）。
- `OpsClearable`：自动增强 `.ops-filter-bar` 内的文本输入框（shell-nav.js:191-253）。
- `window.OPS_ACTIVE = "userbalance"`：侧栏高亮、顶栏标题、权限、底部 tab「余额」高亮。
- 滚动锁：`.ops-modal-overlay` 在全站滚动锁选择器内，弹窗打开时 body 加 `ops-modal-open`（shell-nav.js:821-848）。筛选抽屉靠 `body.ub-filter-open`；嵌入 SPA 时外层同时观察这两个 class（mobile-frame.ts:14-18），并按可见区域重新定位筛选栏（shell.css:376-394）。
- 未使用：OpsSubview、OpsPortalSites、OpsUI.alert。

## 10. 已知怪癖或看起来像 bug 的行为（只记录，不修）

1. `load()` 的 catch 写 `$('#tbody').innerHTML`，但页面里没有 `#tbody`（表格由 OpsTable 渲染进 `#tableMount`），会在 catch 里再抛 TypeError（app.js:251）。后果：
   - 错误文本已写进 `#msg`，但表格保留旧数据；
   - 初始化时变成未处理的 Promise 拒绝；
   - 「刷新」时 toast 变成「刷新失败：」加浏览器 TypeError 文本；
   - 保存、加入、移出、静默成功后如果紧接着的看板请求失败，会先弹成功提示，再被「保存失败：…」「加入失败：…」「移出失败：…」或 TypeError 文本覆盖，尽管写操作已成功（app.js:296-299、345-348、372-374、387-389、424-426、441-443）。
2. 前端总是按排序键重排，覆盖了服务端「告警对象置顶」的顺序（handler.go:95-103；app.js:119-123）。
3. 状态「禁用」配合「仅令牌」永远为空，因为采集时已跳过禁用令牌；「已过期」「已耗尽」只存在于令牌，在默认「仅用户」下永远为空（collect.go:144-146、183-207；index.html:44-50）。
4. 汇总卡数字不随类型、名称、分组、状态、勾选框变化（handler.go:76-93）。
5. 汇总卡阈值行读的是站点配置接口的结果；该接口在初始化时失败时，已配置的阈值也显示「未设」（app.js:58-61、455）。
6. 「暂无站点…」空态基本不可达：没有站点时后端直接回 502，不会返回空列表（app.js:88；handler.go:33-36）。
7. `alert_acked` 是「任一告警类型已确认」。对象的余额告警已静默后又触发临期告警时，页面仍显示「已确认」，看不到新告警的 🔕 按钮（handler.go:147-159；app.js:160-165）。渠道余额监控页按单条告警判断，两页口径不同。
8. 窄屏上 `#msg` 在筛选抽屉内，抽屉收起时看不到「加载中…」与错误文本（index.html:57；legacy.css:1912-1922）。
9. 窄屏抽屉里点「×」或「清空」会收起抽屉，因为二者都点击 `#btn-query`，而它会调用 `closeFilter()`；改下拉和回车查询则不收起（app.js:263-271、282-288；shell-nav.js:214-215）。
10. 跨 768px 断点时 OpsTable 自动重渲染不会重新施加只读，行内写按钮对只读用户重新可点；服务端回 403 纯文本，toast 为「加入失败：」加 JSON 解析错误文本（shell-table.js:115-124；app.js:369）。
11. 弹窗回填的 `user_threshold_disp`、`token_threshold_disp`、`override_threshold_input` 是未取整的浮点数（quota 除以换算系数），非 USD 汇率下可能出现长小数（handler.go:169、277-278；upstream.go:235-241；app.js:320-321、399）。
12. 按剩余额度、生效阈值排序时比较的是 quota 原值。不同站换算系数不同时，跨站顺序与页面显示的金额顺序可能不一致（app.js:96-98）。
13. 行内与卡片按钮把 `station_id` 等值拼进单引号 JS 字符串的 `onclick` 属性，没有做 JS 转义；`esc()` 产生的 `&#39;` 会被 HTML 解析还原成引号，站点 id 含引号时按钮失效（app.js:65、83、154-158）。
14. `relTime` 与 `$$` 定义了但没有使用（app.js:7、25-32）。
15. 「移出监控」调用 `OpsUI.confirm(msg, {danger:true})`，第二个参数被忽略（confirm 只接收一个参数）；因为 danger 默认就是 true，表现仍是红色（app.js:433；shell-nav.js:121-129）。
16. 分组 datalist 只来自当前筛选结果，按某分组筛选后候选只剩该分组（app.js:255-261）。
17. 加入监控时 `object_name` 存的是展示名，用户可能是「username（display_name）」形式（app.js:366；collect.go:157-161）。
18. 站点下拉文本用 `station_name`，名称为空时选项是空白，不回落到 id（app.js:219）。汇总卡与失败卡的回落规则不一致（app.js:64、82）。
19. 多处在检查 `r.ok` 前先 `await r.json()`，非 JSON 响应（403 `forbidden`、会话失效后的登录页 HTML）会把浏览器的 JSON 解析错误文本直接显示给用户（app.js:211、238、341、369、420、437）。
20. 写操作成功后一律重新做全站实时拉取，站点多时每次操作都要等较久（app.js:345-346、372、387、424、441；handler.go:64-93）。
