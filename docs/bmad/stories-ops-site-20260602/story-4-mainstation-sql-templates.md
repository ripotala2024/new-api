# Epic 4 主站侧需注册的 SQL 模板

> 主站 PR #29 的 SqlExecAPI 提供命名 SQL 模板执行能力。Epic 4 需在主站 admin 工具中注册以下 3 个模板。

## list_tokens

```sql
SELECT
    t.id, t.key, t.user_id,
    COALESCE(u.username, '') AS username,
    t.status, t.quota, t.used_quota, t.created_time, t.expired_time
FROM tokens t
LEFT JOIN users u ON t.user_id = u.id
WHERE 1=1
    AND ($user_id::int IS NULL OR t.user_id = $user_id)
    AND ($username::text IS NULL OR u.username LIKE CONCAT('%', $username, '%'))
    AND ($status::int IS NULL OR t.status = $status)
    AND ($quota_min::bigint IS NULL OR t.quota >= $quota_min)
    AND ($quota_max::bigint IS NULL OR t.quota <= $quota_max)
    AND ($created_after::bigint IS NULL OR t.created_time >= $created_after)
    AND ($created_before::bigint IS NULL OR t.created_time <= $created_before)
ORDER BY t.created_time DESC
LIMIT $limit OFFSET $offset;
```

## count_tokens

（同上 WHERE 子句，SELECT 改为 `COUNT(*) AS total`，无 LIMIT/OFFSET/ORDER BY）

```sql
SELECT COUNT(*) AS total
FROM tokens t
LEFT JOIN users u ON t.user_id = u.id
WHERE 1=1
    AND ($user_id::int IS NULL OR t.user_id = $user_id)
    AND ($username::text IS NULL OR u.username LIKE CONCAT('%', $username, '%'))
    AND ($status::int IS NULL OR t.status = $status)
    AND ($quota_min::bigint IS NULL OR t.quota >= $quota_min)
    AND ($quota_max::bigint IS NULL OR t.quota <= $quota_max)
    AND ($created_after::bigint IS NULL OR t.created_time >= $created_after)
    AND ($created_before::bigint IS NULL OR t.created_time <= $created_before);
```

## get_token_by_id

```sql
SELECT t.id, t.key, t.user_id, t.status, t.quota, t.used_quota
FROM tokens t WHERE t.id = $id;
```

## 索引建议

- `CREATE INDEX IF NOT EXISTS tokens_user_status_idx ON tokens(user_id, status);`
- `CREATE INDEX IF NOT EXISTS tokens_created_time_idx ON tokens(created_time DESC);`

## 索引验证 (C6 follow-up)

list_tokens / count_tokens 模板的 WHERE 子句使用以下列：
- `t.user_id` (用户过滤)
- `t.status` (状态过滤)
- `t.created_time DESC` (排序)
- `t.quota` (额度区间)
- `u.username LIKE '%xx%'` (LEFT JOIN users，可能模糊查询)

### 部署前检查清单

主站 DBA 必须在生产环境验证以下索引存在；缺失任一会导致万级数据全表扫描：

```sql
-- 必需索引
SELECT indexname, indexdef FROM pg_indexes
WHERE tablename = 'tokens'
  AND (indexdef LIKE '%user_id%' OR indexdef LIKE '%status%' OR indexdef LIKE '%created_time%');

SELECT indexname, indexdef FROM pg_indexes
WHERE tablename = 'users' AND indexdef LIKE '%(id)%'; -- JOIN 主键
```

期望命中：
- `tokens(user_id, status)` 复合索引（覆盖 90% 过滤场景）
- `tokens(created_time DESC)` 排序索引
- `users(id)` PRIMARY KEY（JOIN 主键，默认存在）

### 可选优化

如果运维频繁用 username 模糊查询，建议建 GIN trigram 索引：

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX idx_users_username_trgm ON users USING gin (username gin_trgm_ops);
```

### 验证记录

- 部署日期：__待填__
- 验证人：__待填__
- 截图/输出：__附 pg_indexes 查询结果__
