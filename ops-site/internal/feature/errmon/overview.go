package errmon

// 列表页统计概览：KPI 计数。趋势折线与状态码分布图已移除——
// 报错事件的处置靠列表逐条看，两张图既不驱动决策又要为分档统计付出维护成本。
// 与 store.go 分离以控制单文件规模，共用同一 *Store。

import (
	"context"
	"strings"
)

// Overview 是列表页顶部的 KPI 概览。
type Overview struct {
	Unhandled int64 `json:"unhandled"`  // 未处理事件数
	TodayNew  int64 `json:"today_new"`  // 今日新建事件数
	AffCalls  int64 `json:"aff_calls"`  // 未处理事件影响的去重调用数（request_id）
	AffUsers  int64 `json:"aff_users"`  // 未处理事件影响的去重用户数
	AffTokens int64 `json:"aff_tokens"` // 未处理事件影响的去重令牌数
}

// GetOverview 聚合列表页 KPI。station 为空表示全部业务站。
func (s *Store) GetOverview(ctx context.Context, stationID string, nowSec int64) (Overview, error) {
	var ov Overview

	stCond, stArgs := "", []any{}
	if stationID != "" {
		stCond, stArgs = " AND station_id=?", []any{stationID}
	}

	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_event WHERE status=?`+stCond,
		append([]any{StatusUnhandled}, stArgs...)...).Scan(&ov.Unhandled); err != nil {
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
	// 空串/0 不计入，避免把上游缺字段算成一个受影响对象。
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT CASE WHEN l.request_id <> '' THEN l.request_id END),
		        COUNT(DISTINCT CASE WHEN l.username   <> '' THEN l.username   END),
		        COUNT(DISTINCT CASE WHEN l.token_id   <> 0  THEN l.token_id   END)
		   FROM error_log l JOIN error_event e ON e.id=l.event_id
		  WHERE e.status=?`+strings.ReplaceAll(stCond, "station_id", "l.station_id"),
		append([]any{StatusUnhandled}, stArgs...)...).
		Scan(&ov.AffCalls, &ov.AffUsers, &ov.AffTokens); err != nil {
		return ov, err
	}
	return ov, nil
}
