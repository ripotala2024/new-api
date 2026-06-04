-- ops-site 自有 SQLite baseline (Story 0.2)
-- 12 张主表 + 必需索引；schema_migrations 元表由 Go 代码 bootstrap 创建，不在本文件
-- JSON 字段一律 TEXT (CLAUDE.md Rule 2 跨 DB 兼容)；不使用 JSONB/MySQL JSON

CREATE TABLE IF NOT EXISTS portal_link (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    url TEXT NOT NULL,
    region TEXT,
    icon TEXT,
    category TEXT,
    display_order INTEGER NOT NULL DEFAULT 0,
    enabled BOOLEAN NOT NULL DEFAULT 1,
    open_mode TEXT NOT NULL DEFAULT 'new_tab',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_portal_link_category_order ON portal_link(category, display_order);

CREATE TABLE IF NOT EXISTS degradation_rule (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT 1,
    kind TEXT NOT NULL,
    params TEXT NOT NULL,
    action TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_degradation_rule_enabled ON degradation_rule(enabled);

CREATE TABLE IF NOT EXISTS probe_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    endpoint TEXT,
    http_status INTEGER,
    err_msg TEXT,
    error_category TEXT,
    latency_ms INTEGER,
    metadata_json TEXT,
    source TEXT NOT NULL DEFAULT 'cron',
    ts DATETIME NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_probe_history_channel_ts ON probe_history(channel_id, ts DESC);
CREATE INDEX IF NOT EXISTS idx_probe_history_ts ON probe_history(ts DESC);

CREATE TABLE IF NOT EXISTS error_aggregation (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    error_code TEXT NOT NULL,
    window_start DATETIME NOT NULL,
    window_end DATETIME NOT NULL,
    count INTEGER NOT NULL,
    sample TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_error_aggr_channel_window ON error_aggregation(channel_id, window_start DESC);

CREATE TABLE IF NOT EXISTS balance_threshold (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    enough_above REAL,
    warn_below REAL,
    low_below REAL,
    unit TEXT NOT NULL DEFAULT 'USD',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_balance_threshold_channel ON balance_threshold(channel_id);

CREATE TABLE IF NOT EXISTS balance_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    channel_id INTEGER NOT NULL,
    balance REAL,
    unit TEXT,
    unsupported BOOLEAN NOT NULL DEFAULT 0,
    ts DATETIME NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_balance_history_channel_ts ON balance_history(channel_id, ts DESC);

CREATE TABLE IF NOT EXISTS alert_rule (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT 1,
    kind TEXT NOT NULL,
    params TEXT NOT NULL,
    channels TEXT NOT NULL,
    dedup_window_sec INTEGER NOT NULL DEFAULT 900,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_alert_rule_enabled ON alert_rule(enabled);

-- alert_history.dedup_key 故意非 UNIQUE：FR-22 抖动期 900s 去重靠应用层
-- SELECT WHERE dedup_key=? AND ts>now()-window，UNIQUE 会让同 key 永久挡死
CREATE TABLE IF NOT EXISTS alert_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    rule_id INTEGER NOT NULL,
    ts DATETIME NOT NULL,
    channel TEXT NOT NULL,
    payload TEXT NOT NULL,
    ok BOOLEAN NOT NULL,
    err_msg TEXT,
    dedup_key TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_alert_history_rule_ts ON alert_history(rule_id, ts DESC);
CREATE INDEX IF NOT EXISTS idx_alert_history_dedup ON alert_history(dedup_key);

CREATE TABLE IF NOT EXISTS cron_run_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id TEXT NOT NULL,
    started_at DATETIME NOT NULL,
    finished_at DATETIME,
    status TEXT NOT NULL,
    err_msg TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_cron_run_history_job_started ON cron_run_history(job_id, started_at DESC);

CREATE TABLE IF NOT EXISTS audit_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ts DATETIME NOT NULL,
    actor TEXT NOT NULL,
    object_type TEXT NOT NULL,
    object_id TEXT,
    action TEXT NOT NULL,
    before_json TEXT,
    after_json TEXT,
    context TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_audit_log_actor_object_time ON audit_log(actor, object_type, ts DESC);

CREATE TABLE IF NOT EXISTS secret_store (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    value TEXT NOT NULL,
    nonce_hint TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_secret_store_name ON secret_store(name);

CREATE TABLE IF NOT EXISTS system_config (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    key TEXT NOT NULL,
    value TEXT,
    updated_by TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS uniq_system_config_key ON system_config(key);
