# 日志页统计三卡改造 · 设计文档

日期：2026-07-10
范围：`web/classic` 日志页顶部统计区 + 后端 `Stat` 聚合

## 1. 目标

在日志页顶部现有 Tag 行（消耗额度/RPM/TPM/用时/首字）**保留不变**的基础上，
新增一个「详细统计」折叠区，展开后显示三张卡片：

1. **访问次数**：总数 + 成功/失败/未知占比 + 错误码分布
2. **耗时**：平均/最小/最大 + P50/P95/P99（秒）
3. **首字**：平均/最小/最大 + P50/P95/P99（毫秒，展示转秒）

## 2. 交互

- Tag 行常驻显示；行尾「详细统计 ▼」按钮。
- 三卡**默认收起**，点击展开为「收起详细 ▲」。**不持久化**（刷新回到收起）。
- 三卡使用流式自适应栅格 `repeat(auto-fit, minmax(240px,1fr))`，窄屏自动堆叠。
- 紧凑视觉：卡片 padding 13/15px，主数字约 22px。

原型：`docs/superpowers/prototypes/log-stat-cards.html`

## 3. 后端改动（model/log.go）

### 3.1 Stat 结构扩展

保留现有字段（quota/rpm/tpm/use_time_*/frt_*，Tag 行仍用）。新增：

```go
Total        int             `json:"total"`
SuccessCount int             `json:"success_count"`
FailedCount  int             `json:"failed_count"`
UnknownCount int             `json:"unknown_count"`
ErrorCodes   []ErrorCodeStat `json:"error_codes"`
UseTimeP50   float64         `json:"use_time_p50"`
UseTimeP95   float64         `json:"use_time_p95"`
UseTimeP99   float64         `json:"use_time_p99"`
FrtP50       float64         `json:"frt_p50"`
FrtP95       float64         `json:"frt_p95"`
FrtP99       float64         `json:"frt_p99"`

type ErrorCodeStat struct {
    Code  int `json:"code"`
    Count int `json:"count"`
}
```

### 3.2 判定规则

- **访问计数全量合算，脱钩 type 下拉**：新增计数查询不套用 `logType` 的 type 过滤，
  也不套用 streamStatus 过滤；但保留 time/user/model/channel/group 等其他筛选。
- 成功 = `type = 2`；失败 = `type = 5`；未知 = 其他所有 type。
- `Total = Success + Failed + Unknown`（= 筛选范围内全部行）。
- 三库通用计数：`COALESCE(SUM(CASE WHEN type=2 THEN 1 ELSE 0 END),0)` 等。

### 3.3 错误码分布

- 仅 `type = 5`，按 `other.status_code` 分组计数、降序，取前 5。
- status_code 提取沿用 buildFrtExprs 的方言分支（PG/MySQL/SQLite）。
- 应用与计数相同的筛选（脱钩 type，因固定 type=5）。

### 3.4 百分位（PG-only，显式偏离）

- **偏离声明**：CLAUDE.md Rule 2 要求 SQLite/MySQL/PG 三库通用。
  本次经用户确认生产仅用 PostgreSQL，百分位改用 PG 原生
  `percentile_cont(p) WITHIN GROUP (ORDER BY col)`。
- **非 PG 降级 guard**：`!common.UsingPostgreSQL` 时跳过百分位查询，
  P50/P95/P99 返回 0，前端显示占位符 `--`，不崩。
- 耗时百分位口径：与 Tag 行 use_time 一致（同一 type 过滤后的总体）。
- 首字百分位口径：`is_stream = true` 且 other.frt 存在（同现有 frt 统计）。

## 4. 前端改动（web/classic）

### 4.1 UsageLogsActions.jsx

- 保留现有 5 个 Tag（含 skeleton 逻辑）。
- Tag 行尾新增「详细统计」按钮（Semi Button，size small，text/light 类型）。
- 新增 `useState(false)` 控制展开；展开渲染三卡区（Semi Card + 自适应栅格）。
- 卡片1 访问次数：主数字 total；占比条（成功绿/失败红/未知灰）；
  三行图例（数值 + 百分比）；错误码分布小标签（前5，红/橙）。
- 卡片2/3 耗时/首字：主数字平均（复用 fmtSec/fmtFrt）；副行 min/max；
  底部 P50/P95/P99 三格。百分位为 0 且非 PG 时显示 `--`。
- 除数为 0 保护：total=0 时占比显示 0%，不渲染 NaN。

### 4.2 i18n

新增 key（中文源串）写入全部 7 个 locale：
`zh-CN, zh-TW, zh, en, fr, ja, ru, vi`（实际 locales 目录为准）。
新 key：详细统计、收起详细、访问次数、成功、失败、未知、错误码分布、总计 等。

## 5. 测试

新增 `model/log_stat_cards_test.go`：
- 计数分桶（type 2/5/其他 → 成功/失败/未知，含 Total 累加）。
- 错误码分布聚合与降序、取前 5。
- PG 百分位表达式构造；非 PG 降级返 0。
- 沿用现有 log 测试的 DB 初始化方式。

## 6. 不改动

- 不新增 API 端点（复用 /api/log/stat、/api/log/self/stat）。
- 不改日志列表查询、导出、列定义。
- 不动 web/default（无此组件）。
- Tag 行数据口径不变（仍受 type 过滤影响，与卡片1 全量口径可能不同，属预期）。
