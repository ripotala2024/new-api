package balance

import (
	"context"
	"database/sql"
	"fmt"
)

// Target 是被监控的 newapi 站点登记项。
type Target struct {
	ID          int64
	Name        string
	BaseURL     string
	SK          string
	Threshold   float64
	Enabled     bool
	CreatedAt   int64
	UserID      int64
	ContactType string
	Contact     string
	InvoiceType string
}

// HistoryPoint 是一次余额采集点（ok=false 表示查询失败）。
type HistoryPoint struct {
	ID        int64
	TargetID  int64
	Balance   float64
	OK        bool
	ErrMsg    string
	CheckedAt int64
}

// Store 封装 balance 本地库 database/sql 操作。
type Store struct{ db *sql.DB }

// NewStore 构造 Store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// ensureColumns 检查 balance_target 是否有新列，幂等 ALTER TABLE ADD COLUMN（存量库迁移）。
func ensureColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(balance_target)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	existing := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	alters := []struct{ col, ddl string }{
		{"user_id", `ALTER TABLE balance_target ADD COLUMN user_id INTEGER NOT NULL DEFAULT 0`},
		{"contact_type", `ALTER TABLE balance_target ADD COLUMN contact_type TEXT NOT NULL DEFAULT ''`},
		{"contact", `ALTER TABLE balance_target ADD COLUMN contact TEXT NOT NULL DEFAULT ''`},
		{"invoice_type", `ALTER TABLE balance_target ADD COLUMN invoice_type TEXT NOT NULL DEFAULT ''`},
	}
	for _, a := range alters {
		if !existing[a.col] {
			if _, err := db.Exec(a.ddl); err != nil {
				return fmt.Errorf("add column %s: %w", a.col, err)
			}
		}
	}
	return nil
}

// CreateTarget 新建监控站，created_at 用库端 strftime 秒级。
func (s *Store) CreateTarget(ctx context.Context, t Target) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO balance_target(name, base_url, sk, threshold, enabled, created_at, user_id, contact_type, contact, invoice_type)
		 VALUES(?, ?, ?, ?, ?, strftime('%s','now'), ?, ?, ?, ?)`,
		t.Name, t.BaseURL, t.SK, t.Threshold, boolToInt(t.Enabled),
		t.UserID, t.ContactType, t.Contact, t.InvoiceType)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetTarget 按 id 取监控站，不存在返回 sql.ErrNoRows。
func (s *Store) GetTarget(ctx context.Context, id int64) (Target, error) {
	var t Target
	var enabled int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, base_url, sk, threshold, enabled, created_at, user_id, contact_type, contact, invoice_type
		 FROM balance_target WHERE id = ?`, id).
		Scan(&t.ID, &t.Name, &t.BaseURL, &t.SK, &t.Threshold, &enabled, &t.CreatedAt,
			&t.UserID, &t.ContactType, &t.Contact, &t.InvoiceType)
	t.Enabled = enabled != 0
	return t, err
}

// UpdateTarget 更新监控站可变字段（不动 created_at）。
func (s *Store) UpdateTarget(ctx context.Context, t Target) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE balance_target SET name=?, base_url=?, sk=?, threshold=?, enabled=?,
		 user_id=?, contact_type=?, contact=?, invoice_type=? WHERE id=?`,
		t.Name, t.BaseURL, t.SK, t.Threshold, boolToInt(t.Enabled),
		t.UserID, t.ContactType, t.Contact, t.InvoiceType, t.ID)
	return err
}

// DeleteTarget 删除监控站。
func (s *Store) DeleteTarget(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM balance_target WHERE id=?`, id)
	return err
}

// ListEnabledTargets 列出启用的监控站（供 poll job）。
func (s *Store) ListEnabledTargets(ctx context.Context) ([]Target, error) {
	return s.queryTargets(ctx, `SELECT id, name, base_url, sk, threshold, enabled, created_at, user_id, contact_type, contact, invoice_type
		FROM balance_target WHERE enabled = 1 ORDER BY id`)
}

// ListAllTargets 列出全部监控站（供前台列表）。
func (s *Store) ListAllTargets(ctx context.Context) ([]Target, error) {
	return s.queryTargets(ctx, `SELECT id, name, base_url, sk, threshold, enabled, created_at, user_id, contact_type, contact, invoice_type
		FROM balance_target ORDER BY id`)
}

func (s *Store) queryTargets(ctx context.Context, q string, args ...any) ([]Target, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Target
	for rows.Next() {
		var t Target
		var enabled int
		if err := rows.Scan(&t.ID, &t.Name, &t.BaseURL, &t.SK, &t.Threshold, &enabled, &t.CreatedAt,
			&t.UserID, &t.ContactType, &t.Contact, &t.InvoiceType); err != nil {
			return nil, err
		}
		t.Enabled = enabled != 0
		out = append(out, t)
	}
	return out, rows.Err()
}

// InsertHistory 写一条采集点。
func (s *Store) InsertHistory(ctx context.Context, p HistoryPoint) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO balance_history(target_id, balance, ok, err_msg, checked_at)
		 VALUES(?, ?, ?, ?, ?)`,
		p.TargetID, p.Balance, boolToInt(p.OK), p.ErrMsg, p.CheckedAt)
	return err
}

// HistorySince 取某 target 自 sinceSec 起的成功采集点（升序），供消耗计算与趋势。
func (s *Store) HistorySince(ctx context.Context, targetID, sinceSec int64) ([]HistoryPoint, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, target_id, balance, ok, err_msg, checked_at FROM balance_history
		 WHERE target_id = ? AND checked_at >= ? AND ok = 1 ORDER BY checked_at ASC`,
		targetID, sinceSec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanHistory(rows)
}

// LastSuccess 取某 target 最近一条成功采集点；无则返回 (zero, false)。
func (s *Store) LastSuccess(ctx context.Context, targetID int64) (HistoryPoint, bool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, target_id, balance, ok, err_msg, checked_at FROM balance_history
		 WHERE target_id = ? AND ok = 1 ORDER BY checked_at DESC, id DESC LIMIT 1`,
		targetID)
	if err != nil {
		return HistoryPoint{}, false, err
	}
	defer rows.Close()
	pts, err := scanHistory(rows)
	if err != nil {
		return HistoryPoint{}, false, err
	}
	if len(pts) == 0 {
		return HistoryPoint{}, false, nil
	}
	return pts[0], true, nil
}

func scanHistory(rows *sql.Rows) ([]HistoryPoint, error) {
	var out []HistoryPoint
	for rows.Next() {
		var p HistoryPoint
		var ok int
		var msg sql.NullString
		if err := rows.Scan(&p.ID, &p.TargetID, &p.Balance, &ok, &msg, &p.CheckedAt); err != nil {
			return nil, err
		}
		p.OK, p.ErrMsg = ok != 0, msg.String
		out = append(out, p)
	}
	return out, rows.Err()
}

// PurgeHistoryBefore 删除 beforeSec 之前的原始点（7d 滚动清理）。
func (s *Store) PurgeHistoryBefore(ctx context.Context, beforeSec int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM balance_history WHERE checked_at < ?`, beforeSec)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UpsertDaily 写入/覆盖某 target 某日的聚合行（by target_id+date）。
func (s *Store) UpsertDaily(ctx context.Context, targetID int64, date string, r ConsumeResult) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO balance_daily(target_id, date, open_balance, close_balance, consumed, recharged, min_balance)
		 VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(target_id, date) DO UPDATE SET
		   open_balance=excluded.open_balance, close_balance=excluded.close_balance,
		   consumed=excluded.consumed, recharged=excluded.recharged, min_balance=excluded.min_balance`,
		targetID, date, r.OpenBalance, r.CloseBalance, r.Consumed, r.Recharged, r.MinBalance)
	return err
}

// DailyRow 是 balance_daily 的一行（供 handler 趋势与日均）。
type DailyRow struct {
	Date         string
	OpenBalance  float64
	CloseBalance float64
	Consumed     float64
	Recharged    float64
	MinBalance   float64
}

// DailySince 取某 target 自 fromDate 起的日聚合行（升序）。
func (s *Store) DailySince(ctx context.Context, targetID int64, fromDate string) ([]DailyRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT date, open_balance, close_balance, consumed, recharged, min_balance
		 FROM balance_daily WHERE target_id = ? AND date >= ? ORDER BY date ASC`,
		targetID, fromDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DailyRow
	for rows.Next() {
		var d DailyRow
		if err := rows.Scan(&d.Date, &d.OpenBalance, &d.CloseBalance, &d.Consumed, &d.Recharged, &d.MinBalance); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
