# ops-site 日志降级：实时失败率判定 + 站点/渠道白名单 设计

- 日期：2026-07-13
- 模块：`ops-site/internal/feature/logdegrade`
- 类型：现有模块增量扩展（方案 A）
- 状态：设计已定稿，待用户复核 → 转实施计划

## 1. 背景与目标

现有 `logdegrade` 每 5 分钟拉一次主站错误日志（`GET /api/log/?type=5`）做规则评估，
命中则禁用渠道/告警。存在三个与"实时降级"诉求相悖的缺口：

1. **判定源非实时聚合**：只拉错误日志计数，拿不到"总请求数"，算不出失败率。
2. **作用范围粗**：规则只有单 `channel_id`（0=全渠道），无"站点"维度，无法"只对某站某些渠道自动化"。
3. **间隔固定 5 分钟**：对实时降级过长，失去意义。
4. **只降不升**：命中只禁用，无自动恢复，误杀需人工介入。

### 目标

- 新增实时判定口径 **失败率 + 错误码突发**，基于主站 `LogStat` 聚合（窗口内 total/failed/error_codes）。
- 规则绑定 **站点 + 渠道白名单**，`failure_rate` 强制白名单，杜绝整站自动降级。
- 扫描间隔 **全局可配**（默认 30s，重启生效）。
- 命中动作与 **自动恢复** 每规则可配（连续 N 窗口健康才恢复，防抖动）。
- 旧三类规则（consecutive_fail / window_fail_count / code_regex_window）**完全向后兼容**，不改行为。

## 2. 现状复用点（已验证）

- `upstream.Upstream` 接口已含 `LogStat(ctx, LogFilter)`，`LogFilter` 已有 `ChannelID/StartSec/EndSec`；
  按 (station, channel, window) 调一次即得 total/failed/error_codes。**无需改 upstream 接口。**
- `station.Registry` 已支持多站点（`All()`/`Get(id)`/`Default()`），`deps.Upstream(stationID)` 按站取客户端。
- 根级 `GET /api/stations` 已返回 `{id,name}` 列表（不泄露 SK），前端站点下拉直接复用。
- 现有 CRUD / 事件表 / 冷却去重 / dry-run / UI 骨架 / 迁移幂等执行器全部复用。

## 3. 数据模型

### 3.1 规则类型常量（新增一条）

```
TypeFailureRate = "failure_rate"  // 窗口内失败率≥阈值 且 样本量≥下限 且（错误码突发满足或未配）时命中
```

### 3.2 `degradation_rule` 新增列（三库兼容 ADD COLUMN ... DEFAULT，幂等）

| 列 | 类型 | 语义 |
|---|---|---|
| `station_id` | TEXT DEFAULT '' | 规则作用站点 id；空=默认站（旧规则兼容） |
| `channel_ids` | TEXT DEFAULT '' | 渠道白名单 CSV，如 `"12,15,20"`；failure_rate 必填，旧类型空=全渠道 |
| `min_samples` | INTEGER DEFAULT 0 | 最小样本量，窗口内 total < 此值不判定（防低流量误杀） |
| `fail_rate_bp` | INTEGER DEFAULT 0 | 失败率阈值，基点(万分比)整数存储，如 3000=30%（避免浮点存储） |
| `recover_enabled` | INTEGER DEFAULT 0 | 是否自动恢复（每规则开关） |
| `recover_windows` | INTEGER DEFAULT 2 | 连续 N 个窗口健康才恢复（防抖动） |

`Rule` 结构体对应加 6 字段；`channel_ids` 在 Go 端解析为 `[]int64`。

### 3.3 `degrade_event` 新增列

| 列 | 类型 | 语义 |
|---|---|---|
| `station_id` | TEXT DEFAULT '' | 命中事件所属站点，多站点审计必需 |
| `kind` | TEXT DEFAULT 'degrade' | `degrade`=降级触发；`recover`=自动恢复 |

冷却去重键升级为 `(rule_id, station_id, channel_id)`。

### 3.4 新增表 `degrade_state`（恢复状态机）

```sql
CREATE TABLE IF NOT EXISTS degrade_state (
  rule_id         INTEGER NOT NULL,
  station_id      TEXT    NOT NULL DEFAULT '',
  channel_id      INTEGER NOT NULL,
  state           TEXT    NOT NULL DEFAULT 'degraded',  -- degraded | recovering
  healthy_windows INTEGER NOT NULL DEFAULT 0,           -- 连续健康窗口计数
  degraded_at     INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL,
  PRIMARY KEY (rule_id, station_id, channel_id)
)
```

渠道被降级 → 插入/更新 `degraded`；每轮对表内渠道复查失败率，
健康则 `healthy_windows++`，达 `recover_windows` → EnableChannel + 写 `recover` 事件 + 删状态行；
期间再超阈值 → `healthy_windows` 归零。

## 4. 判定引擎

新增纯函数 `EvaluateFailureRate`，与现有三个 `Evaluate*` 平级。

### 4.1 输入快照

```go
// FailureRateSample 是一个站点+渠道在窗口内的聚合快照（源自 upstream.LogStat）。
type FailureRateSample struct {
    Total      int64
    Failed     int64
    ErrorCodes []upstream.LogStatErrCode // 错误码分布，供错误突发叠加
}
```

### 4.2 命中逻辑（AND 组合）

```
EvaluateFailureRate(rule, stationID, channelID, sample):
  1. sample.Total < rule.MinSamples          → nil（低流量不判定）
  2. sample.Total == 0                        → nil（防除零）
  3. rateBp = sample.Failed * 10000 / sample.Total
     条件A: rateBp >= rule.FailRateBp
  4. 错误突发（rule.StatusCodes 非空时）：
     matched = Σ count(error_codes 命中 StatusCodes)
     条件B: matched >= rule.WindowCount
  5. 命中 = A ∧ (StatusCodes 为空 ∨ B)
  → RuleHit{Threshold: FailRateBp, ActualValue: rateBp, ...}
```

错误码为空时退化为纯失败率判定。窗口口径复用现有 `WindowSec`，不引入新字段。

### 4.3 恢复判定

同一 sample 反向：`rateBp < FailRateBp` 且（突发条件不再满足）即"健康窗口"。
恢复不需独立函数，job 中比较后驱动 `degrade_state` 状态机。

## 5. 调度与恢复

### 5.1 间隔可配

`scanInterval` 由常量改为从配置读（env 默认 30s + localstore 可改），job 注册时读一次，**重启生效**，第一版不做热调。

### 5.2 `runOnce` 新流程

```
1. rules = ListEnabledRules()
2. 按 station_id 分组
3. for each station:
     up = deps.Upstream(stationID)
     for each rule:
       targets = 解析 channel_ids（failure_rate 必非空；旧类型空→ChannelList 全渠道）
       for each channelID in targets:
         failure_rate → LogStat(station,channel,window) → EvaluateFailureRate
         其余三类   → 沿用现有错误日志路径
         命中 → 冷却检查(rule,station,channel) → handleHit（写 event + 禁用/告警 + upsert degrade_state）
4. 恢复扫描：遍历 degrade_state
     复查当前窗口失败率
     健康 → healthy_windows++；达 recover_windows → EnableChannel + 写 recover 事件 + 删状态行
     不健康 → healthy_windows 归零
```

### 5.3 故障隔离

沿用现有：单站/单规则/单渠道失败仅 `logger.Warn` 跳过，不影响其余。

### 5.4 白名单强制

`failure_rate` 规则 **强制填渠道白名单**，为空则 `ValidateRule` 拒绝，杜绝整站自动降级；
旧三类保持 `channel_ids` 空=全渠道兼容。

## 6. UI 与 API

### 6.1 API 变更（向后兼容）

- `ruleReq` 增：`station_id`、`channel_ids`（前端数组 → 后端 CSV）、`min_samples`、
  `fail_rate_bp`（前端百分比 30 → ×100 存基点）、`recover_enabled`、`recover_windows`
- `ValidateRule` 增 `failure_rate` 分支：`window_sec>0`、`fail_rate_bp∈(0,10000]`、`min_samples>0`、`channel_ids` 非空
- `Explain`/dry-run：failure_rate 改调 `LogStat` 预览各白名单渠道当前窗口失败率 + 是否命中

### 6.2 UI（`ui/index.html` 单文件，沿用无框架风格）

- 表单顶部"规则类型"选择；选 failure_rate 时动态显示：站点下拉（`GET /api/stations`）、
  渠道多选白名单、失败率阈值(%)、最小样本量、窗口秒数、自动恢复开关 + 恢复窗口数
- 规则列表增：站点列、白名单渠道数
- 事件列表增：站点列、`kind` 徽标（降级红 / 恢复绿）

## 7. 测试（testify + 表驱动，遵循 AGENTS.md）

- `EvaluateFailureRate` 表驱动：低于样本量不命中 / 失败率边界(=阈值命中) / AND(率够码不够→不中) /
  错误码为空退化 / total=0 防除零
- 恢复状态机：连续 N 窗健康才恢复 / 中途抖动归零 / 恢复后删状态行
- 白名单强制校验：failure_rate 空白名单→拒绝
- CSV 白名单解析：`"12,15"`→`[12,15]`，空/脏数据兜底
- `runOnce` 集成：mock upstream 的 LogStat/ChannelList/Disable/Enable，
  验证多站点分组、命中禁用、冷却去重、自动恢复全链路
- 迁移幂等：新列重复 ADD COLUMN 容忍（沿用 migrations_test 模式）

## 8. 兼容性与风险

- **口径差异**：`LogStat.FailedCount`（主站口径）与 `type=5 错误日志` 口径可能不完全一致；
  第一版失败率以 LogStat total/failed 为准，错误突发用 LogStat.error_codes 分布。设计已明确采用 LogStat 单一口径，不混用。
- **主站压力**：每轮对每个白名单渠道调一次 LogStat；强制白名单 + 30s 默认间隔使调用量可控。
- **误杀防护**：min_samples 样本量闸门 + 自动恢复 + dry-run 预览三重兜底。
- **数据兼容**：全部 ADD COLUMN DEFAULT，SQLite/MySQL/PostgreSQL 三库兼容，旧库幂等。

## 9. 决策记录（用户澄清结论）

1. 判定口径：失败率 + 错误突发
2. 扫描间隔：可配置（全局配置 + 重启生效，默认 30s）
3. 作用范围：站点 + 渠道白名单
4. 动作与恢复：每规则可配
5. 恢复状态：新增 `degrade_state` 表
6. 失败率与错误突发组合：AND
7. failure_rate 白名单：强制必填
