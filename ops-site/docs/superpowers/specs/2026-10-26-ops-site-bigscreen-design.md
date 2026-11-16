# Design: ops-site 数据大屏（运营日常第一入口）

> 权威上游：`2026-06-15-ops-site-shell-design.md`（外壳架构）、`2026-10-25-ops-site-mobile-shell-p3-design.md`（移动端骨架与底部 tab）。
> 共享契约：`docs/superpowers/plans/_shared-contract.md`。冲突以本文正文为准（本文只新增，不改既有口径）。

## Problem Statement

底部 tab 的 `bigscreen` 位（`internal/shell/server/static/shell-nav.js:309`）目前 `href: null` + `soon: "数据大屏开发中"`，点一下只弹 toast。它占着移动端六个主导航位之一，却是唯一不可用的那个。

同时运营人员的真实工作流是散的：要知道「今天有没有出事」，得依次打开报错预警（未处理事件）、渠道健康（自动禁用数）、余额监控（上游欠费）、用户余额（令牌临期）、延迟预警（P95）五个页面，各自看一眼 KPI 卡再退出来。每个页面的数据都在，但没有一个地方回答「现在要不要管」。

更关键的缺口是**增速**。现有所有页面展示的都是截面值（当前未处理 N 条、今日新增 M 条），没有一处展示「这个数字涨得有多快」。一个从每 5 分钟 2 条涨到每 5 分钟 60 条的报错流，在报错预警页上只体现为「未处理事件 +3」，而真正该触发人工介入的信号是那条上升斜率。

## Demand Evidence

1. 用户原话：「把它作为一个运营人员日常工作的最重要的入口，它应该更关心当日的数据和信息」——定位是日常第一落点，不是补齐导航。
2. 用户原话：「比如每隔 5 分钟取一次报错日志的数量，如果增长过快就应该及时提醒，类似这样的趋势型数据」——明确要趋势与增速，不是又一个 KPI 卡页。
3. 现状反证：`mhome` 首页（`internal/feature/mhome/ui/index.html`）只渲染 `/api/nav` 的功能入口网格，零数据。运营打开手机第一眼看到的是一堆图标，不是任何业务状态。
4. 采集已就位但无人消费趋势：`errmon` poll job 每轮把业务站 type=5 日志落 `error_log(created_at)`；`dashboard` 的 `channel_snapshot_5min` 存着 5min 增量 `calls`/`errors` 且保留 14 天。两张表都足以算分钟级序列，但现有端点只暴露截面聚合（`/f/errmon/api/overview`）和天级趋势（`dashboard.trend_daily`），中间这段分钟级粒度从未被查询过。

## Status Quo

### 已有可直接复用的端点

| 端点 | 返回 | 覆盖大屏哪块 |
|---|---|---|
| `GET /f/errmon/api/overview` | `unhandled` / `today_new` / `aff_calls` / `aff_users` / `aff_tokens` | 告警带（报错） |
| `GET /f/dashboard/api/latest` | `health_snapshot` 全列 + `top_errors` | 告警带（自动禁用）、错误 Top5 |
| `GET /f/dashboard/api/kpi?range=today` | `calls`/`quota_usd`/`tokens`/`errors` + `prev` + `delta` + `success_rate` | 当日 KPI 四件套 |
| `GET /f/dashboard/api/rank?dim=` | 四维排行（channel/user/token/model） | 消耗 Top5 |
| `GET /f/dashboard/api/series` | 按天 `SeriesPoint` | 多日趋势底图 |
| `GET /f/latmon/api/overview` | `unhandled`/`today_new`/`hit_calls`/`max_lat_ms`/`users` | 告警带（延迟） |
| `GET /f/userbalance/api/overview` | 用户/令牌余额监控总览 | 告警带（余额）—— 需核对是否含临期计数 |
| `GET /f/datasource/api/monitor-sites` | 已登记监控站点 | 外站可达性 |
| `GET /f/datasource/api/upstream/targets/{id}/trend` | 单上游余额趋势 | 上游余额（需聚合版） |
| `GET /api/nav` | 权限过滤后的功能分组 | 卡片点击落点的权限判定 |

### 缺口（本设计要补的）

1. **错误日志分钟级序列**：`errmon` 无 trend 端点。`error_log` 有 `idx_error_log_ts(created_at)`，分桶 `GROUP BY created_at/300` 可直接查。
2. **增速判定**：无任何地方实现。
3. **logdegrade 今日概览**：有 `/api/events` 列表，无「今日降级/恢复各几条」的计数端点。
4. **上游余额剩余可用天数**：`ds_upstream_daily_consume` 与 `ds_upstream_targets` 都在，但没有「余额 ÷ 近 7 日均耗」的计算与端点。
5. **job 新鲜度**：`internal/shell/jobs/jobs.go` 的 `Scheduler` 只在失败时 `logger.Warn`，不记录任何「最后一次成功时间」，运行期无法查询。这是大屏最危险的缺口（见 Premises P3）。
6. **新增异常渠道**：`channel_daily` 有按天渠道计数，但没有「今日首次出现错误、昨日为 0」这个对比查询。

## Target User & Narrowest Wedge

运营人员，每天早上和白天间歇性地掏手机看一眼。**楔子**：让「今天要不要管、管什么」在打开后 3 秒内可判断，不需要点进任何子页。

## Constraints

- **铁律 4（分库）**：大屏要的数据散在 `errmon.db`/`dashboard.db`/`latmon.db`/`userbalance.db`/`datasource.db` 五个命名空间。大屏**不得**跨库直读。
- **铁律 2 / 铁律 10**：主站数据一律经 `Deps.Upstream(stationID)`；新增主站读操作先确认官方 REST，无则走 `SQLExec` 登记模板。
- **铁律 7**：不得依赖 relay 权限，不做主动探活。所有判定基于已落库的被动采集数据。
- **铁律 3**：周期任务一律走 `Feature.Jobs()`。
- **铁律 11 / 12**：禁原生弹窗，提示走 `OpsUI.toast`。
- **铁律 6**：站点寻址只认 `ds_operate_stations`，不硬编码。
- 零前端构建链：vanilla 内嵌 HTML/CSS/JS，图表不得引入外部库（`shell.css` 无图表基建，sparkline 用内联 SVG 手绘）。
- 移动端形态锚定既有变量：`--m-tabbar-h: 56px`、`--m-pad: 12px`（`shell.css:20,23`）。

## Premises

- **P1 — 大屏是聚合视图，不是新数据源。** 任何大屏要的数字，其口径的唯一真源必须是产出它的那个 feature。大屏自建采集会与 errmon 的 poll 重复拉同一批日志、多耗一倍 station SK 配额，且两套口径必然随时间漂移。
- **P2 — 增速判定必须抗低基数。** 单纯「本桶 ÷ 上桶 ≥ 2」在低基数下疯狂误报：1 条 → 3 条即 300%。必须三条件合取（见下文算法）。
- **P3 — 「一片绿」必须可区分健康与采集停摆。** 若 errmon poll job 挂了，`error_log` 不再新增，大屏会显示「近 6h 错误 0 条、无告警」——这是最危险的失效模式，比不做大屏更糟。故 job 新鲜度行是 P0 必需项，不是锦上添花。
- **P4 — 双形态共用一套数据，分两套布局。** 手机竖屏（≤768px）单列滚动；墙面大屏（≥1280px）九宫格无滚动 + 分页轮播。数据获取逻辑同一份，只有布局与刷新节奏不同。
- **P5 — 增速告警只改像素。** 用户已明确：触发后仅页面高亮 + 角标，不推钉钉。errmon 的 `alert_state`、latmon 的 `lat_alert_state`、userbalance 的 `ub_alert_state` 已各自持有收敛状态机，大屏再开一条推送通道会让同一故障产出两条口径不同的通知。

## Approaches Considered

### Approach A: bigscreen 无状态聚合 + 缺口端点补回各 feature（选中）

新建 `internal/feature/bigscreen`，`Jobs()` 与 `Migrations()` 均返回 `nil`（与 `mhome` 同构）。前端并发 fetch 各 feature 端点，缺的端点补到**对应 feature 自己身上**，各查各库。增速判定放 `errmon`（数据在它库里）。

- 不违反铁律 4：没有跨库读。
- 口径单一：错误趋势的定义只存在于 errmon 一处。
- 代价：前端要并发 7-9 个请求，需要逐块降级（任一块失败只显示该块错误态，不白屏）。

### Approach B: bigscreen 自持库 + 自己的 job 拉主站（否决）

大屏自己起 job 拉日志、自己算趋势、自己落库。

否决：直接违反 P1。重复采集翻倍 SK 调用；errmon 改合并规则时大屏口径不跟，两个页面对同一故障给出不同数字，排查时先要排查「哪个页面是对的」。

### Approach C: 外壳新增跨库聚合层（否决）

在 `internal/shell` 加一个能打开全部命名空间库的 aggregator。

否决：违反铁律 4 的精神（命名空间分库就是为了让 feature 互不可见），且把 bigscreen 的需求变成横切改动——铁律红线第 3 问「改外壳要有充分理由」，这里没有：Approach A 能解。

### Approach D: 复用 dashboard feature 扩一个 /bigscreen 页（否决）

否决：dashboard 的库与 job 服务于渠道健康快照，塞进大屏聚合会让它同时承担两个不相干职责；且 dashboard 只连默认站上游，而大屏的报错块要跨业务站。

## Recommended Approach

Approach A。落点与路由：

```
internal/feature/bigscreen/          # 无状态，Jobs()=nil，Migrations()=nil
  feature.go                         # ID()="bigscreen"，挂 / 与 /tv
  ui/index.html                      # 手机竖屏单列
  ui/tv.html                         # 墙面大屏九宫格轮播
```

`shell-nav.js:309` 的 tab 项改为 `{ key: "bigscreen", label: "大屏", icon: "🖥", href: "/f/bigscreen/", activeFor: ["bigscreen"] }`，删掉 `soon`。

### 需新增的端点（各归其 feature）

| 端点 | 归属 | 实现要点 |
|---|---|---|
| `GET /f/errmon/api/trend?bucket=300&hours=6&station=` | errmon | 对 `error_log` 按 `created_at/bucket` 分桶计数，返回序列 + 增速判定结果 |
| `GET /f/errmon/api/event-rate?bucket=900&hours=6` | errmon | 对 `error_event.created_at` 分桶，区分「单故障刷量」与「多个新故障」 |
| `GET /f/logdegrade/api/overview` | logdegrade | 今日 `degrade_event` 按 `kind` 计数（degrade / recover） |
| `GET /f/latmon/api/trend?bucket=300&hours=6` | latmon | 对 `lat_sample` 分桶算 P95 与超标占比 |
| `GET /f/datasource/api/upstream/runway` | datasource | 余额 ÷ 近 7 日均耗 → 剩余可用天数，按天数升序 |
| `GET /f/dashboard/api/today-curve?bucket=3600` | dashboard | 今日 vs 昨日同时点的小时级叠加曲线 |
| `GET /f/dashboard/api/new-bad-channels` | dashboard | 今日有错误、昨日为 0 的渠道（查 `channel_daily`） |
| `GET /api/jobs/health` | **外壳** | job 最后成功/失败时刻 — 唯一横切改动，理由见 P3 |

`/api/jobs/health` 必须在外壳：job 注册表只有 `Scheduler` 持有，任何 feature 都看不到别的 feature 的 job。实现为 `Scheduler` 内存维护 `map[name]{lastOK, lastErr, lastErrMsg}`（`sync.RWMutex` 护），`run()` 里每轮更新。进程重启归零是可接受的——大屏关心的是「最近一轮跑没跑」，不是历史。

### 增速判定算法（归 errmon，三条件合取）

```
触发 = 绝对量门槛 AND 环比倍率 AND 偏离基线

绝对量：本桶 count >= floor               (默认 20，低于此一律不报)
环比：  本桶 count >= ratio × 前一桶      (默认 2.0)
基线：  本桶 count >= baseline_mult × median(过去 7 天同时段同桶)   (默认 3.0)
```

第三条是关键：它让「每天早九点都涨」不再报警，只有真异常才穿透。`error_log` 的保留期需 ≥ 7 天才能算基线（现状无 prune job，天然满足；若将来加清理需保 ≥ 8 天）。基线样本不足 3 个时该条自动放过（退化为前两条），并在响应里标 `baseline: "insufficient"` 让前端角标显示为「观察」而非「告警」。

三个阈值作为 errmon 侧常量 + env 覆盖（与 `pollIntervalFromEnv()` 同范式），不新建配置表——用户选了「仅页面高亮」，没有配置页需求。

### 展示形态

- **趋势一律 sparkline + 当前桶色块**，不是数字跳动。手机上一条 20px 高的内联 SVG 折线比「+320%」更能区分「尖峰」与「持续爬升」。
- 告警角标三档：`ok`（无）/ `watch`（黄，基线样本不足或仅环比触发）/ `alert`（红，三条件全中）。
- 每块独立降级：fetch 失败只在该卡显示「加载失败 · 重试」，不影响其余块。

### 七块内容与布局

| # | 块 | 手机（单列顺序） | 墙面（九宫格位） |
|---|---|---|---|
| 1 | 告警待办带 | 第 1 屏，7 个数字紧排 | 左上 2×1，字号放大 |
| 2 | 错误 5min 增速 | 第 2 屏首位，sparkline + 角标 | 顶部通栏 3×1 |
| 3 | 错误率 / 新事件速率 | 第 2 屏 | 中左 |
| 4 | P95 延迟趋势 | 第 2 屏 | 中中 |
| 5 | 当日 KPI 四件套 + 成功率 | 第 3 屏 | 右上 |
| 6 | 消耗/错误 Top5 + 新增异常渠道 | 第 3 屏 | 右下，轮播三页 |
| 7 | 上游余额 runway + job 新鲜度 | 末屏（runway 升序前 5） | 底部通栏 |

墙面形态刷新 60s、无人值守自动轮播第 6 块；手机形态刷新 5min（对齐 errmon poll 周期）+ 下拉手动刷新，`visibilitychange` 回前台立即刷一次。

## Open Questions

1. `GET /f/userbalance/api/overview` 的现有返回是否已含「令牌临期条数」？若无，需在该 feature 内补一列而非在大屏算。实现前先读 `internal/feature/userbalance/handler.go` 确认。
2. 墙面大屏的访问路径：`/f/bigscreen/tv` 直敲，还是手机页加一个「投屏」按钮跳转？倾向前者（墙面机器配置一次固定 URL，不需要入口）。
3. errmon 的 `station` 维度：大屏默认聚合全部业务站，还是跟随 station 下拉？倾向默认全站聚合（D3 规定页面顶部下拉只切目标不跨站合并，但大屏的价值恰在跨站总览——这是一处需要确认的张力）。

## Success Criteria

1. 底部 tab「大屏」可点击进入，不再弹 toast。
2. 打开后 3 秒内，未处理报错、自动禁用渠道、余额告警三个数字全部可见，无需滚动。
3. 构造一段「错误量从每 5min 2 条涨到 60 条」的数据，大屏在下一轮刷新内显示红色角标；构造「每天同时段都涨到 60 条」的历史基线，同样数据只显示黄色「观察」。
4. 停掉 errmon poll job（或构造 `lastOK` 超期），大屏 job 新鲜度行变红，且错误块显示「数据可能不新鲜」而非「0 条」。
5. 任一后端块 500，其余六块正常渲染。
6. 390px 宽与 1920px 宽各自无横向滚动、无元素重叠。

## Dependencies

- 既有端点：errmon / latmon / dashboard / userbalance / datasource / logdegrade overview 系列。
- 既有表：`error_log`、`error_event`、`channel_snapshot_5min`、`channel_daily`、`lat_sample`、`degrade_event`、`ds_upstream_daily_consume`、`ds_upstream_targets`。
- 新 SQL 模板：`dashboard.today_curve`（小时级今日/昨日叠加）需按契约 §6 登记到主站 `sql_template`，入参用 `from_sec`/`to_sec`（契约 §9 时间戳口径：秒级，禁用 `UnixMilli`）。
- 外壳改动两处：`Scheduler` 加 job 健康表 + `GET /api/jobs/health`；`shell-nav.js` tab 项解锁。
