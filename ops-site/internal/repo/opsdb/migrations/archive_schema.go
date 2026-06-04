package migrations

// ArchiveTablesSchemaSQL 是归档库 5 张历史表的建表 SQL 单一真理源。
// 内容必须与 baseline.sql 中对应段 byte-exact 一致（由 archive_schema_test.go 强制）。
// 主库：通过 baseline.sql 创建。归档库：archiver.Run 启动时执行此常量。
const ArchiveTablesSchemaSQL = `CREATE TABLE IF NOT EXISTS probe_history (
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
CREATE INDEX IF NOT EXISTS idx_cron_run_history_job_started ON cron_run_history(job_id, started_at DESC);`
