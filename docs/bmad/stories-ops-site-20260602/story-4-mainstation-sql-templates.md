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
