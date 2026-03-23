# 排行统计页面优化：Token 细分 & 渠道质量深入分析

## 需求概述

1. **排除过程错误**：各排行页面的错误统计应排除自动重试过程中的中间错误（即最终 fallback 成功的请求，中间失败不应计入错误）
2. **Token 细分展示**：所有排行 tab 的「总Token」后增加：输入Token / 输出Token / 缓存读取 / 缓存创建
3. **渠道错误深入统计**：渠道排行增加：重试成功数、重试失败数、直接错误数、最终错误数，以评估渠道质量

## 约束

- **纯 SQL 实现**：不修改现有日志写入代码（`RecordErrorLog`、`RecordConsumeLog`）
- **三数据库兼容**：SQLite / MySQL / PostgreSQL
- **利用现有索引**：`request_id` 已有索引 `idx_logs_request_id`

## 核心设计

### 错误分类逻辑

基于 `request_id` 关联判断：

- 同一 `request_id` 下 **既有 type=5 又有 type=2** → type=5 记录为「过程错误」（重试后最终成功）
- 同一 `request_id` 下 **仅有 type=5** 且有多条 → 「重试失败」
- 同一 `request_id` 下 **仅有 1 条 type=5** → 「直接错误」

四个统计指标：

| 指标 | 含义 | 计算 |
|------|------|------|
| `retry_success_count` | 重试成功数 | 该渠道 type=5 记录中，request_id 有对应 type=2 的数量 |
| `retry_fail_count` | 重试失败数 | 该渠道 type=5 记录中，request_id 无 type=2 且同 request_id 有多条 type=5 |
| `direct_error_count` | 直接错误数 | 该渠道 type=5 记录中，request_id 无 type=2 且同 request_id 仅 1 条 type=5 |
| `final_error_count` | 最终错误数 | retry_fail_count + direct_error_count |

### error_count 修正策略

- **渠道排行 tab**：error_count 修正为 `final_error_count`（排除过程错误）
- **其他 tab**（用户/令牌/分组/模型）：保持现有计算方式不变

## 后端变更

### 1. RankingItem 结构体（model/ranking.go）

新增字段：

```go
RetrySuccessCount int64   `json:"retry_success_count"`
RetryFailCount    int64   `json:"retry_fail_count"`
DirectErrorCount  int64   `json:"direct_error_count"`
RetryErrorCount   int64   `json:"retry_error_count"`   // = RetrySuccessCount + RetryFailCount
FinalErrorCount   int64   `json:"final_error_count"`   // = RetryFailCount + DirectErrorCount
```

### 2. 渠道错误细分查询（model/ranking.go）

新增 `getChannelRetryStats()` 函数，两阶段查询：

**阶段 1**：找出时间范围内所有成功的 request_id 集合

```sql
SELECT DISTINCT request_id FROM logs
WHERE type = 2 AND request_id != '' AND created_at >= ? AND created_at <= ?
```

**阶段 2**：按 channel_id 聚合错误细分

```sql
SELECT channel_id,
  SUM(CASE WHEN request_id IN ({successIds}) THEN 1 ELSE 0 END) as retry_success_count,
  -- retry_fail 和 direct_error 需要子查询判断同 request_id 的 type=5 条数
FROM logs
WHERE type = 5 AND created_at >= ? AND created_at <= ?
GROUP BY channel_id
```

实际实现会根据数据库类型选择最优写法，避免 CTE（SQLite 兼容性）。

如果成功 request_id 集合过大，改用 EXISTS 子查询：

```sql
SELECT e.channel_id,
  SUM(CASE WHEN EXISTS (
    SELECT 1 FROM logs s WHERE s.request_id = e.request_id AND s.type = 2
  ) THEN 1 ELSE 0 END) as retry_success_count,
  ...
FROM logs e
WHERE e.type = 5 AND e.created_at >= ? AND e.created_at <= ?
GROUP BY e.channel_id
```

### 3. GetRankingWithChannelNames 修改

在现有查询后，调用 `getChannelRetryStats()` 获取错误细分数据，合并到 `RankingItem` 中：
- 设置 `RetrySuccessCount`、`RetryFailCount`、`DirectErrorCount`
- 计算 `RetryErrorCount = RetrySuccessCount + RetryFailCount`
- 计算 `FinalErrorCount = RetryFailCount + DirectErrorCount`
- 修正渠道 tab 的 `ErrorCount = FinalErrorCount`
- 重新计算 `ErrorRate = FinalErrorCount / RequestCount * 100`

### 4. 缓存层（model/ranking_cache.go）

无需变更。缓存的是 `[]*RankingItem` 序列化结果，新字段自动包含。

### 5. Controller（controller/ranking.go）

无需变更。API 接口和路由保持不变。

## 前端变更

### 文件：web/src/pages/Ranking/index.jsx

#### 所有 tab — Token 细分列

在 `columns` 定义中，`total_tokens` 列后插入 4 个新列：

```jsx
{ title: t('输入Token'), dataIndex: 'prompt_tokens', sorter: true, render: renderNumber },
{ title: t('输出Token'), dataIndex: 'completion_tokens', sorter: true, render: renderNumber },
{ title: t('缓存读取'), dataIndex: 'cache_tokens', sorter: true, render: renderNumber },
{ title: t('缓存创建'), dataIndex: 'cache_creation_tokens', sorter: true, render: renderNumber },
```

#### 渠道 tab — 错误细分列

仅当 `scope === 'channel'` 时追加列：

```jsx
{ title: t('重试成功'), dataIndex: 'retry_success_count', sorter: true, render: renderNumber },
{ title: t('重试失败'), dataIndex: 'retry_fail_count', sorter: true, render: renderErrorNumber },
{ title: t('直接错误'), dataIndex: 'direct_error_count', sorter: true, render: renderErrorNumber },
{ title: t('最终错误'), dataIndex: 'final_error_count', sorter: true, render: renderErrorNumber },
```

`renderErrorNumber` 对非零值使用红色高亮。

#### 列顺序

所有 tab：排名 → [ID] → 名称 → [所属用户/分组] → 消耗金额 → **总Token → 输入Token → 输出Token → 缓存读取 → 缓存创建** → 请求次数 → 错误次数 → 错误率 → 平均耗时

渠道 tab 额外追加：→ **重试成功 → 重试失败 → 直接错误 → 最终错误**

### 国际化

新增翻译 key（web/src/i18n/locales/）：

| 中文 key | en | 说明 |
|---------|-----|------|
| 输入Token | Input Tokens | - |
| 输出Token | Output Tokens | - |
| 缓存读取 | Cache Read | - |
| 缓存创建 | Cache Creation | - |
| 重试成功 | Retry Success | 渠道 tab |
| 重试失败 | Retry Fail | 渠道 tab |
| 直接错误 | Direct Error | 渠道 tab |
| 最终错误 | Final Error | 渠道 tab |

## 涉及文件清单

| 文件 | 变更类型 |
|------|---------|
| `model/ranking.go` | 结构体扩展 + 新增错误细分查询 + 修改聚合逻辑 |
| `web/src/pages/Ranking/index.jsx` | 新增列定义 |
| `web/src/i18n/locales/en.json` | 新增翻译 |
| `web/src/i18n/locales/zh.json` | 新增翻译（如需） |

## 性能考虑

- 错误细分查询使用 EXISTS 子查询 + `request_id` 索引，避免全表扫描
- 查询结果通过 Redis 缓存（5 分钟 TTL），与现有缓存机制一致
- 仅渠道排行 tab 执行额外查询，其他 tab 无额外开销

## 测试要点

- 验证三数据库（SQLite/MySQL/PostgreSQL）下 SQL 兼容性
- 验证无重试场景下的统计正确性（所有错误为 direct_error）
- 验证有重试且最终成功的场景（retry_success_count 正确）
- 验证有重试但最终失败的场景（retry_fail_count 正确）
- 验证 Token 细分数值与总 Token 的一致性
- 验证 Redis 缓存刷新后新字段正确序列化/反序列化
