-- Epic 3: 余额监控表结构迁移
-- Story 3.1-3.5: 将 balance_threshold / balance_history 从旧 channel_id schema
--                迁移到新 station_id schema，并新增 upstream_station 表
--
-- A4: 所有 DATETIME 字段统一存储 UTC 时间
--
-- 迁移策略（C2）：
--   baseline.sql 已建旧 schema 占位表，此处先 RENAME 备份再 CREATE 新表。
--   若首次运行（旧表不存在）SQLite 会报错并回滚，实际部署均从 baseline 升过来。
--   旧数据可通过 balance_threshold_pre_epic3 / balance_history_pre_epic3 恢复。

-- 1. 备份旧 balance_threshold（旧 schema：channel_id, enough_above, warn_below, low_below, unit）
ALTER TABLE balance_threshold RENAME TO balance_threshold_pre_epic3;

-- 2. 重建 balance_threshold（新 schema）
-- A1: 金额字段改用 NUMERIC(15,6)，跨 SQLite/PG/MySQL 精度一致
-- A2: 内联外键 + ON DELETE CASCADE
CREATE TABLE IF NOT EXISTS balance_threshold (
    id             INTEGER      PRIMARY KEY AUTOINCREMENT,
    station_id     INTEGER      NOT NULL,
    sufficient_min NUMERIC(15,6) NOT NULL,
    warning_min    NUMERIC(15,6) NOT NULL,
    created_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (station_id) REFERENCES upstream_station(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_balance_threshold_station ON balance_threshold(station_id);

-- 3. 备份旧 balance_history（旧 schema：channel_id, balance, unit, unsupported）
ALTER TABLE balance_history RENAME TO balance_history_pre_epic3;

-- 4. 重建 balance_history（新 schema）
-- A1: 金额字段改用 NUMERIC(15,6)
-- A2: 内联外键 + ON DELETE CASCADE
CREATE TABLE IF NOT EXISTS balance_history (
    id         INTEGER       PRIMARY KEY AUTOINCREMENT,
    station_id INTEGER       NOT NULL,
    ts         DATETIME      NOT NULL,
    quota      NUMERIC(15,6),
    used_quota NUMERIC(15,6),
    balance    NUMERIC(15,6),
    currency   TEXT,
    status     TEXT,
    source     TEXT          NOT NULL,
    error_msg  TEXT,
    created_at DATETIME      NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (station_id) REFERENCES upstream_station(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_balance_history_station_ts ON balance_history(station_id, ts DESC);
-- A3: ts 单列索引，支持按时间范围独立查询
CREATE INDEX IF NOT EXISTS idx_balance_history_ts ON balance_history(ts);

-- 5. 新增 upstream_station 表（Epic 3 核心实体）
CREATE TABLE IF NOT EXISTS upstream_station (
    id             INTEGER  PRIMARY KEY AUTOINCREMENT,
    name           TEXT     NOT NULL,
    type           TEXT     NOT NULL,
    base_url       TEXT     NOT NULL,
    user_token_ref TEXT     NOT NULL,
    enabled        INTEGER  NOT NULL DEFAULT 1,
    created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_upstream_station_name    ON upstream_station(name);
CREATE INDEX        IF NOT EXISTS idx_upstream_station_enabled ON upstream_station(enabled);
