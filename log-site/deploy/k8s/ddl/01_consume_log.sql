CREATE TABLE IF NOT EXISTS consume_log
(
    site               LowCardinality(String),
    request_id         String,
    id                 Int64,
    user_id            Int32,
    created_at         DateTime,
    type               Int8,
    content            String,
    username           LowCardinality(String),
    token_name         String,
    model_name         LowCardinality(String),
    quota              Int64,
    prompt_tokens      Int32,
    completion_tokens  Int32,
    use_time           Int32,
    is_stream          UInt8,
    channel_id         Int32,
    token_id           Int32,
    `group`            LowCardinality(String),
    ip                 String,
    upstream_request_id String,
    other              String
)
ENGINE = ReplacingMergeTree
PARTITION BY toYYYYMM(created_at)
ORDER BY (site, created_at, request_id)
TTL created_at + INTERVAL 180 DAY
SETTINGS index_granularity = 8192;
