# 分类统计页面优化与渠道质量深入分析 - 设计文档

> 日期：2026-03-23
> 状态：已批准

## 1. 背景与目标

排行统计页面（Ranking）当前存在以下不足：

1. **错误计数不准确**：将重试中间的失败也计入错误，导致错误数虚高。例如一个请求重试了 3 次才成功，会产生 2 条 Type=5 错误日志，但对用户而言这是一次成功请求。
2. **Token 展示不够细**：只显示总 Token，缺少输入/输出/缓存读取/缓存创建的细分。
3. **渠道质量缺乏深入分析**：无法区分"重试成功"、"重试失败"、"直接错误"，难以评估渠道真实质量。

### 目标

- 错误统计排除中间重试错误，只计入最终失败的请求
- 所有排行维度增加 Token 细分（折叠展示）
- 渠道排行增加错误细分指标（折叠展示）
- 增加资源保护机制，确保不影响正常业务

## 2. 技术方案

### 2.1 方案选型：CTE + LEFT JOIN（纯 SQL 聚合）

**选择理由**：

- 零侵入日志写入逻辑，无需修改 `processChannelError` 等核心代码
- 无需数据库迁移（不新增表字段）
- `request_id` 已有索引 `idx_logs_request_id`
- 性能实测优于基线查询（CTE 153ms vs 基线 209ms，37K 行全量扫描）
- 有 `GetRankingWithCache` 缓存层兜底

**放弃的方案**：

- ~~写入时标记字段~~：需改日志写入逻辑，历史数据无标记
- ~~EXISTS 子查询~~：性能差（2156ms），逐行执行

### 2.2 数据模型变更

`RankingItem` 结构体新增字段：

```go
type RankingItem struct {
    // ... 现有字段保持不变 ...

    // 错误细分（仅渠道排行返回非零值）
    RetrySuccessCount int64   `json:"retry_success_count"` // 重试成功：该渠道失败但最终其他渠道成功
    RetryFailedCount  int64   `json:"retry_failed_count"`  // 重试失败：该渠道失败且最终也失败
    DirectErrorCount  int64   `json:"direct_error_count"`  // 直接错误：未触发重试
}
```

**字段语义**：

| 字段 | 定义 | SQL 判定条件 |
|------|------|-------------|
| `error_count`（修改） | 最终失败数 = retry_failed + direct_error | `type=5 AND (request_id='' OR 同request_id无Type=2日志)` |
| `retry_success_count` | 渠道失败但请求最终成功 | `type=5 AND request_id<>'' AND 同request_id有Type=2日志` |
| `retry_failed_count` | 渠道失败且请求最终也失败 | `type=5 AND request_id<>'' AND 同request_id无Type=2日志` |
| `direct_error_count` | 无 request_id 的错误（未触发重试） | `type=5 AND request_id=''` |

**约束**：`error_count = retry_failed_count + direct_error_count`

### 2.3 SQL 变更

#### 所有维度通用（修正 error_count）

```sql
WITH success_requests AS (
  SELECT DISTINCT request_id
  FROM logs
  WHERE type = 2 AND request_id <> '' AND {timeFilter}
)
SELECT
  {scopeColumns},
  COALESCE(SUM(CASE WHEN type = 2 THEN quota ELSE 0 END), 0) AS quota,
  COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
  COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
  {cacheExpr} AS cache_tokens,
  {cacheCreationExpr} AS cache_creation_tokens,
  COUNT(*) AS request_count,
  -- error_count 只计入最终失败（排除重试成功的中间错误）
  COALESCE(SUM(CASE WHEN l.type = 5
    AND (l.request_id = '' OR sr.request_id IS NULL)
    THEN 1 ELSE 0 END), 0) AS error_count,
  COALESCE(AVG(use_time), 0) AS avg_use_time
FROM logs l
LEFT JOIN success_requests sr
  ON l.request_id = sr.request_id AND l.type = 5
WHERE l.type IN (2, 5) AND {timeFilter}
GROUP BY {groupBy}
ORDER BY quota DESC
LIMIT ?
```

#### 渠道维度额外字段

在渠道排行 SQL 中增加：

```sql
  -- 重试成功数
  COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
    AND sr.request_id IS NOT NULL
    THEN 1 ELSE 0 END), 0) AS retry_success_count,
  -- 重试失败数
  COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
    AND sr.request_id IS NULL
    THEN 1 ELSE 0 END), 0) AS retry_failed_count,
  -- 直接错误数
  COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id = ''
    THEN 1 ELSE 0 END), 0) AS direct_error_count,
```

### 2.4 资源保护机制

三层保护，所有参数通过环境变量配置：

| 环境变量 | 类型 | 默认值 | 说明 |
|---------|------|--------|------|
| `RANKING_QUERY_TIMEOUT` | int | `10` | 排行查询 SQL 超时（秒） |
| `RANKING_MAX_CONCURRENT` | int | `2` | 排行查询最大并发数 |
| `RANKING_MAX_ROWS` | int | `500000` | 超过此阈值时"全部"自动回退到近180天 |

#### 层1：SQL 语句超时

```go
// 在执行排行查询前设置语句级超时
if common.UsingPostgreSQL {
    LOG_DB.Exec(fmt.Sprintf("SET LOCAL statement_timeout = '%d'", timeout*1000))
} else if common.UsingMySQL {
    LOG_DB.Exec(fmt.Sprintf("SET SESSION MAX_EXECUTION_TIME = %d", timeout*1000))
}
// SQLite 已有内置超时
```

#### 层2：并发信号量

```go
var rankingSemaphore chan struct{} // 初始化容量为 RankingMaxConcurrent

func acquireRankingSemaphore() error {
    select {
    case rankingSemaphore <- struct{}{}:
        return nil
    default:
        return errors.New("ranking query is busy, please try again later")
    }
}
```

#### 层3：自动时间范围兜底

```go
if period == "all" {
    var count int64
    LOG_DB.Table("logs").Where("type IN (2, 5)").Count(&count)
    if count > int64(common.RankingMaxRows) {
        startTime = time.Now().AddDate(0, 0, -180).Unix()
        // 可选：在响应中标记 "data_capped": true
    }
}
```

### 2.5 前端交互

#### Token 细分折叠

所有排行维度，在"总 Token"列增加展开/折叠交互：

- **折叠态**（默认）：只显示"总 Token"列
- **展开态**：在总 Token 右侧展开 4 列：输入 Token、输出 Token、缓存读取、缓存创建
- 交互方式：列标题旁的 ▼/▲ 箭头按钮

#### 渠道错误细分折叠

仅渠道排行维度，在"错误次数"列增加展开/折叠交互：

- **折叠态**（默认）：只显示"错误次数"（=最终失败数）和"错误率"
- **展开态**：在错误次数右侧展开 3 列：重试成功、重试失败、直接错误
- 交互方式：同 Token 细分

## 3. 性能评估

基于生产数据（37K 行）的实测结果：

| 方案 | 全量查询耗时 | 今日查询耗时 |
|------|------------|------------|
| 基线（现有） | 209ms | - |
| CTE + LEFT JOIN | 153ms | 75ms |
| IN 子查询 | 179ms | - |
| EXISTS 子查询 | 2156ms（已排除） | - |

数据量增长预估（~25万/月）：

| 数据规模 | 场景 | 预估耗时 | 说明 |
|---------|------|---------|------|
| 20万（1月） | 全量 | ~400-800ms | 缓存后无感 |
| 60万（3月） | 全量 | ~1-2s | 缓存后无感 |
| 120万（半年） | 全量 | ~3-5s | 10s 超时内，有缓存 |
| 25万 | 近30天 | <1s | 索引扫描，不受总量影响 |

**关键保障**：`idx_created_at_type` 和 `idx_logs_request_id` 索引确保时间范围查询高效。

## 4. 变更范围

| 层级 | 文件 | 变更 |
|------|------|------|
| Model | `model/ranking.go` | RankingItem 新增字段、CTE SQL 重写、渠道额外聚合列、SQL 超时 |
| Model | `model/ranking_cache.go` | 缓存 key 适配 |
| Controller | `controller/ranking.go` | 并发信号量、行数检查兜底 |
| Common | `common/constants.go` | 新增 3 个环境变量常量 |
| Frontend | `web/src/pages/Ranking/index.jsx` | Token 折叠、错误折叠、error_count 语义更新 |

**不变更**：日志写入逻辑、数据库表结构、缓存机制、API 接口签名。

## 5. Phase 2 预留：日级预聚合（未来）

**触发条件**：logs 表超过 100 万行，或"全部"/"近90天"查询超时频率 > 10%。

**方案概要**：
- 新增 `ranking_daily` 聚合表，存储每日每维度的预计算结果
- 凌晨定时任务聚合前一天数据
- 查询时合并"预聚合历史 + 实时当天"

预计在上线后约 10-12 个月达到触发阈值（按当前增长速度）。
