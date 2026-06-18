# 渠道质量中心（Channel Quality Center）设计文档

- 日期：2026-06-18
- 模块：ops-site
- 路线：C（新建聚合 feature `chquality`，对现有 dashboard / logdegrade 做合理增强，不破坏现有页面）
- 状态：设计已确认，待落实施计划

## 1. 背景与问题

ops-site 当前与"渠道错误日志"相关的能力分散在四个独立、侧栏平铺的 feature 中：

| feature | 路由 | 现状能力 | 局限 |
|---|---|---|---|
| 渠道管理 `channel` | `/f/channel` | 渠道列表 + 当前窗口错误**计数**（1/3/12/24h）+ 手动禁用/启用 | 只有计数，无错误率、无趋势 |
| 渠道健康总览 `dashboard` | `/f/dashboard` | KPI + 成功率 + 多维排行（含按渠道）+ 趋势，5min 聚合快照 | 有率但与处置动作无联动；快照为全站+Top20 错误，非每渠道时序 |
| 日志降级 `logdegrade` | `/f/logdegrade` | 规则 CRUD（连续失败/窗口失败数）+ 后台 5min job 自动禁用/告警/审计事件 | "规则设置"页，看不到错误日志本身；规则只看频次，不看错误码/信息 |
| 告警测试 `alert` | `/f/alert` | 钉钉 webhook 预览/发送 | 纯工具页 |

**核心矛盾**：同一份"错误日志"被切成三块散落在三个页面——计数在渠道管理、率/排行在健康总览、自动处置规则与事件在日志降级。缺一个"以渠道为中心、错误率驱动品质评判 + 自动处置"的统一视角，且**原始错误日志本身没有地方查看**。

## 2. 目标

1. 新建「渠道质量中心」聚合页：以**当天错误率**为核心评判渠道品质，支持近几天趋势与**自定义时间区间**，可钻取查看**原始错误日志**。
2. 错误率口径：`errors / (calls + errors)`，当天为主、保留多天趋势。成功调用**只取聚合计数，不拉明细**（避免通讯量过大）。
3. 数据采集复用 dashboard 的 5min job，本地双层快照存储，**本地优先查询、超出保留期回源主站**。
4. 增强 logdegrade 规则引擎：从"纯频次"升级到**错误码精确匹配 + 错误信息正则 + 窗口内累计次数**，动作支持禁用/仅通知/禁用+通知。规则配置保留独立页。
5. 消费/quota 分析**不在本次范围**，另案处理。

### 非目标（YAGNI）

- 不做消费/计费维度分析（dashboard / report 已覆盖，且属独立命题）。
- 不做分钟级精确趋势（ops-site 定位为信息聚合 + 多维分析，趋势最细到"天"）。
- 不把渠道管理/健康总览强行合并进新页（C 路线：新建聚合页 + 联动钻取，老页保留）。
- 不在本地与远程之间做跨界数据拼接（跨界整段回源）。

## 3. 整体架构（四层）

```
采集层  dashboard 5min job（扩展）→ 按渠道拉 calls+errors 计数
        ├── channel_snapshot_5min（每渠道×5min，留 14 天）
        └── 天级滚动 job（每天）→ channel_daily（每渠道×天，留 180 天，可配置）

查询层  统一区间解析 + 数据源选择
        区间完全在本地保留期内 → 读本地（daily / 5min）
        超出保留期或跨界        → 整段回源主站实时查（不拼接）
        错误率 = errors / (calls + errors)

展示层  新 feature chquality（/f/chquality）
        ├── 渠道质量排行（按区间错误率降序）
        └── 钻取面板：原始错误日志（实时查主站）/ 按天趋势 / 命中降级事件 /「去配规则」跳转

处置层  logdegrade 规则引擎增强（独立页保留）
        规则模型 += 错误码精确匹配 + content 正则 + 窗口累计 N 次 + 动作 + 优先级
        错误日志查询模板扩展：补取 other.status_code + content（Go 端解析 JSON）
```

## 4. 数据采集层（对 dashboard 的增强）

### 4.1 主站查询模板

需要一个"按渠道聚合 calls + errors 计数"的模板（成功调用只取计数，不拉明细）。实施时先确认主站是否已有等价模板（如 `dashboard.rank_by_channel` 补 calls 字段）；若无，需主站新增，暂命名 `dashboard.channel_calls_errors`，入参 `from_sec / to_sec`，出参按 `channel_id` 分组的 `calls, errors`。

### 4.2 本地表（新增两张，dashboard 命名空间）

```
channel_snapshot_5min(ts INTEGER, channel_id INTEGER, calls INTEGER, errors INTEGER)
  - 每渠道每 5min 一行
  - 保留 14 天（可配置 OPS_CHQUALITY_SNAPSHOT_5MIN_DAYS，默认 14）
  - 索引：(channel_id, ts) / (ts)

channel_daily(day INTEGER, channel_id INTEGER, calls INTEGER, errors INTEGER)
  - 每渠道每天一行（day 为当天 0 点秒级时间戳，UTC 或本地时区需与主站对齐）
  - 保留 180 天（可配置 OPS_CHQUALITY_DAILY_DAYS，默认 180）
  - 索引：(channel_id, day) / (day)
```

字段只存 `calls + errors`，**不带 quota/tokens**（消费分析另案）。现有 `health_snapshot`（全站 + Top20 错误）保留不动，新表为增量。

> 跨库兼容（CLAUDE.md Rule 2）：全部 TEXT/INTEGER，GORM 或参数化 SQL，无 DB 特定类型/函数。

### 4.3 采集任务

- **5min 聚合 job（扩展现有 dashboard.aggregate）**：每轮额外调用 4.1 模板，按渠道写入 `channel_snapshot_5min`。失败隔离：该步失败不影响现有 health_snapshot 聚合。
- **天级滚动 job（新增，每天跑一次）**：把前一天的 5min 行 `GROUP BY channel_id` 汇总为日行写入 `channel_daily`；并清理超保留期数据（5min 表 >14 天、daily 表 >180 天）。
- 保留期均做成可配置；天表极小（180 天 × N 渠道，约几 MB），即便渠道数较多也无压力。

## 5. 查询层（本地优先 + 回源兜底）

统一入口：`func QueryChannelRates(ctx, station, from, to int64) ([]ChannelRate, source string, err error)`

数据源选择逻辑：

```
保留下界 = now - dailyRetainSec（默认 180 天）
if from >= 保留下界:               // 完全落在本地保留期内
    if 区间需细粒度且 from >= now-14天:  读 channel_snapshot_5min（聚合到展示粒度）
    else:                                读 channel_daily
    source = "local"
else:                              // 超出保留期或跨界（一部分早于下界）
    回源主站 4.1 模板实时查（同样只取计数，不拉明细）
    source = "remote"
```

- 错误率 = `errors / (calls + errors)`；分母为 0 时错误率记为 0 并标注"无调用"。
- 趋势粒度：最细到"天"（不做分钟级）。展示层趋势曲线按天取点。
- `source` 字段返回给前端，用于标注"数据来自本地快照 / 主站实时"。

## 6. 展示层（新 feature `chquality`）

新建 feature，实现 `shell.Feature`，挂 `/f/chquality/`，侧栏新增入口「渠道质量中心」。消费报表作为平级独立入口（本次不实现，仅信息架构占位）。

### 6.1 页面结构

- **顶栏过滤**：时间区间（今天 / 7天 / 30天 / 自定义起止），默认"今天"；站点切换。
- **KPI 卡**：平均错误率、高风险渠道数、今日自动禁用数、健康渠道数。
- **左主区 · 渠道质量排行表**（按区间错误率降序）：
  - 列：渠道（#id 名称 类型）、错误率（红/黄/绿色阶）、调用数、错误数、近 7 天趋势迷你图（按天）、当前状态（启用/手动禁用/自动禁用）、"曾被自动处置"标记。
  - 点击行 → 右侧钻取面板。
- **右钻取面板**（选中渠道）：
  - 原始错误日志列表（时间、状态码、错误信息、模型）——**实时查主站**（点开才查，量可控）。补齐"错误日志没地方看"。
  - 该渠道按天错误率趋势。
  - 命中的降级事件（读 logdegrade 本地 event 表）。
  -「去配规则」按钮 → 跳转 logdegrade 页（带该渠道上下文）。

### 6.2 API 端点

```
GET /f/chquality/api/rank?station=&range=today|7d|30d|custom&from=&to=   → 渠道质量排行 + source 标注
GET /f/chquality/api/kpi?station=&range=&from=&to=                       → KPI 概览
GET /f/chquality/api/channel/{id}/logs?station=&n=                       → 该渠道原始错误日志（实时查主站）
GET /f/chquality/api/channel/{id}/trend?station=&from=&to=               → 该渠道按天错误率趋势
GET /f/chquality/api/channel/{id}/events?station=                        → 该渠道命中的降级事件（读 logdegrade）
```

> 跨 feature 读 logdegrade event：通过共享 LocalDB 命名空间或 logdegrade 暴露只读查询函数，避免直接耦合内部结构。实施时确认 shell.Deps 是否支持跨 feature 取库。

## 7. 处置层（logdegrade 规则引擎增强）

### 7.1 主站现状（调研结论，作参考）

主站自动禁用为**实时拦截式**（relay 链路单次失败即判定）：状态码落区间（默认仅 401）或 content 命中全局关键词（AC 自动机子串匹配，7 个硬编码英文词）即禁用，**无频次概念、不分渠道、子串非正则**。本设计的"窗口累计 + 错误码 + 正则 + 分动作"正是对其不足的补充，运行在 ops-site 周期 job 中，与主站实时拦截互补、不冲突。

### 7.2 错误日志数据可用性（关键前提，已确认）

主站 `RecordErrorLog` 写入时，`other` JSON 已结构化存储：`other.status_code`（HTTP 状态码，即 429/503）、`other.error_code`、`other.error_type`；`content` 为脱敏后错误文本（供正则匹配，如"欠费""无可用渠道"）。

logdegrade 现有错误日志查询模板仅取 `id/created_at/channel_id/model_name`，需**扩展为也取 `content` 与 `other`**，由 ops-site Go 端解析 JSON 取 `status_code`（DB 端零 JSON 函数，三库通吃，符合 Rule 2）。

### 7.3 规则模型（在现有 Rule 上扩展）

```
新增字段：
  status_codes  []int / 范围串   // 错误码精确匹配集合，如 [429] 或 500-599；空=不限码
  message_regex string           // 对 content 做 RE2 正则匹配；空=不限信息
  priority      int              // 多规则排序，小=先；先命中先执行
保留/复用：
  window_sec + threshold         // 窗口内累计 N 次（非严格连续，已确认）
  action: disable / alert / disable+notify   // 补"仅通知"(alert)
  channel_id                     // 0=全部，>0=指定渠道
```

兼容策略：保留现有 `consecutive_fail` / `window_fail_count` 旧规则类型继续工作；新增"码+正则"为增强类型，不强制迁移现有规则。

### 7.4 评估逻辑改动（degrade_job.go）

1. 拉错误日志时按扩展模板取回 `content` + `other`，Go 端解析出 `status_code`。
2. 对每条错误日志：先按 `status_codes` 精确过滤 → 再按 `message_regex` 匹配 `content` → 窗口内累计达 `threshold` → 命中。
3. 命中处置沿用现有 audit-first：先写 event，再按 action 禁用/告警，命中后 30min 冷却去重。
4. 正则用 Go 标准库 `regexp`（RE2）。**规则保存时校验正则可编译，失败拒绝保存。**

### 7.5 规则配置页（logdegrade UI 增强）

- 规则列表：优先级、错误码、信息正则、触发条件、动作、作用渠道、启用开关。
- 编辑表单：名称、优先级、作用渠道、错误码（`429,503` 或 `500-599`）、信息正则（实时编译校验）、统计窗口、累计阈值、动作三选一（禁用+通知/仅禁用/仅通知）、自然语言"规则预览"。

## 8. 错误处理与降级

- 采集 job：单渠道/单步失败隔离，不影响 health_snapshot 现有聚合。
- 查询层：本地查询失败可降级回源；回源失败返回明确错误码（沿用 dashboard `no_upstream` / `upstream_error` 约定）。
- 钻取错误日志：实时查主站失败时面板局部降级提示，不阻塞排行表。
- 规则评估 job：沿用现有 per-rule / per-channel 故障隔离。

## 9. 测试策略

- 查询层数据源选择：纯函数单测覆盖"完全本地 / 超期 / 跨界"三种区间分支。
- 错误率计算：分母为 0、calls/errors 边界。
- 天级滚动汇总：5min 行 → 日行聚合正确性、保留期清理边界。
- 规则评估：错误码精确匹配、正则匹配 content、窗口累计阈值、优先级先命中先执行、正则编译校验拒绝非法规则。
- 跨库兼容：SQLite/MySQL/PG 三库迁移与查询。

## 10. 实施顺序（建议）

1. dashboard 采集扩展 + 两张本地表 + 天级滚动 job（数据底座先行）。
2. 查询层（本地优先 + 回源），含单测。
3. chquality feature：排行 + KPI + 钻取面板。
4. logdegrade 规则模型 + 评估逻辑增强 + 错误日志模板扩展。
5. logdegrade 规则配置 UI 增强。
6. 联动：chquality「去配规则」跳转 + 读 event。

## 11. 待实施时确认的开放项

- 主站是否已有"按渠道 calls+errors 计数"模板，或需新增 `dashboard.channel_calls_errors`。
- `channel_daily.day` 的时区基准需与主站 logs.created_at 对齐（避免跨天错位）。
- shell.Deps 是否支持 chquality 跨 feature 只读访问 logdegrade event 表，或改由 logdegrade 暴露查询函数。
