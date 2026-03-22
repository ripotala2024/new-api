# Token 分类统计看板设计

## 背景

`quota_data` 表的 `token_used` 字段只写入了 `promptTokens + completionTokens`，缓存 token（`cache_tokens`、`cache_creation_tokens`）全部丢失。而 `quota`（金额）计算是正确的，包含了所有缓存 token × 对应 ratio。这导致看板上金额和 token 数对不上。

`logs` 表的 `other` JSON 字段中存储了完整的缓存 token 明细（通过 `GenerateClaudeOtherInfo` / `GenerateTextOtherInfo` 写入），可以作为数据来源。

## 目标

1. 看板"统计Tokens"卡片显示完整的通讯总量（含缓存 token）
2. 悬停时展示四类 token 分解统计
3. 不修改 `quota_data` 表结构，不新增字段
4. 通过 SQL 从 `logs` 表聚合查询实现

## 四类 Token 定义

| 类型 | 来源字段 | 说明 |
|------|---------|------|
| 输入 Tokens | `logs.prompt_tokens` | 直接列字段 |
| 输出 Tokens | `logs.completion_tokens` | 直接列字段 |
| 缓存读取 Tokens | `logs.other -> cache_tokens` | JSON 提取 |
| 缓存创建 Tokens | `logs.other -> cache_creation_tokens` | JSON 提取 |

总量 = 四类之和。

## 后端设计

### API 端点

- `GET /api/data/token-stats?start_timestamp=&end_timestamp=&username=` — 管理员
- `GET /api/data/self/token-stats?start_timestamp=&end_timestamp=` — 普通用户（限 1 个月跨度）

### SQL 查询（三库兼容）

MySQL:
```sql
SELECT
  COALESCE(SUM(prompt_tokens), 0),
  COALESCE(SUM(completion_tokens), 0),
  COALESCE(SUM(CAST(JSON_EXTRACT(other, '$.cache_tokens') AS SIGNED)), 0),
  COALESCE(SUM(CAST(JSON_EXTRACT(other, '$.cache_creation_tokens') AS SIGNED)), 0)
FROM logs
WHERE type = 2 AND created_at >= ? AND created_at <= ?
```

PostgreSQL:
```sql
SELECT
  COALESCE(SUM(prompt_tokens), 0),
  COALESCE(SUM(completion_tokens), 0),
  COALESCE(SUM(CAST(other::json->>'cache_tokens' AS INTEGER)), 0),
  COALESCE(SUM(CAST(other::json->>'cache_creation_tokens' AS INTEGER)), 0)
FROM logs
WHERE type = 2 AND created_at >= ? AND created_at <= ?
```

SQLite:
```sql
SELECT
  COALESCE(SUM(prompt_tokens), 0),
  COALESCE(SUM(completion_tokens), 0),
  COALESCE(SUM(json_extract(other, '$.cache_tokens')), 0),
  COALESCE(SUM(json_extract(other, '$.cache_creation_tokens')), 0)
FROM logs
WHERE type = 2 AND created_at >= ? AND created_at <= ?
```

通过 `common.UsingPostgreSQL` / `common.UsingSQLite` 分支选择 SQL。

### 返回结构

```json
{
  "success": true,
  "data": {
    "prompt_tokens": 1234567,
    "completion_tokens": 890123,
    "cache_tokens": 456789,
    "cache_creation_tokens": 234567,
    "total_tokens": 2815446
  }
}
```

### 缓存策略

- 内存缓存，key: `token_stats:{userId或"admin"}:{startTs}:{endTs}`
- TTL: 5 分钟
- 实现：`sync.Map` + 过期时间戳结构体
- 请求命中且未过期 → 直接返回；未命中或过期 → 查 DB 并写入缓存

### 文件变更

- 新增 `model/token_stats.go` — SQL 查询函数
- 新增 `controller/token_stats.go` — API handler + 缓存逻辑
- 修改 `router/api.go` — 注册路由

## 前端设计

### 数字格式化函数 `formatTokenCount`

- `< 1,000` → 原样，如 `876`
- `≥ 1,000 且 < 1,000,000` → K，如 `3,247K`
- `≥ 1,000,000 且 < 1,000,000,000` → M，如 `12.5M`
- `≥ 1,000,000,000` → B，如 `1.2B`

### 统计Tokens 卡片改造

1. `value` 改为显示 `total_tokens`（四类之和），使用 `formatTokenCount` 格式化
2. 在数值上包裹 Semi Design `Tooltip`，悬停显示分解明细：

```
┌──────────────────────────┐
│  输入 Tokens:   1,234K   │
│  输出 Tokens:     890K   │
│  缓存读取:        456K   │
│  缓存创建:        234K   │
└──────────────────────────┘
```

### 数据加载

- 在 `useDashboardData.js` 中新增 `loadTokenStats` 函数
- 与 `loadQuotaData` 同时调用，共享时间范围参数
- 新增 state: `tokenStats`（四类分解数据）

### 文件变更

- 修改 `web/src/hooks/dashboard/useDashboardData.js` — 新增 token-stats API 调用
- 修改 `web/src/hooks/dashboard/useDashboardStats.jsx` — 统计Tokens 卡片使用新数据
- 修改 `web/src/components/dashboard/StatsCards.jsx` — 添加 Tooltip 展示
- 新增 `web/src/helpers/tokenFormat.js` — `formatTokenCount` 函数

## 性能考量

- `logs` 表利用 `created_at` + `type` 索引过滤，控制扫描范围
- 用户端限制时间跨度 ≤ 1 个月
- 5 分钟内存缓存避免重复查询
- `other` 为空或不含目标字段时，`COALESCE` 保证返回 0

## 不改动的部分

- `quota_data` 表结构不变
- 原有额度统计、趋势图、饼图等逻辑不变
- `LogQuotaData` 写入逻辑不变
