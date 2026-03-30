package store

import (
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

// ---- 模型定义 ----

type AlertRule struct {
	ID         int64     `db:"id"          json:"id"`
	ErrorCode  string    `db:"error_code"  json:"error_code"`
	ErrorType  string    `db:"error_type"  json:"error_type"`
	StatusCode int       `db:"status_code" json:"status_code"`
	Keyword    string    `db:"keyword"     json:"keyword"`
	Level      int       `db:"level"       json:"level"`
	Enabled    int       `db:"enabled"     json:"enabled"`
	CreatedAt  time.Time `db:"created_at"  json:"created_at"`
	UpdatedAt  time.Time `db:"updated_at"  json:"updated_at"`
}

type DutyConfig struct {
	ID             int64     `db:"id"              json:"id"`
	ManualOverride int       `db:"manual_override" json:"manual_override"`
	WorkStart      string    `db:"work_start"      json:"work_start"`
	WorkEnd        string    `db:"work_end"        json:"work_end"`
	WorkDays       string    `db:"work_days"       json:"work_days"`
	Timezone       string    `db:"timezone"        json:"timezone"`
	UpdatedAt      time.Time `db:"updated_at"      json:"updated_at"`
}

type AlertHistory struct {
	ID         int64     `db:"id"          json:"id"`
	LogID      int       `db:"log_id"      json:"log_id"`
	ChannelID  int       `db:"channel_id"  json:"channel_id"`
	ErrorCode  string    `db:"error_code"  json:"error_code"`
	Level      int       `db:"level"       json:"level"`
	NotifyType string    `db:"notify_type" json:"notify_type"`
	Status     string    `db:"status"      json:"status"`
	CreatedAt  time.Time `db:"created_at"  json:"created_at"`
}

type AlertThrottle struct {
	ID          int64     `db:"id"              json:"id"`
	ThrottleKey string    `db:"throttle_key"    json:"throttle_key"`
	LastAlertAt time.Time `db:"last_alert_at"   json:"last_alert_at"`
	Count       int       `db:"count_in_window" json:"count_in_window"`
	WindowStart time.Time `db:"window_start"    json:"window_start"`
}

const schema = `
CREATE TABLE IF NOT EXISTS alert_rules (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    error_code TEXT NOT NULL DEFAULT '',
    error_type TEXT DEFAULT '',
    status_code INTEGER DEFAULT 0,
    keyword TEXT DEFAULT '',
    level INTEGER NOT NULL DEFAULT 3,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS duty_config (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    manual_override INTEGER DEFAULT 0,
    work_start TEXT DEFAULT '09:00',
    work_end TEXT DEFAULT '18:00',
    work_days TEXT DEFAULT '1,2,3,4,5',
    timezone TEXT DEFAULT 'Asia/Shanghai',
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS alert_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    log_id INTEGER NOT NULL,
    channel_id INTEGER DEFAULT 0,
    error_code TEXT DEFAULT '',
    level INTEGER NOT NULL,
    notify_type TEXT DEFAULT '',
    status TEXT DEFAULT 'sent',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS alert_throttle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    throttle_key TEXT NOT NULL UNIQUE,
    last_alert_at DATETIME NOT NULL,
    count_in_window INTEGER DEFAULT 1,
    window_start DATETIME NOT NULL
);
`

func InitSQLite(dbPath string) (*sqlx.DB, error) {
	db, err := sqlx.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}

	db.MustExec("PRAGMA journal_mode=WAL")
	db.MustExec(schema)

	var count int
	db.Get(&count, "SELECT COUNT(*) FROM duty_config")
	if count == 0 {
		db.MustExec("INSERT INTO duty_config DEFAULT VALUES")
	}

	return db, nil
}
