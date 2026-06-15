-- Story 5.1: 渠道模型测试 — 双表 + 题库默认值
-- ops-site 自有 SQLite（OPS_SITE_DB_PATH，默认 ./data/ops-site.db）
-- 主键 INTEGER PRIMARY KEY AUTOINCREMENT 是 SQLite 标准语法

CREATE TABLE IF NOT EXISTS model_test_session (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    provider_type       TEXT NOT NULL,
    base_url            TEXT NOT NULL,
    api_key_encrypted   TEXT NOT NULL,
    api_key_masked      TEXT NOT NULL,
    model               TEXT NOT NULL,
    label               TEXT,
    step1_result        TEXT NOT NULL DEFAULT 'pending',
    step2_result        TEXT NOT NULL DEFAULT 'pending',
    step3_result        TEXT NOT NULL DEFAULT 'pending',
    step3_note          TEXT,
    final_result        TEXT NOT NULL DEFAULT 'pending',
    final_mode          TEXT,
    final_note          TEXT,
    finalized_at        DATETIME,
    created_by          INTEGER NOT NULL,
    created_at          DATETIME NOT NULL,
    updated_at          DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_session_creator_created ON model_test_session (created_by, created_at);
CREATE INDEX IF NOT EXISTS idx_session_final_created   ON model_test_session (final_result, created_at);
CREATE INDEX IF NOT EXISTS idx_session_provider        ON model_test_session (provider_type);

CREATE TABLE IF NOT EXISTS model_test_step (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id    INTEGER NOT NULL,
    step_no       INTEGER NOT NULL,
    seq           INTEGER NOT NULL,
    question_id   TEXT,
    prompt        TEXT NOT NULL,
    response      TEXT,
    raw_body      TEXT,
    status_code   INTEGER NOT NULL DEFAULT 0,
    latency_ms    INTEGER NOT NULL DEFAULT 0,
    error_message TEXT,
    judgement     TEXT NOT NULL DEFAULT 'pending',
    judge_note    TEXT,
    created_at    DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_step_session_step_seq ON model_test_step (session_id, step_no, seq);
