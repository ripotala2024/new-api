package billingalert

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const NS = "billingalert"

const nonzeroCharge = `json_extract(snapshot, '$.quota') <> 0`

func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS billing_alert (
 id INTEGER PRIMARY KEY, station TEXT NOT NULL, request_id TEXT NOT NULL,
 created_at INTEGER NOT NULL, snapshot TEXT NOT NULL, notified INTEGER NOT NULL DEFAULT 0,
 state TEXT NOT NULL DEFAULT 'pending', UNIQUE(station,request_id))`,
		`CREATE INDEX IF NOT EXISTS billing_alert_queue ON billing_alert(station,state,id)`,
		`CREATE INDEX IF NOT EXISTS billing_alert_notify ON billing_alert(station,notified,state,id)`,
		`CREATE TABLE IF NOT EXISTS billing_cursor (station TEXT PRIMARY KEY, until_sec INTEGER NOT NULL)`,
		`ALTER TABLE billing_cursor ADD COLUMN window_start INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE billing_cursor ADD COLUMN window_end INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE billing_cursor ADD COLUMN after_id INTEGER NOT NULL DEFAULT 0`,
		`CREATE TABLE IF NOT EXISTS billing_action (
 id INTEGER PRIMARY KEY, alert_id INTEGER NOT NULL, actor TEXT NOT NULL, method TEXT NOT NULL,
 started_at INTEGER NOT NULL, finished_at INTEGER, request TEXT NOT NULL,
 result TEXT NOT NULL DEFAULT '{}', outcome TEXT NOT NULL DEFAULT 'processing')`,
		`CREATE INDEX IF NOT EXISTS billing_action_alert ON billing_action(alert_id,id)`,
		`CREATE TABLE IF NOT EXISTS billing_alert_notification_config (
 id INTEGER PRIMARY KEY CHECK(id=1), min_amount_usd TEXT NOT NULL)`,
	}
}

type alert struct {
	ID               int64   `json:"id"`
	RequestID        string  `json:"request_id"`
	UpstreamID       string  `json:"upstream_request_id,omitempty"`
	Model            string  `json:"model"`
	CreatedAt        int64   `json:"created_at"`
	Quota            int64   `json:"quota"`
	Unit             float64 `json:"quota_per_unit,omitempty"`
	Input            int64   `json:"input"`
	Output           int64   `json:"output"`
	Cache            int64   `json:"cache"`
	CacheCreation    int64   `json:"cache_creation"`
	Status           string  `json:"status"`
	Reason           string  `json:"reason"`
	UpstreamAbnormal bool    `json:"upstream_abnormal"`
	EndReason        string  `json:"end_reason"`
	State            string  `json:"state"`
}

type store struct{ db *sql.DB }

type notificationConfig struct {
	MinAmountUSD string `json:"min_amount_usd"`
}

func (s store) loadNotificationConfig(ctx context.Context) (notificationConfig, error) {
	cfg := notificationConfig{MinAmountUSD: "0"}
	err := s.db.QueryRowContext(ctx, `SELECT min_amount_usd FROM billing_alert_notification_config WHERE id=1`).Scan(&cfg.MinAmountUSD)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return cfg, err
}

func (s store) saveNotificationConfig(ctx context.Context, cfg notificationConfig) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO billing_alert_notification_config(id,min_amount_usd) VALUES(1,?)
		ON CONFLICT(id) DO UPDATE SET min_amount_usd=excluded.min_amount_usd`, cfg.MinAmountUSD)
	return err
}

func (s store) ingest(ctx context.Context, station string, a alert) error {
	if a.Quota == 0 {
		return nil
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO billing_alert(station,request_id,created_at,snapshot) VALUES(?,?,?,?) ON CONFLICT(station,request_id) DO NOTHING`, station, a.RequestID, a.CreatedAt, string(raw))
	return err
}

func scanAlerts(rows *sql.Rows) ([]alert, error) {
	defer rows.Close()
	out := []alert{}
	for rows.Next() {
		var a alert
		var id int64
		var raw, state string
		if err := rows.Scan(&id, &raw, &state); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return nil, err
		}
		a.ID, a.State = id, state
		out = append(out, a)
	}
	return out, rows.Err()
}

type pollCursor struct {
	until int64
	start int64
	end   int64
	after int64
}

func (s store) cursor(ctx context.Context, station string) (pollCursor, error) {
	var cursor pollCursor
	err := s.db.QueryRowContext(ctx, `SELECT until_sec,window_start,window_end,after_id FROM billing_cursor WHERE station=?`, station).
		Scan(&cursor.until, &cursor.start, &cursor.end, &cursor.after)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return cursor, err
}

func (s store) saveCursor(ctx context.Context, station string, cursor pollCursor) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO billing_cursor(station,until_sec,window_start,window_end,after_id)
		VALUES(?,?,?,?,?) ON CONFLICT(station) DO UPDATE SET until_sec=excluded.until_sec,
		window_start=excluded.window_start,window_end=excluded.window_end,after_id=excluded.after_id`,
		station, cursor.until, cursor.start, cursor.end, cursor.after)
	return err
}
