CREATE MATERIALIZED VIEW IF NOT EXISTS consume_log_mv TO consume_log_monthly AS
SELECT
    toStartOfMonth(created_at) AS month,
    site, user_id, model_name, `group`,
    sum(quota)              AS total_quota,
    count()                 AS total_count,
    sum(prompt_tokens)      AS total_prompt_tokens,
    sum(completion_tokens)  AS total_completion_tokens
FROM consume_log
WHERE type IN (2, 6)
GROUP BY month, site, user_id, model_name, `group`;
