-- Epic 3: 余额监控表结构迁移
-- Story 3.1-3.5: 将 balance_threshold / balance_history 从旧 channel_id schema
--                迁移到新 station_id schema，并新增 upstream_station 表
--
-- 注意：SQLite 不支持 ALTER COLUMN，只能 DROP + CREATE
--       旧表中的历史数据在 Epic 3 上线时尚无业务数据，可直接重建

-- 1. 删除旧 balance_threshold 表（旧 schema：channel_id, enough_above, warn_below, low_below, unit）
DROP TABLE IF EXISTS balance_threshold;

-- 2. 重建 balance_threshold（新 schema：station_id, sufficient_min, warning_min）
CREATE TABLE IF NOT EXISTS balance_threshold (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    station_id     INTEGER NOT NULL,
    sufficient_min REAL    NOT NULL,
    warning_min    REAL    NOT NULL,
    created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_balance_threshold_station ON balance_threshold(station_id);

-- 3. 删除旧 balance_history 表（旧 schema：channel_id, balance, unit, unsupported）
DROP TABLE IF EXISTS balance_history;

-- 4. 重建 balance_history（新 schema：station_id + 完整 quota/used_quota/status/source 字段）
CREATE TABLE IF NOT EXISTS balance_history (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    station_id INTEGER  NOT NULL,
    ts         DATETIME NOT NULL,
    quota      REAL,
    used_quota REAL,
    balance    REAL,
    currency   TEXT,
    status     TEXT,
    source     TEXT     NOT NULL,
    error_msg  TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_balance_history_station_ts ON balance_history(station_id, ts DESC);

-- 5. 新增 upstream_station 表（Epic 3 核心实体）
CREATE TABLE IF NOT EXISTS upstream_station (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    name           TEXT    NOT NULL,
    type           TEXT    NOT NULL,
    base_url       TEXT    NOT NULL,
    user_token_ref TEXT    NOT NULL,
    enabled        INTEGER NOT NULL DEFAULT 1,
    created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_upstream_station_name    ON upstream_station(name);
CREATE INDEX        IF NOT EXISTS idx_upstream_station_enabled ON upstream_station(enabled);
