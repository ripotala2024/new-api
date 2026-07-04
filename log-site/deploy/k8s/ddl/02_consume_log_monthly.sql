CREATE TABLE IF NOT EXISTS consume_log_monthly
(
    month       Date,
    site        LowCardinality(String),
    user_id     Int32,
    model_name  LowCardinality(String),
    `group`     LowCardinality(String),
    total_quota             Int64,
    total_count             Int64,
    total_prompt_tokens     Int64,
    total_completion_tokens Int64
)
ENGINE = SummingMergeTree
ORDER BY (month, site, user_id, model_name, `group`);
