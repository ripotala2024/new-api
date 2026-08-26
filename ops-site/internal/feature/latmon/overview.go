package latmon

import (
	"context"
	"database/sql"
	"errors"
)

// Overview 是页面顶部 KPI 卡的数据。
type Overview struct {
	Unhandled int64 `json:"unhandled"`  // 未处理事件数
	TodayNew  int64 `json:"today_new"`  // 今日零点起新建事件数
	HitCalls  int64 `json:"hit_calls"`  // 未处理事件累计命中调用数
	MaxLatMs  int64 `json:"max_lat_ms"` // 未处理事件中的最大延迟
	Users     int64 `json:"users"`      // 未处理事件跨事件去重用户数
}

// LoadOverview 统计未处理事件的规模。除今日新增外都限定在未处理范围内：
// 已处置事件的历史数字会让「现在有多严重」这个判断失真。
func (s *Store) LoadOverview(ctx context.Context, todayStartSec int64) (Overview, error) {
	var ov Overview

	var (
		hitCalls sql.NullInt64
		maxLat   sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*), SUM(hit_count), MAX(max_latency_ms)
		   FROM lat_event WHERE status=?`, StatusUnhandled).
		Scan(&ov.Unhandled, &hitCalls, &maxLat)
	if err != nil {
		return Overview{}, err
	}
	ov.HitCalls = hitCalls.Int64
	ov.MaxLatMs = maxLat.Int64

	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM lat_event WHERE created_at>=?`, todayStartSec).
		Scan(&ov.TodayNew); err != nil {
		return Overview{}, err
	}

	// 跨事件去重用户：同一用户在多个慢渠道上受影响只算一人。
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT sp.username)
		   FROM lat_sample sp
		   JOIN lat_event ev ON ev.id = sp.event_id
		  WHERE ev.status=? AND sp.username<>''`, StatusUnhandled).
		Scan(&ov.Users); err != nil {
		return Overview{}, err
	}
	return ov, nil
}

// --- 告警收敛状态 ---

// GetAlertState 读某事件的告警收敛状态；found=false 表示尚未发过。
func (s *Store) GetAlertState(ctx context.Context, eventID int64) (AlertState, bool, error) {
	var (
		st    AlertState
		acked int
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT event_id, first_at, last_at, sent_count, acked
		   FROM lat_alert_state WHERE event_id=?`, eventID).
		Scan(&st.EventID, &st.FirstAt, &st.LastAt, &st.SentCount, &acked)
	if errors.Is(err, sql.ErrNoRows) {
		return AlertState{}, false, nil
	}
	if err != nil {
		return AlertState{}, false, err
	}
	st.Acked = acked != 0
	return st, true, nil
}

// UpsertAlertState 写入告警收敛状态。
func (s *Store) UpsertAlertState(ctx context.Context, st AlertState) error {
	acked := 0
	if st.Acked {
		acked = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO lat_alert_state(event_id, first_at, last_at, sent_count, acked)
		 VALUES (?,?,?,?,?)
		 ON CONFLICT(event_id) DO UPDATE SET
			first_at=excluded.first_at,
			last_at=excluded.last_at,
			sent_count=excluded.sent_count,
			acked=excluded.acked`,
		st.EventID, st.FirstAt, st.LastAt, st.SentCount, acked)
	return err
}

// DeleteAlertState 删除收敛记录 = 重置，下次再触发重新走 1→2→3。
func (s *Store) DeleteAlertState(ctx context.Context, eventID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM lat_alert_state WHERE event_id=?`, eventID)
	return err
}
