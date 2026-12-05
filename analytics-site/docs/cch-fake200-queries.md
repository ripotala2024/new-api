# fake 200 对账查询

本文给出分析站 DuckDB 中的只读查询。查询不访问 CCH PostgreSQL，适合日常统计和退款候选筛选。

## 关联口径

当前两段转发的 ID 语义如下：

- New API `logs.upstream_request_id` = CCH 返回给 New API 的请求 ID。
- CCH `message_request.cch_request_id` = 同一个 CCH 请求 ID。
- CCH `usage_ledger.cch_request_id` = 该请求的最终用量账本关联键。
- CCH `message_request.upstream_request_id` = CCH 再向真实供应商请求时的供应商 request ID，不能拿它直接和 New API 日志关联。
- CCH `usage_ledger.request_id` = CCH 自己的 `message_request.id`（整数），不是 New API `logs.id`。

所有跨站查询都必须带 `source_site_id/site`，否则中国主站、国际主站和其他业务站之间可能发生 ID 碰撞。

## 文件关系和去重

下面的路径是假设 analytics 数据根目录为 `/data`：

- New API：`/data/immutable/*/common/*/rows.parquet`
- CCH 请求：`/data/cch/snapshots/<generation>/requests/*.parquet`
- CCH usage：`/data/cch/snapshots/<generation>/usage/*.parquet`

New API 的 immutable 分片会跨快照重复保存，因此按 `site, source_id` 保留最新 `revision`。CCH 请求分片可能因 `updated_at` 修正产生多个版本，因此按 `source_site_id, source_row_id` 保留最新版本。usage ledger 的 `request_id` 是唯一键，但 CCH 会在请求后补时 upsert 该行；镜像按 `message_request.updated_at` 作为 usage 游标，并按 `source_site_id, usage_ledger_id` 去重，避免初次空用量覆盖后续真实用量。

## 1. 先统计 fake 200 总量

这个查询统计 CCH 已确认的 fake 200，并区分“重试后成功”和“最终失败”。供应商 attempt 不参与计数。

```sql
WITH new_api_latest AS (
  SELECT *
  FROM read_parquet('/data/immutable/*/common/*/rows.parquet')
  QUALIFY row_number() OVER (
    PARTITION BY site, source_id
    ORDER BY revision DESC, id DESC
  ) = 1
),
cch_request_latest AS (
  SELECT *
  FROM read_parquet('/data/cch/snapshots/<generation>/requests/*.parquet')
  QUALIFY row_number() OVER (
    PARTITION BY source_site_id, source_row_id
    ORDER BY updated_at DESC, source_row_id DESC
  ) = 1
)
SELECT
  c.source_site_id,
  date_trunc('day', to_timestamp(c.created_at)) AS day,
  c.fake200_code,
  CASE
    WHEN c.fallback_succeeded THEN 'fallback_succeeded'
    WHEN c.terminal_failure THEN 'terminal_failure'
    ELSE 'detected_pending'
  END AS outcome,
  count(*) AS cch_request_count,
  count(n.source_id) AS matched_new_api_count
FROM cch_request_latest c
LEFT JOIN new_api_latest n
  ON n.site = c.source_site_id
 AND n.upstream_request_id = c.cch_request_id
WHERE c.fake200_detected
GROUP BY 1, 2, 3, 4
ORDER BY day DESC, c.source_site_id, c.fake200_code, outcome;
```

只想要一条数量时，把最后的 `SELECT` 换成：

```sql
SELECT count(*) AS confirmed_fake200_count
FROM cch_request_latest
WHERE fake200_detected;
```

## 2. 查退款/回补候选

这条查询只列出 New API 已生成消费日志、CCH 也有最终 usage、且 token 结构不一致的记录。它是“候选”，不是自动退款指令；最终动作仍由 New API 的幂等 usage backfill/reconcile 执行。

默认查询保留“重试后成功”的记录，便于发现预扣与最终 usage 的差异；如果只要“CCH 最终失败、优先进入退款复核”的集合，在 `WHERE n.type = 2 AND c.fake200_detected` 后再加 `AND c.terminal_failure`。`fallback_succeeded` 的记录默认不直接退款。

```sql
WITH new_api_latest AS (
  SELECT *
  FROM read_parquet('/data/immutable/*/common/*/rows.parquet')
  QUALIFY row_number() OVER (
    PARTITION BY site, source_id
    ORDER BY revision DESC, id DESC
  ) = 1
),
cch_request_latest AS (
  SELECT *
  FROM read_parquet('/data/cch/snapshots/<generation>/requests/*.parquet')
  QUALIFY row_number() OVER (
    PARTITION BY source_site_id, source_row_id
    ORDER BY updated_at DESC, source_row_id DESC
  ) = 1
),
cch_usage_latest AS (
  SELECT *
  FROM read_parquet('/data/cch/snapshots/<generation>/usage/*.parquet', union_by_name = true)
  QUALIFY row_number() OVER (
    PARTITION BY source_site_id, usage_ledger_id
    ORDER BY updated_at DESC, created_at DESC, usage_ledger_id DESC
  ) = 1
),
matched AS (
  SELECT
    n.site,
    n.source_id AS new_api_source_id,
    n.created_at AS new_api_created_at,
    n.request_id AS new_api_request_id,
    n.upstream_request_id,
    n.quota AS new_api_quota,
    n.prompt_tokens AS new_api_prompt_tokens,
    n.completion_tokens AS new_api_completion_tokens,
    n.cache_tokens AS new_api_cache_read_tokens,
    n.cache_creation_tokens AS new_api_cache_creation_tokens,
    c.source_row_id AS cch_source_row_id,
    c.cch_request_id,
    c.fake200_code,
    c.fake200_evidence,
    c.fallback_succeeded,
    c.terminal_failure,
    u.usage_ledger_id,
    u.request_id AS cch_message_request_id,
    u.prompt_tokens AS cch_prompt_tokens,
    u.completion_tokens AS cch_completion_tokens,
    u.cache_read_tokens AS cch_cache_read_tokens,
    u.cache_creation_tokens AS cch_cache_creation_tokens,
    u.cache_creation_5m_tokens AS cch_cache_creation_5m_tokens,
    u.cache_creation_1h_tokens AS cch_cache_creation_1h_tokens,
    CASE
      WHEN coalesce(u.cache_creation_tokens, 0) <> 0
        THEN u.cache_creation_tokens
      ELSE coalesce(u.cache_creation_5m_tokens, 0) + coalesce(u.cache_creation_1h_tokens, 0)
    END AS cch_effective_cache_creation_tokens,
    u.cost_usd AS cch_cost_usd
  FROM new_api_latest n
  JOIN cch_request_latest c
    ON c.source_site_id = n.site
   AND c.cch_request_id = n.upstream_request_id
  JOIN cch_usage_latest u
    ON u.source_site_id = c.source_site_id
   AND u.cch_request_id = c.cch_request_id
  WHERE n.type = 2
    AND c.fake200_detected
)
SELECT
  *,
  cch_prompt_tokens - coalesce(new_api_prompt_tokens, 0) AS delta_prompt_tokens,
  cch_completion_tokens - coalesce(new_api_completion_tokens, 0) AS delta_completion_tokens,
  cch_cache_read_tokens - coalesce(new_api_cache_read_tokens, 0) AS delta_cache_read_tokens,
  cch_effective_cache_creation_tokens
    - coalesce(new_api_cache_creation_tokens, 0) AS delta_cache_creation_tokens,
  CASE
    WHEN coalesce(new_api_prompt_tokens, 0) <> cch_prompt_tokens
      OR coalesce(new_api_completion_tokens, 0) <> cch_completion_tokens
      OR coalesce(new_api_cache_read_tokens, 0) <> cch_cache_read_tokens
      OR coalesce(new_api_cache_creation_tokens, 0)
         <> cch_effective_cache_creation_tokens
    THEN 'usage_mismatch'
    ELSE 'usage_match'
  END AS reconciliation_status
FROM matched
WHERE coalesce(new_api_prompt_tokens, 0) <> cch_prompt_tokens
   OR coalesce(new_api_completion_tokens, 0) <> cch_completion_tokens
   OR coalesce(new_api_cache_read_tokens, 0) <> cch_cache_read_tokens
   OR coalesce(new_api_cache_creation_tokens, 0)
      <> cch_effective_cache_creation_tokens
ORDER BY new_api_created_at DESC, site, new_api_source_id;
```

如果只需要数量，把最后一段改成：

```sql
SELECT count(*) AS refund_candidate_count
FROM matched
WHERE coalesce(new_api_prompt_tokens, 0) <> cch_prompt_tokens
   OR coalesce(new_api_completion_tokens, 0) <> cch_completion_tokens
   OR coalesce(new_api_cache_read_tokens, 0) <> cch_cache_read_tokens
   OR coalesce(new_api_cache_creation_tokens, 0)
      <> cch_effective_cache_creation_tokens;
```

说明：`cache_creation_tokens` 是缓存创建总量；`cache_creation_tokens_5m/1h` 是分档拆分，不应与总量重复相加。查询在总量为 0 时才用 5m+1h 作为兼容兜底。

注意：这个比较只证明“New API 记录的 token 结构”和 CCH 最终 usage 不一致。要计算应退额度，还必须使用 New API 当时的模型价格、用户组倍率、缓存倍率和已扣 quota 重新计算，不能直接用 `cch_cost_usd` 覆盖 New API 的账务字段。

## 3. 查“已识别但还没有 usage”的待核查列表

```sql
WITH cch_request_latest AS (
  SELECT *
  FROM read_parquet('/data/cch/snapshots/<generation>/requests/*.parquet')
  QUALIFY row_number() OVER (
    PARTITION BY source_site_id, source_row_id
    ORDER BY updated_at DESC, source_row_id DESC
  ) = 1
),
cch_usage_keys AS (
  SELECT DISTINCT source_site_id, cch_request_id
  FROM read_parquet('/data/cch/snapshots/<generation>/usage/*.parquet', union_by_name = true)
)
SELECT
  c.source_site_id,
  c.source_row_id,
  c.cch_request_id,
  c.created_at,
  c.updated_at,
  c.fake200_code,
  c.fake200_evidence,
  c.final_status_code,
  c.fallback_succeeded,
  c.terminal_failure
FROM cch_request_latest c
LEFT JOIN cch_usage_keys u
  ON u.source_site_id = c.source_site_id
 AND u.cch_request_id = c.cch_request_id
WHERE c.fake200_detected
  AND u.cch_request_id IS NULL
ORDER BY c.updated_at DESC;
```

这类记录要保留为 `pending`，不能因为 CCH 出现 fake 200 就直接退款：可能是重试成功但 usage 尚未落库，也可能是最终失败且上游没有产生可计费用量。

## 4. 没有镜像时的临时 CCH PostgreSQL 查询

生产排查优先等分析站镜像完成。必须临时查 CCH PG 时，限定时间、限定结果数，并只使用已有列；不要在在线库上对整表执行 `jsonb_array_elements(provider_chain)`。

```sql
SELECT
  id,
  created_at,
  updated_at,
  cch_request_id,
  upstream_request_id,
  status_code,
  error_message,
  cost_usd
FROM public.message_request
WHERE deleted_at IS NULL
  AND coalesce(updated_at, created_at) >= now() - interval '24 hours'
  AND (
    error_message LIKE '%FAKE_200_%'
    OR provider_chain::text LIKE '%FAKE_200_%'
  )
ORDER BY coalesce(updated_at, created_at) DESC, id DESC
LIMIT 1000;
```

这个临时查询只用于取样和验证，不能作为长期统计接口。长期统计应在分析站 DuckDB 对 Parquet 做去重和 JSON 解析。

## 5. 退款候选的状态建议

运管平台可以把结果分为：

- `cch_fake200_detected`：发现 fake 200，但尚未完成 New API 关联；
- `cch_fake200_pending_usage`：已关联 CCH 请求，但没有最终 usage；
- `cch_fake200_usage_mismatch`：有 CCH usage，且和 New API 消费日志 token 结构不同；
- `cch_fake200_verified`：已按 New API 的价格和倍率重新计算，并通过人工/策略审核；
- `cch_fake200_reconciled`：New API 幂等回补已成功。

analytics-site 只产生证据和候选，不能直接修改余额或发起退款。
