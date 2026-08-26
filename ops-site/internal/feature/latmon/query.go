package latmon

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// EventFilter 是事件列表的过滤条件。零值均表示不过滤。
type EventFilter struct {
	StationID string
	Status    string
	ChannelID int64
	ModelName string
	// StartSec/EndSec 按最近一次触发时刻（last_seen）筛。延迟事件关心的是
	// 「最近还在慢的是哪些」，不需要 errmon 那套存续期重叠语义。
	StartSec int64
	EndSec   int64
	// MinLatencyMs 按历史最大延迟下限筛，用于「只看慢过 60s 的」。
	MinLatencyMs int64
}

// eventCols 是事件表的固定选列，与 scanEvent 顺序严格对应。
const eventCols = `id, merge_key, station_id, channel_id, channel_name, model_name,
	threshold_ms, ratio_pct, sample_total, sample_hit, max_latency_ms,
	hit_count, stream_hits, nonstream_hits, first_seen, last_seen,
	status, resolution, handled_by, handled_at, created_at`

// where 把过滤条件编译成 SQL 片段与参数。
func (f EventFilter) where() (string, []any) {
	var (
		conds []string
		args  []any
	)
	if f.StationID != "" {
		conds = append(conds, "station_id=?")
		args = append(args, f.StationID)
	}
	if f.Status != "" {
		conds = append(conds, "status=?")
		args = append(args, f.Status)
	}
	if f.ChannelID > 0 {
		conds = append(conds, "channel_id=?")
		args = append(args, f.ChannelID)
	}
	if f.ModelName != "" {
		// 模型名走模糊匹配：线上模型名常带厂商前缀或版本后缀
		// （gpt-4o-2024-08-06、deepseek/deepseek-chat），要求全等
		// 等于逼使用者背全名。转义 LIKE 元字符，避免用户输入的 % _
		// 变成通配符导致筛选范围失控。
		conds = append(conds, `model_name LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(f.ModelName)+"%")
	}
	if f.StartSec > 0 {
		conds = append(conds, "last_seen>=?")
		args = append(args, f.StartSec)
	}
	if f.EndSec > 0 {
		conds = append(conds, "last_seen<=?")
		args = append(args, f.EndSec)
	}
	if f.MinLatencyMs > 0 {
		conds = append(conds, "max_latency_ms>=?")
		args = append(args, f.MinLatencyMs)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// escapeLike 转义 LIKE 模式里的元字符（\ % _），使其只按字面量匹配。
// 反斜杠必须先转，否则会把后续转义自己插入的反斜杠再转一遍。
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	return strings.ReplaceAll(s, "_", `\_`)
}

// scanEvent 按 eventCols 顺序读一行。
func scanEvent(sc interface{ Scan(...any) error }) (Event, error) {
	var e Event
	err := sc.Scan(&e.ID, &e.MergeKey, &e.StationID, &e.ChannelID, &e.ChannelName,
		&e.ModelName, &e.ThresholdMs, &e.RatioPct, &e.SampleTotal, &e.SampleHit,
		&e.MaxLatencyMs, &e.HitCount, &e.StreamHits, &e.NonStreamHit,
		&e.FirstSeen, &e.LastSeen, &e.Status, &e.Resolution, &e.HandledBy,
		&e.HandledAt, &e.CreatedAt)
	return e, err
}

// ListEvents 分页查事件列表，并为每条实时聚合去重统计与平均延迟。
// 按 last_seen 倒序：最近还在慢的排最前，这是值班时唯一关心的顺序。
func (s *Store) ListEvents(ctx context.Context, f EventFilter, page, pageSize int) ([]Event, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 20
	}
	whereSQL, args := f.where()

	var total int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM lat_event`+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	pageArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+eventCols+` FROM lat_event`+whereSQL+
			` ORDER BY last_seen DESC, id DESC LIMIT ? OFFSET ?`, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []Event
	for rows.Next() {
		ev, scanErr := scanEvent(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for i := range out {
		if err := s.fillAggregates(ctx, &out[i]); err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// GetEvent 取单条事件并补齐聚合统计。
func (s *Store) GetEvent(ctx context.Context, id int64) (Event, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+eventCols+` FROM lat_event WHERE id=?`, id)
	ev, err := scanEvent(row)
	if err != nil {
		return Event{}, err
	}
	if err := s.fillAggregates(ctx, &ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// fillAggregates 实时聚合该事件的去重令牌数与平均延迟。
//
// 影响面按「令牌数」而非「用户数」统计：一个用户可能有多个令牌分别接不同
// 业务，令牌才是排查时能直接对上的调用方粒度。
//
// 去重计数不落列：增量维护需要额外记「已见集合」，而事件下样本量不大，
// 即时 COUNT(DISTINCT) 更简单且永远准确。
func (s *Store) fillAggregates(ctx context.Context, ev *Event) error {
	var (
		tokens sql.NullInt64
		avgMs  sql.NullFloat64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT token_id), AVG(latency_ms)
		   FROM lat_sample WHERE event_id=?`, ev.ID).Scan(&tokens, &avgMs)
	if err != nil {
		return err
	}
	ev.TokenCount = tokens.Int64
	if avgMs.Valid {
		ev.AvgLatencyMs = int64(avgMs.Float64)
	}
	return nil
}

// ListEventSamples 分页查某事件下的命中样本，按调用时间倒序（最新在前）。
//
// 用 created_at 而非 ingested_at 排序：前者是主站实际调用时刻，后者只是本地
// 入库时刻，回溯补历史数据时 ingested_at 会把老样本排到最前，时间线失真。
// sinceSec > 0 时只返回 created_at >= sinceSec 的样本，用于抽屉的「近 N 分钟」
// 视图；传 0 表示不限时间（全部）。total 始终是当前筛选条件下的总数，不是
// 事件的全量样本数——否则分页页数会算错。
func (s *Store) ListEventSamples(ctx context.Context, eventID int64, sinceSec int64, page, pageSize int) ([]Sample, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 20
	}
	cond, args := "event_id=?", []any{eventID}
	if sinceSec > 0 {
		cond += " AND created_at>=?"
		args = append(args, sinceSec)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM lat_sample WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	pageArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, station_id, src_log_id, created_at, ingested_at, username, token_id,
		        token_name, model_name, channel_id, channel_name, request_id,
		        latency_ms, is_stream, user_group, event_id
		   FROM lat_sample WHERE `+cond+
			` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []Sample
	for rows.Next() {
		var sp Sample
		if err := rows.Scan(&sp.ID, &sp.StationID, &sp.SrcLogID, &sp.CreatedAt,
			&sp.IngestedAt, &sp.Username, &sp.TokenID, &sp.TokenName, &sp.ModelName,
			&sp.ChannelID, &sp.ChannelName, &sp.RequestID, &sp.LatencyMs,
			&sp.IsStream, &sp.Group, &sp.EventID); err != nil {
			return nil, 0, err
		}
		out = append(out, sp)
	}
	return out, total, rows.Err()
}

// HandleEvent 处置事件：置为已处理/不需要处理，记处理人与方案。
// 只允许从未处理态流转，重复处置或处置不存在的事件返回错误而非静默成功——
// 前者说明两人同时在处理，值班时需要知道。
func (s *Store) HandleEvent(ctx context.Context, id int64, status, resolution, operator string, now int64) error {
	if status != StatusHandled && status != StatusIgnored {
		return fmt.Errorf("latmon: 非法处置状态 %q", status)
	}
	if strings.TrimSpace(resolution) == "" {
		return fmt.Errorf("latmon: 处理方案或原因必填")
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE lat_event SET status=?, resolution=?, handled_by=?, handled_at=?
		  WHERE id=? AND status=?`,
		status, resolution, operator, now, id, StatusUnhandled)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("latmon: 事件不存在或已被处置")
	}
	return nil
}

// ReopenEvent 把已处置事件改回未处理。
//
// 需先清掉同合并键上可能已存在的另一条未处理事件冲突：uq_lat_event_open 是
// (merge_key, status) 唯一，若处置后该组合又超标新建了未处理事件，直接改回
// 会撞唯一索引。此时把当前这条并回去无从合并统计，故拒绝并提示。
func (s *Store) ReopenEvent(ctx context.Context, id int64) error {
	var (
		key    string
		status string
	)
	if err := s.db.QueryRowContext(ctx,
		`SELECT merge_key, status FROM lat_event WHERE id=?`, id).Scan(&key, &status); err != nil {
		return err
	}
	if status == StatusUnhandled {
		return fmt.Errorf("latmon: 事件已是未处理态")
	}
	var exists int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM lat_event WHERE merge_key=? AND status=?`,
		key, StatusUnhandled).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return fmt.Errorf("latmon: 该组合已有未处理事件，无需改回")
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE lat_event SET status=?, resolution='', handled_by='', handled_at=0
		  WHERE id=?`, StatusUnhandled, id)
	return err
}
