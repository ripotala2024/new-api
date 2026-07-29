package userbalance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Store 封装 userbalance 本地库读写（站点配置 / 名单 / 告警态）。
type Store struct {
	db *sql.DB
}

// NewStore 构造 store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// ApplyMigrations 逐条执行 DDL，容忍 ADD COLUMN 的 duplicate column 幂等错误。
// 生产路径由 localstore.DB 做同样容错；此函数供测试等不经 localstore 的调用方复用同一契约。
func ApplyMigrations(db *sql.DB) error {
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			if isDuplicateColumn(err) {
				continue
			}
			return err
		}
	}
	return nil
}

func isDuplicateColumn(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate column")
}

// GetStationConfig 取站点默认阈值配置。无记录时返回零值 config + nil error（视为未配阈值）。
func (s *Store) GetStationConfig(ctx context.Context, stationID string) (StationConfig, error) {
	cfg := StationConfig{StationID: stationID}
	err := s.db.QueryRowContext(ctx,
		`SELECT station_id, CAST(user_threshold AS INTEGER), CAST(token_threshold AS INTEGER), expiry_days, updated_at
		 FROM ub_station_config WHERE station_id=?`, stationID).
		Scan(&cfg.StationID, &cfg.UserThreshold, &cfg.TokenThreshold, &cfg.ExpiryDays, &cfg.UpdatedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return StationConfig{}, err
	}
	return cfg, nil
}

// UpsertStationConfig 写入/更新站点默认阈值配置。
func (s *Store) UpsertStationConfig(ctx context.Context, c StationConfig) error {
	if c.StationID == "" {
		return fmt.Errorf("station_id 不能为空")
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ub_station_config(station_id, user_threshold, token_threshold, expiry_days, updated_at)
		 VALUES(?, ?, ?, ?, ?)
		 ON CONFLICT(station_id) DO UPDATE SET
		   user_threshold=excluded.user_threshold, token_threshold=excluded.token_threshold,
		   expiry_days=excluded.expiry_days, updated_at=excluded.updated_at`,
		c.StationID, c.UserThreshold, c.TokenThreshold, c.ExpiryDays, time.Now().Unix())
	return err
}

// ListWatches 列出某站点的名单；stationID 为空时列出全部站点（供 job 一次拉齐）。
func (s *Store) ListWatches(ctx context.Context, stationID string) ([]Watch, error) {
	q := `SELECT id, station_id, kind, object_id, object_name, owner, CAST(threshold AS INTEGER), expiry_days, enabled, created_at
	      FROM ub_watch`
	var args []any
	if stationID != "" {
		q += ` WHERE station_id=?`
		args = append(args, stationID)
	}
	q += ` ORDER BY station_id, kind, object_name`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Watch
	for rows.Next() {
		var w Watch
		var enabled int
		if err := rows.Scan(&w.ID, &w.StationID, &w.Kind, &w.ObjectID, &w.ObjectName,
			&w.Owner, &w.Threshold, &w.ExpiryDays, &enabled, &w.CreatedAt); err != nil {
			return nil, err
		}
		w.Enabled = enabled == 1
		out = append(out, w)
	}
	return out, rows.Err()
}

// UpsertWatch 加入/更新名单（按 station+kind+object_id 唯一）。返回该条 id。
func (s *Store) UpsertWatch(ctx context.Context, w Watch) (int64, error) {
	if w.StationID == "" {
		return 0, fmt.Errorf("station_id 不能为空")
	}
	if w.Kind != KindUser && w.Kind != KindToken {
		return 0, fmt.Errorf("kind 必须为 user 或 token，收到 %q", w.Kind)
	}
	enabled := 0
	if w.Enabled {
		enabled = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ub_watch(station_id, kind, object_id, object_name, owner, threshold, expiry_days, enabled, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(station_id, kind, object_id) DO UPDATE SET
		   object_name=excluded.object_name, owner=excluded.owner,
		   threshold=excluded.threshold, expiry_days=excluded.expiry_days, enabled=excluded.enabled`,
		w.StationID, w.Kind, w.ObjectID, w.ObjectName, w.Owner,
		w.Threshold, w.ExpiryDays, enabled, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRowContext(ctx,
		`SELECT id FROM ub_watch WHERE station_id=? AND kind=? AND object_id=?`,
		w.StationID, w.Kind, w.ObjectID).Scan(&id)
	return id, err
}

// UpdateWatch 按 id 改覆盖阈值 / 临期天数 / 启停。
func (s *Store) UpdateWatch(ctx context.Context, id int64, threshold int64, expiryDays int, enabled bool) error {
	e := 0
	if enabled {
		e = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE ub_watch SET threshold=?, expiry_days=?, enabled=? WHERE id=?`,
		threshold, expiryDays, e, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("名单条目 %d 不存在", id)
	}
	return nil
}

// DeleteWatch 按 id 移出名单，并连带清掉其告警态（避免重新加入时被旧态压掉首轮告警）。
// GetWatchStation 取某名单条目所属站点 id，供 handler 换算显示货币阈值。
// 无记录返回空串 + found=false。
func (s *Store) GetWatchStation(ctx context.Context, id int64) (string, bool, error) {
	var stationID string
	err := s.db.QueryRowContext(ctx,
		`SELECT station_id FROM ub_watch WHERE id=?`, id).Scan(&stationID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return stationID, true, nil
}

func (s *Store) DeleteWatch(ctx context.Context, id int64) error {
	var stationID, kind string
	var objectID int64
	err := s.db.QueryRowContext(ctx,
		`SELECT station_id, kind, object_id FROM ub_watch WHERE id=?`, id).
		Scan(&stationID, &kind, &objectID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("名单条目 %d 不存在", id)
	}
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM ub_watch WHERE id=?`, id); err != nil {
		return err
	}
	// 连带清收敛状态与采集记录：留着收敛状态会让重新加入时被旧的 sent_count 压住首报。
	for _, q := range []string{
		`DELETE FROM ub_alert_state WHERE station_id=? AND kind=? AND object_id=?`,
		`DELETE FROM ub_check WHERE station_id=? AND kind=? AND object_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, q, stationID, kind, objectID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetAlertState 读单条收敛状态；第二返回值 false 表示无记录（=可首报）。
func (s *Store) GetAlertState(ctx context.Context, k stateKey, alertType string) (AlertState, bool, error) {
	var st AlertState
	var acked int
	err := s.db.QueryRowContext(ctx,
		`SELECT station_id, kind, object_id, alert_type, first_at, last_at, sent_count, acked, detail
		 FROM ub_alert_state WHERE station_id=? AND kind=? AND object_id=? AND alert_type=?`,
		k.StationID, k.Kind, k.ObjectID, alertType).
		Scan(&st.StationID, &st.Kind, &st.ObjectID, &st.AlertType,
			&st.FirstAt, &st.LastAt, &st.SentCount, &acked, &st.Detail)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AlertState{}, false, nil
		}
		return AlertState{}, false, err
	}
	st.Acked = acked == 1
	return st, true, nil
}

// UpsertAlertState 插入或整行覆盖一条收敛状态。
func (s *Store) UpsertAlertState(ctx context.Context, st AlertState) error {
	acked := 0
	if st.Acked {
		acked = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ub_alert_state(station_id, kind, object_id, alert_type,
		     first_at, last_at, sent_count, acked, detail)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(station_id, kind, object_id, alert_type) DO UPDATE SET
		   first_at=excluded.first_at, last_at=excluded.last_at,
		   sent_count=excluded.sent_count, acked=excluded.acked, detail=excluded.detail`,
		st.StationID, st.Kind, st.ObjectID, st.AlertType,
		st.FirstAt, st.LastAt, st.SentCount, acked, st.Detail)
	return err
}

// DeleteAlertState 删除一条收敛状态（条件消失自动重置，下次触发重新走 1→2→3）。
func (s *Store) DeleteAlertState(ctx context.Context, k stateKey, alertType string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM ub_alert_state WHERE station_id=? AND kind=? AND object_id=? AND alert_type=?`,
		k.StationID, k.Kind, k.ObjectID, alertType)
	return err
}

// AckAlertStates 把某对象全部活跃告警置为已确认（人工提前静默）。
func (s *Store) AckAlertStates(ctx context.Context, k stateKey) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE ub_alert_state SET acked=1 WHERE station_id=? AND kind=? AND object_id=?`,
		k.StationID, k.Kind, k.ObjectID)
	return err
}

// ListAlertStates 列出收敛状态，按 (对象键, 告警类型) 索引返回供批量比对。
// stationID 为空时取全部站点。
func (s *Store) ListAlertStates(ctx context.Context, stationID string) (map[alertKey]AlertState, error) {
	q := `SELECT station_id, kind, object_id, alert_type, first_at, last_at, sent_count, acked, detail
	      FROM ub_alert_state`
	var args []any
	if stationID != "" {
		q += ` WHERE station_id=?`
		args = append(args, stationID)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[alertKey]AlertState{}
	for rows.Next() {
		var st AlertState
		var acked int
		if err := rows.Scan(&st.StationID, &st.Kind, &st.ObjectID, &st.AlertType,
			&st.FirstAt, &st.LastAt, &st.SentCount, &acked, &st.Detail); err != nil {
			return nil, err
		}
		st.Acked = acked == 1
		out[alertKey{stateKey{st.StationID, st.Kind, st.ObjectID}, st.AlertType}] = st
	}
	return out, rows.Err()
}

// UpsertCheck 记录一次采集结果（与收敛状态解耦，收敛记录被删也不影响页面展示）。
func (s *Store) UpsertCheck(ctx context.Context, c CheckResult) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ub_check(station_id, kind, object_id, balance, state, checked_at)
		 VALUES(?, ?, ?, ?, ?, ?)
		 ON CONFLICT(station_id, kind, object_id) DO UPDATE SET
		   balance=excluded.balance, state=excluded.state, checked_at=excluded.checked_at`,
		c.StationID, c.Kind, c.ObjectID, c.Balance, c.State, c.CheckedAt)
	return err
}

// ListChecks 列出最近采集结果，按对象键索引。stationID 为空时取全部站点。
func (s *Store) ListChecks(ctx context.Context, stationID string) (map[stateKey]CheckResult, error) {
	q := `SELECT station_id, kind, object_id, CAST(balance AS INTEGER), state, checked_at FROM ub_check`
	var args []any
	if stationID != "" {
		q += ` WHERE station_id=?`
		args = append(args, stationID)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[stateKey]CheckResult{}
	for rows.Next() {
		var c CheckResult
		if err := rows.Scan(&c.StationID, &c.Kind, &c.ObjectID, &c.Balance, &c.State, &c.CheckedAt); err != nil {
			return nil, err
		}
		out[stateKey{c.StationID, c.Kind, c.ObjectID}] = c
	}
	return out, rows.Err()
}

// stateKey 是监控对象的复合键。
type stateKey struct {
	StationID string
	Kind      string
	ObjectID  int64
}

// alertKey 是 (对象, 告警类型) 的复合键。
type alertKey struct {
	Obj       stateKey
	AlertType string
}
