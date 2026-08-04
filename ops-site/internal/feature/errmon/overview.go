package errmon

// 列表页统计概览：KPI 计数、报错趋势分桶、状态码分布。
// 与 store.go 分离以控制单文件规模，共用同一 *Store。

import (
	"context"
	"database/sql"
	"strings"
)

// Overview 是列表页顶部的统计概览：KPI + 趋势 + 分布。
type Overview struct {
	Unhandled int64          `json:"unhandled"`  // 未处理事件数
	Public    int64          `json:"public"`     // 未处理中的公共故障档
	User      int64          `json:"user"`       // 未处理中的用户侧档
	TodayNew  int64          `json:"today_new"`  // 今日新建事件数
	AffUsers  int64          `json:"aff_users"`  // 未处理事件影响的去重用户数
	AffTokens int64          `json:"aff_tokens"` // 未处理事件影响的去重令牌数
	Trend     []TrendPoint   `json:"trend"`      // 报错日志时间分布
	CodeDist  []CodeDistItem `json:"code_dist"`  // 按状态码的事件分布
}

// TrendPoint 是趋势图上的一个时间桶。
type TrendPoint struct {
	TS     int64 `json:"ts"`     // 桶起始秒
	Public int64 `json:"public"` // 该桶内 5xx 报错日志数
	User   int64 `json:"user"`   // 该桶内其余报错日志数
}

// CodeDistItem 是状态码分布的一项。
type CodeDistItem struct {
	StatusCode int    `json:"status_code"`
	Kind       string `json:"kind"`
	Events     int64  `json:"events"`
	Logs       int64  `json:"logs"`
}

// GetOverview 聚合列表页统计。station 为空表示全部业务站。
// 趋势按 bucketSec 分桶，覆盖 [now-rangeSec, now]。
func (s *Store) GetOverview(ctx context.Context, stationID string, nowSec, rangeSec, bucketSec int64) (Overview, error) {
	var ov Overview
	if bucketSec <= 0 {
		bucketSec = 300
	}
	if rangeSec <= 0 {
		rangeSec = 6 * 3600
	}

	stCond, stArgs := "", []any{}
	if stationID != "" {
		stCond, stArgs = " AND station_id=?", []any{stationID}
	}

	// 未处理事件的档位计数。
	rows, err := s.db.QueryContext(ctx,
		`SELECT merge_kind, COUNT(*) FROM error_event
		  WHERE status=?`+stCond+` GROUP BY merge_kind`,
		append([]any{StatusUnhandled}, stArgs...)...)
	if err != nil {
		return ov, err
	}
	for rows.Next() {
		var kind string
		var n int64
		if err := rows.Scan(&kind, &n); err != nil {
			_ = rows.Close()
			return ov, err
		}
		ov.Unhandled += n
		if kind == KindPublic {
			ov.Public = n
		} else {
			ov.User = n
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return ov, err
	}

	// 今日新建事件（按本地零点）。
	dayStart := nowSec - (nowSec % 86400)
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_event WHERE created_at>=?`+stCond,
		append([]any{dayStart}, stArgs...)...).Scan(&ov.TodayNew); err != nil {
		return ov, err
	}

	// 未处理事件的去重影响面：跨事件去重，故直接对日志表按事件状态关联统计。
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT CASE WHEN l.username <> '' THEN l.username END),
		        COUNT(DISTINCT CASE WHEN l.token_id <> 0  THEN l.token_id END)
		   FROM error_log l JOIN error_event e ON e.id=l.event_id
		  WHERE e.status=?`+strings.ReplaceAll(stCond, "station_id", "l.station_id"),
		append([]any{StatusUnhandled}, stArgs...)...).Scan(&ov.AffUsers, &ov.AffTokens); err != nil {
		return ov, err
	}

	if ov.Trend, err = s.trend(ctx, stationID, nowSec, rangeSec, bucketSec); err != nil {
		return ov, err
	}
	if ov.CodeDist, err = s.codeDist(ctx, stationID); err != nil {
		return ov, err
	}
	return ov, nil
}

// trend 按固定桶宽统计报错日志的时间分布，公共故障（5xx）与用户侧分开计数
// （对齐原型「两条独立趋势线」的表达）。空桶补 0，保证前端 x 轴连续。
func (s *Store) trend(ctx context.Context, stationID string, nowSec, rangeSec, bucketSec int64) ([]TrendPoint, error) {
	from := nowSec - rangeSec
	args := []any{bucketSec, bucketSec, publicStatusFloor, from}
	q := `SELECT (created_at / ?) * ? AS bucket,
	             SUM(CASE WHEN status_code >= ? THEN 1 ELSE 0 END),
	             COUNT(*)
	        FROM error_log WHERE created_at >= ?`
	if stationID != "" {
		q += ` AND station_id=?`
		args = append(args, stationID)
	}
	q += ` GROUP BY bucket ORDER BY bucket`

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	hit := make(map[int64]TrendPoint)
	for rows.Next() {
		var bucket, pub, total int64
		if err := rows.Scan(&bucket, &pub, &total); err != nil {
			return nil, err
		}
		hit[bucket] = TrendPoint{TS: bucket, Public: pub, User: total - pub}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]TrendPoint, 0, rangeSec/bucketSec+1)
	for b := (from / bucketSec) * bucketSec; b <= nowSec; b += bucketSec {
		if p, ok := hit[b]; ok {
			out = append(out, p)
		} else {
			out = append(out, TrendPoint{TS: b})
		}
	}
	return out, nil
}

// codeDist 按状态码统计事件数与日志数，供分布图与快捷筛选。
func (s *Store) codeDist(ctx context.Context, stationID string) ([]CodeDistItem, error) {
	args := []any{}
	q := `SELECT status_code, merge_kind, COUNT(*), SUM(log_count)
	        FROM error_event WHERE 1=1`
	if stationID != "" {
		q += ` AND station_id=?`
		args = append(args, stationID)
	}
	q += ` GROUP BY status_code, merge_kind ORDER BY SUM(log_count) DESC`

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]CodeDistItem, 0, 8)
	for rows.Next() {
		var it CodeDistItem
		var logs sql.NullInt64
		if err := rows.Scan(&it.StatusCode, &it.Kind, &it.Events, &logs); err != nil {
			return nil, err
		}
		it.Logs = logs.Int64
		out = append(out, it)
	}
	return out, rows.Err()
}
