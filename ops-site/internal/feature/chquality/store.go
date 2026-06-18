package chquality

import (
	"context"
	"database/sql"
)

// DashboardReader 读 dashboard 库的 channel_daily（只读薄封装，不耦合 dashboard.Store）。
type DashboardReader struct{ db *sql.DB }

// NewDashboardReader 包装 dashboard 本地库句柄。db 可为 nil（降级时返回空结果）。
func NewDashboardReader(db *sql.DB) *DashboardReader { return &DashboardReader{db: db} }

// AggregateDailyByChannel 读 channel_daily [from,to) 并按渠道 SUM，返回 cid→{calls,errors}。
func (r *DashboardReader) AggregateDailyByChannel(ctx context.Context, from, to int64) (map[int64][2]int64, error) {
	m := map[int64][2]int64{}
	if r == nil || r.db == nil {
		return m, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT channel_id, SUM(calls), SUM(errors) FROM channel_daily
		 WHERE day >= ? AND day < ? GROUP BY channel_id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, calls, errs int64
		if err := rows.Scan(&cid, &calls, &errs); err != nil {
			return nil, err
		}
		m[cid] = [2]int64{calls, errs}
	}
	return m, rows.Err()
}

// DailyByChannelID 读单渠道 [from,to) 的按天序列（trend 钻取用）。
func (r *DashboardReader) DailyByChannelID(ctx context.Context, channelID, from, to int64) ([]TrendPoint, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT day, calls, errors FROM channel_daily
		 WHERE channel_id=? AND day >= ? AND day < ? ORDER BY day`, channelID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrendPoint
	for rows.Next() {
		var p TrendPoint
		if err := rows.Scan(&p.Day, &p.Calls, &p.Errors); err != nil {
			return nil, err
		}
		p.ErrorRate = errorRate(p.Errors, p.Calls)
		out = append(out, p)
	}
	return out, rows.Err()
}

// EventReader 读 logdegrade degrade_event（只读，不耦合 logdegrade.Store）。
type EventReader struct{ db *sql.DB }

// NewEventReader 包装 logdegrade 本地库句柄。db 可为 nil。
func NewEventReader(db *sql.DB) *EventReader { return &EventReader{db: db} }

// ByChannel 取某渠道最近 limit 条降级事件，按时间降序。
func (r *EventReader) ByChannel(ctx context.Context, channelID int64, limit int) ([]ChannelEvent, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT rule_name, action, threshold, actual_value, created_at
		 FROM degrade_event WHERE channel_id=? ORDER BY created_at DESC, id DESC LIMIT ?`,
		channelID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelEvent
	for rows.Next() {
		var e ChannelEvent
		if err := rows.Scan(&e.RuleName, &e.Action, &e.Threshold, &e.ActualValue, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
