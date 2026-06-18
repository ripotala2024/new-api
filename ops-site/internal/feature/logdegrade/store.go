package logdegrade

import (
	"context"
	"database/sql"
)

// Store 封装 logdegrade 本地库操作。
type Store struct{ db *sql.DB }

// NewStore 构造 Store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// CreateRule 新建规则。
func (s *Store) CreateRule(ctx context.Context, r Rule) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO degradation_rule(name, type, channel_id, fail_count, window_sec, window_count, action, enabled, status_codes, message_regex, priority, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, strftime('%s','now'))`,
		r.Name, r.Type, r.ChannelID, r.FailCount, r.WindowSec, r.WindowCount, r.Action, boolToInt(r.Enabled),
		r.StatusCodes, r.MessageRegex, r.Priority)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetRule 按 id 取规则。
func (s *Store) GetRule(ctx context.Context, id int64) (Rule, error) {
	var r Rule
	var enabled int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, type, channel_id, fail_count, window_sec, window_count, action, enabled, status_codes, message_regex, priority, created_at
		 FROM degradation_rule WHERE id = ?`, id).
		Scan(&r.ID, &r.Name, &r.Type, &r.ChannelID, &r.FailCount, &r.WindowSec, &r.WindowCount, &r.Action, &enabled,
			&r.StatusCodes, &r.MessageRegex, &r.Priority, &r.CreatedAt)
	r.Enabled = enabled != 0
	return r, err
}

// UpdateRule 更新规则可变字段。
func (s *Store) UpdateRule(ctx context.Context, r Rule) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE degradation_rule SET name=?, type=?, channel_id=?, fail_count=?, window_sec=?, window_count=?, action=?, enabled=?, status_codes=?, message_regex=?, priority=?
		 WHERE id=?`,
		r.Name, r.Type, r.ChannelID, r.FailCount, r.WindowSec, r.WindowCount, r.Action, boolToInt(r.Enabled),
		r.StatusCodes, r.MessageRegex, r.Priority, r.ID)
	return err
}

// DeleteRule 删除规则。
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM degradation_rule WHERE id=?`, id)
	return err
}

// ListEnabledRules 列出启用规则（供 job 评估）。按 priority 升序，先命中先执行。
func (s *Store) ListEnabledRules(ctx context.Context) ([]Rule, error) {
	return s.queryRules(ctx, `SELECT id, name, type, channel_id, fail_count, window_sec, window_count, action, enabled, status_codes, message_regex, priority, created_at
		FROM degradation_rule WHERE enabled = 1 ORDER BY priority ASC, id ASC`)
}

// ListAllRules 列出全部规则（供前台）。
func (s *Store) ListAllRules(ctx context.Context) ([]Rule, error) {
	return s.queryRules(ctx, `SELECT id, name, type, channel_id, fail_count, window_sec, window_count, action, enabled, status_codes, message_regex, priority, created_at
		FROM degradation_rule ORDER BY priority ASC, id ASC`)
}

func (s *Store) queryRules(ctx context.Context, q string, args ...any) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		var r Rule
		var enabled int
		if err := rows.Scan(&r.ID, &r.Name, &r.Type, &r.ChannelID, &r.FailCount, &r.WindowSec, &r.WindowCount, &r.Action, &enabled,
			&r.StatusCodes, &r.MessageRegex, &r.Priority, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Enabled = enabled != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertEvent 写一条降级事件。
func (s *Store) InsertEvent(ctx context.Context, e Event) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO degrade_event(rule_id, rule_name, channel_id, action, threshold, actual_value, detail_json, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		e.RuleID, e.RuleName, e.ChannelID, e.Action, e.Threshold, e.ActualValue, e.DetailJSON, e.CreatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// HasRecentEvent 去重：判断 (ruleID, channelID) 在 sinceSec 之后是否已有事件。
// 用于避免同一规则对同一渠道在冷却期内重复告警/禁用。
func (s *Store) HasRecentEvent(ctx context.Context, ruleID, channelID, sinceSec int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM degrade_event WHERE rule_id=? AND channel_id=? AND created_at >= ?`,
		ruleID, channelID, sinceSec).Scan(&n)
	return n > 0, err
}

// ListEvents 取最近 limit 条事件（倒序），供前台。
func (s *Store) ListEvents(ctx context.Context, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, rule_id, rule_name, channel_id, action, threshold, actual_value, detail_json, created_at
		 FROM degrade_event ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var detail sql.NullString
		if err := rows.Scan(&e.ID, &e.RuleID, &e.RuleName, &e.ChannelID, &e.Action, &e.Threshold, &e.ActualValue, &detail, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.DetailJSON = detail.String
		out = append(out, e)
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
