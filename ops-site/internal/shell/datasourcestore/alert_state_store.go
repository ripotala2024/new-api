// alert_state_store.go 提供告警收敛状态（alert_state 表）的行级读写。
// 收敛规则本身在 datasource.alertGate；本文件只管持久化。
package datasourcestore

import (
	"context"
	"database/sql"
	"errors"
)

// AlertState 是一条 (站点, 告警类型) 的收敛状态：已发次数、时间与人工确认位。
type AlertState struct {
	TargetID  int64
	AlertType string // balance | query_failed | captcha | auth_expired
	FirstAt   int64  // 本轮首报时刻（秒）
	LastAt    int64  // 最近一次实际发送时刻（秒）
	SentCount int    // 已发送次数 1..3
	Acked     bool   // 人工确认静默
}

// GetAlertState 读单条收敛状态；第二返回值 false 表示无记录。
func (s *Store) GetAlertState(ctx context.Context, targetID int64, alertType string) (AlertState, bool, error) {
	var st AlertState
	var acked int
	err := s.db.QueryRowContext(ctx,
		`SELECT target_id, alert_type, first_at, last_at, sent_count, acked
		 FROM alert_state WHERE target_id=? AND alert_type=?`, targetID, alertType).
		Scan(&st.TargetID, &st.AlertType, &st.FirstAt, &st.LastAt, &st.SentCount, &acked)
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
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO alert_state (target_id, alert_type, first_at, last_at, sent_count, acked)
		 VALUES (?,?,?,?,?,?)
		 ON CONFLICT(target_id, alert_type) DO UPDATE SET
		   first_at=excluded.first_at, last_at=excluded.last_at,
		   sent_count=excluded.sent_count, acked=excluded.acked`,
		st.TargetID, st.AlertType, st.FirstAt, st.LastAt, st.SentCount, boolToInt(st.Acked))
	return err
}

// DeleteAlertState 删除一条收敛状态（条件消失自动重置）。
func (s *Store) DeleteAlertState(ctx context.Context, targetID int64, alertType string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM alert_state WHERE target_id=? AND alert_type=?`, targetID, alertType)
	return err
}

// AckAlertStates 把站点全部活跃告警置为已确认（提前静默）。
func (s *Store) AckAlertStates(ctx context.Context, targetID int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE alert_state SET acked=1 WHERE target_id=?`, targetID)
	return err
}

// ListAlertStates 列出站点全部收敛状态（供 List 接口带出告警摘要）。
func (s *Store) ListAlertStates(ctx context.Context, targetID int64) ([]AlertState, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT target_id, alert_type, first_at, last_at, sent_count, acked
		 FROM alert_state WHERE target_id=? ORDER BY alert_type`, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlertState
	for rows.Next() {
		var st AlertState
		var acked int
		if err := rows.Scan(&st.TargetID, &st.AlertType, &st.FirstAt, &st.LastAt, &st.SentCount, &acked); err != nil {
			return nil, err
		}
		st.Acked = acked == 1
		out = append(out, st)
	}
	return out, rows.Err()
}
