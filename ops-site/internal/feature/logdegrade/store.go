package logdegrade

import (
	"context"
	"database/sql"
)

// Store 封装 logdegrade 本地库操作。
type Store struct{ db *sql.DB }

// NewStore 构造 Store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// ruleCols 是 degradation_rule 的统一列清单，供 Get/queryRules 复用，避免列漂移。
const ruleCols = `id, name, type, channel_id, fail_count, window_sec, window_count, action, enabled, status_codes, message_regex, priority, station_id, channel_ids, min_samples, fail_rate_bp, recover_enabled, recover_windows, created_at`

// scanRule 从 *sql.Row/*sql.Rows 扫描一行 Rule，统一列顺序与 bool 转换。
func scanRule(sc interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	var enabled, recover int
	err := sc.Scan(&r.ID, &r.Name, &r.Type, &r.ChannelID, &r.FailCount, &r.WindowSec, &r.WindowCount,
		&r.Action, &enabled, &r.StatusCodes, &r.MessageRegex, &r.Priority,
		&r.StationID, &r.ChannelIDs, &r.MinSamples, &r.FailRateBp, &recover, &r.RecoverWindows, &r.CreatedAt)
	r.Enabled = enabled != 0
	r.RecoverEnabled = recover != 0
	return r, err
}

// CreateRule 新建规则。
func (s *Store) CreateRule(ctx context.Context, r Rule) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO degradation_rule(name, type, channel_id, fail_count, window_sec, window_count, action, enabled, status_codes, message_regex, priority, station_id, channel_ids, min_samples, fail_rate_bp, recover_enabled, recover_windows, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, strftime('%s','now'))`,
		r.Name, r.Type, r.ChannelID, r.FailCount, r.WindowSec, r.WindowCount, r.Action, boolToInt(r.Enabled),
		r.StatusCodes, r.MessageRegex, r.Priority,
		r.StationID, r.ChannelIDs, r.MinSamples, r.FailRateBp, boolToInt(r.RecoverEnabled), r.RecoverWindows)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetRule 按 id 取规则。
func (s *Store) GetRule(ctx context.Context, id int64) (Rule, error) {
	return scanRule(s.db.QueryRowContext(ctx, "SELECT "+ruleCols+" FROM degradation_rule WHERE id = ?", id))
}

// UpdateRule 更新规则可变字段。
func (s *Store) UpdateRule(ctx context.Context, r Rule) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE degradation_rule SET name=?, type=?, channel_id=?, fail_count=?, window_sec=?, window_count=?, action=?, enabled=?, status_codes=?, message_regex=?, priority=?, station_id=?, channel_ids=?, min_samples=?, fail_rate_bp=?, recover_enabled=?, recover_windows=?
		 WHERE id=?`,
		r.Name, r.Type, r.ChannelID, r.FailCount, r.WindowSec, r.WindowCount, r.Action, boolToInt(r.Enabled),
		r.StatusCodes, r.MessageRegex, r.Priority,
		r.StationID, r.ChannelIDs, r.MinSamples, r.FailRateBp, boolToInt(r.RecoverEnabled), r.RecoverWindows, r.ID)
	return err
}

// DeleteRule 删除规则。
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM degradation_rule WHERE id=?`, id)
	return err
}

// ListEnabledRules 列出启用规则（供 job 评估）。按 priority 升序，先命中先执行。
func (s *Store) ListEnabledRules(ctx context.Context) ([]Rule, error) {
	return s.queryRules(ctx, "SELECT "+ruleCols+" FROM degradation_rule WHERE enabled = 1 ORDER BY priority ASC, id ASC")
}

// ListAllRules 列出全部规则（供前台）。
func (s *Store) ListAllRules(ctx context.Context) ([]Rule, error) {
	return s.queryRules(ctx, "SELECT "+ruleCols+" FROM degradation_rule ORDER BY priority ASC, id ASC")
}

func (s *Store) queryRules(ctx context.Context, q string, args ...any) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertEvent 写一条降级事件。
func (s *Store) InsertEvent(ctx context.Context, e Event) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO degrade_event(rule_id, rule_name, channel_id, action, threshold, actual_value, detail_json, station_id, kind, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.RuleID, e.RuleName, e.ChannelID, e.Action, e.Threshold, e.ActualValue, e.DetailJSON,
		e.StationID, defaultKind(e.Kind), e.CreatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// defaultKind 空 kind 兜底为 degrade。
func defaultKind(k string) string {
	if k == "" {
		return EventKindDegrade
	}
	return k
}

// HasRecentEvent 去重：判断 (ruleID, stationID, channelID) 在 sinceSec 之后是否已有降级事件。
// 用于避免同一规则对同一站点+渠道在冷却期内重复告警/禁用。
func (s *Store) HasRecentEvent(ctx context.Context, ruleID int64, stationID string, channelID, sinceSec int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM degrade_event WHERE rule_id=? AND station_id=? AND channel_id=? AND kind=? AND created_at >= ?`,
		ruleID, stationID, channelID, EventKindDegrade, sinceSec).Scan(&n)
	return n > 0, err
}

// ListEvents 取最近 limit 条事件（倒序），供前台。
func (s *Store) ListEvents(ctx context.Context, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, rule_id, rule_name, channel_id, action, threshold, actual_value, detail_json, station_id, kind, created_at
		 FROM degrade_event ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var detail sql.NullString
		if err := rows.Scan(&e.ID, &e.RuleID, &e.RuleName, &e.ChannelID, &e.Action, &e.Threshold, &e.ActualValue, &detail,
			&e.StationID, &e.Kind, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.DetailJSON = detail.String
		out = append(out, e)
	}
	return out, rows.Err()
}

// DegradeState 是一个被降级渠道的恢复状态机行。
type DegradeState struct {
	RuleID         int64
	StationID      string
	ChannelID      int64
	State          string // degraded | recovering
	HealthyWindows int
	DegradedAt     int64
	UpdatedAt      int64
}

// UpsertState 插入或更新恢复状态（按主键 rule_id+station_id+channel_id）。
func (s *Store) UpsertState(ctx context.Context, st DegradeState) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO degrade_state(rule_id, station_id, channel_id, state, healthy_windows, degraded_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(rule_id, station_id, channel_id)
		 DO UPDATE SET state=excluded.state, healthy_windows=excluded.healthy_windows, updated_at=excluded.updated_at`,
		st.RuleID, st.StationID, st.ChannelID, st.State, st.HealthyWindows, st.DegradedAt, st.UpdatedAt)
	return err
}

// ListStates 列出全部恢复状态行（供恢复扫描遍历）。
func (s *Store) ListStates(ctx context.Context) ([]DegradeState, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT rule_id, station_id, channel_id, state, healthy_windows, degraded_at, updated_at FROM degrade_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DegradeState
	for rows.Next() {
		var st DegradeState
		if err := rows.Scan(&st.RuleID, &st.StationID, &st.ChannelID, &st.State,
			&st.HealthyWindows, &st.DegradedAt, &st.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// DeleteState 删除一条恢复状态（渠道恢复后调用）。
func (s *Store) DeleteState(ctx context.Context, ruleID int64, stationID string, channelID int64) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM degrade_state WHERE rule_id=? AND station_id=? AND channel_id=?`,
		ruleID, stationID, channelID)
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
