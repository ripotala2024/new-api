package errmon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Store 封装 errmon 本地库读写（报错日志 + 报错事件）。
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

// LatestLogTime 返回某业务站已入库日志的最大 created_at，作为下一轮拉取的起始游标。
// 无记录时返回 0，由调用方回落到「当前时间往前一个窗口」。
func (s *Store) LatestLogTime(ctx context.Context, stationID string) (int64, error) {
	var ts sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT MAX(created_at) FROM error_log WHERE station_id=?`, stationID).Scan(&ts)
	if err != nil {
		return 0, err
	}
	if !ts.Valid {
		return 0, nil
	}
	return ts.Int64, nil
}

// IngestLog 落一条业务站报错日志并完成事件归集，返回是否为新入库。
//
// 单事务内完成三件事，保证「日志入库」与「事件归属」不会各成功一半：
//  1. INSERT 日志（station_id + src_log_id 唯一，重复投递直接返回 false 不计数）
//  2. 找当前合并键的未处理事件，没有则新建
//  3. 回写日志的 event_id，并累加事件的 log_count / last_seen
func (s *Store) IngestLog(ctx context.Context, lg ErrorLog) (bool, error) {
	if shouldIgnoreStatusCode(lg.StatusCode) {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO error_log(
			station_id, src_log_id, created_at, ingested_at, username, token_id, token_name,
			ip, model_name, channel_id, channel_name, request_id, upstream_request_id,
			status_code, content, other, event_id,
			log_type, quota, prompt_tokens, completion_tokens, use_time, is_stream, user_group
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?,?,?,?,?,?)`,
		lg.StationID, lg.SrcLogID, lg.CreatedAt, lg.IngestedAt, lg.Username, lg.TokenID, lg.TokenName,
		lg.IP, lg.ModelName, lg.ChannelID, lg.ChannelName, lg.RequestID, lg.UpstreamRequestID,
		lg.StatusCode, lg.Content, lg.Other,
		lg.LogType, lg.Quota, lg.PromptTokens, lg.CompletionTokens, lg.UseTime, lg.IsStream, lg.Group)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if affected == 0 {
		// 已存在（重复拉取），不重复计数、不重复归集。
		return false, nil
	}
	logID, err := res.LastInsertId()
	if err != nil {
		return false, err
	}

	eventID, err := attachEvent(ctx, tx, lg)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE error_log SET event_id=? WHERE id=?`, eventID, logID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// attachEvent 把日志归入当前合并键的未处理事件，无则新建；返回事件 id。
// 只查 status='unhandled'，故已处理事件永不接收新日志，同类问题再发生即新建独立事件。
func attachEvent(ctx context.Context, tx *sql.Tx, lg ErrorLog) (int64, error) {
	key := mergeKeyOf(lg)

	var (
		eventID   int64
		firstSeen int64
	)
	err := tx.QueryRowContext(ctx,
		`SELECT id, first_seen FROM error_event WHERE merge_key=? AND status=?`,
		key, StatusUnhandled).Scan(&eventID, &firstSeen)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// username / token_name / first_request_id 均取首条日志，代表「触发用户」与
		// 首个请求；事件后续汇入的其他用户与请求经详情页与 request_id 反查可见。
		//
		// merge_kind 显式写空串：该列在存量库里是 NOT NULL 且无默认值，SQLite 不支持
		// ALTER COLUMN 补默认值，省掉这一列会让旧库上的 INSERT 直接失败。取消分档后
		// 它不再有语义，空串即「新规则产出」，也让迁移语句能靠它认出存量行。
		res, insErr := tx.ExecContext(ctx,
			`INSERT INTO error_event(
				merge_key, merge_kind, station_id, status_code, channel_id, channel_name,
				model_name, username, token_name, first_content,
				first_request_id, first_upstream_request_id, first_seen, last_seen,
				log_count, status, created_at
			) VALUES (?,'',?,?,?,?,?,?,?,?,?,?,?,?,1,?,?)`,
			key, lg.StationID, lg.StatusCode, lg.ChannelID, lg.ChannelName,
			lg.ModelName, lg.Username, lg.TokenName, lg.Content,
			lg.RequestID, lg.UpstreamRequestID, lg.CreatedAt, lg.CreatedAt,
			StatusUnhandled, lg.IngestedAt)
		if insErr != nil {
			return 0, insErr
		}
		return res.LastInsertId()
	case err != nil:
		return 0, err
	}

	// 已有未处理事件：累加条数，推进最近发生时间。
	// first_seen 取更早值，防乱序补拉的旧日志把首次时间推后。
	if _, err := tx.ExecContext(ctx,
		`UPDATE error_event
		    SET log_count = log_count + 1,
		        last_seen = MAX(last_seen, ?),
		        first_seen = MIN(first_seen, ?)
		  WHERE id = ?`,
		lg.CreatedAt, lg.CreatedAt, eventID); err != nil {
		return 0, err
	}
	return eventID, nil
}

// EventFilter 是事件列表的过滤条件。零值均表示不过滤。
type EventFilter struct {
	StationID string
	Status    string
	// RequestID 按请求 ID 反查所属事件：匹配事件下任意一条日志的
	// request_id 或 upstream_request_id，而非只比事件首条。
	RequestID  string
	StatusCode int
	// StartSec/EndSec 按**存续期重叠**筛：区间内还活着的事件都算命中
	// （last_seen>=start AND first_seen<=end）。用于「这段时间有哪些故障在发生」。
	StartSec int64
	EndSec   int64
	// LastFromSec/LastToSec 按**最近一次触发时刻**筛，两端都打在 last_seen 上。
	// 与上面那对语义不同：一个从上周持续至今的老事件，在存续期重叠下会被选中，
	// 但若最近一次触发不在区间内，这里就不选。用于「最近还在报的是哪些」。
	LastFromSec int64
	LastToSec   int64
}

// eventCols 是事件表的固定选列，与 scanEvent 顺序严格对应。
const eventCols = `id, merge_key, station_id, status_code, channel_id, channel_name,
	model_name, username, token_name, first_content, first_seen, last_seen, log_count,
	status, resolution, handled_by, handled_at, created_at,
	first_request_id, first_upstream_request_id`

// ListEvents 分页查事件列表，并为每条事件实时聚合去重统计。
// 去重统计不落列而是即时算，保证「影响用户数」永远准确（同一用户报错多次只计一次）。
func (s *Store) ListEvents(ctx context.Context, f EventFilter, page, pageSize int) ([]Event, int64, error) {
	where, args := buildEventWhere(f)

	var total int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_event`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	q := `SELECT ` + eventCols + ` FROM error_event` + where +
		` ORDER BY last_seen DESC, id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.QueryContext(ctx, q, append(args, pageSize, (page-1)*pageSize)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]Event, 0, pageSize)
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
		if err := s.fillDistinctCounts(ctx, &out[i]); err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// GetEvent 按 id 取单个事件，并补齐去重统计。事件不存在时返回 sql.ErrNoRows。
func (s *Store) GetEvent(ctx context.Context, id int64) (Event, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+eventCols+` FROM error_event WHERE id=?`, id)
	ev, err := scanEvent(row)
	if err != nil {
		return Event{}, err
	}
	if err := s.fillDistinctCounts(ctx, &ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// fillDistinctCounts 对该事件的日志实时聚合影响用户/令牌/IP/调用数。
// 空串与 0 不计入去重（上游可能缺 ip/token 字段），避免把「无数据」算成一个受影响对象。
func (s *Store) fillDistinctCounts(ctx context.Context, ev *Event) error {
	return s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT CASE WHEN username   <> '' THEN username   END),
		        COUNT(DISTINCT CASE WHEN token_id   <> 0  THEN token_id   END),
		        COUNT(DISTINCT CASE WHEN ip         <> '' THEN ip         END),
		        COUNT(DISTINCT CASE WHEN request_id <> '' THEN request_id END)
		   FROM error_log WHERE event_id=?`, ev.ID).
		Scan(&ev.UserCount, &ev.TokenCount, &ev.IPCount, &ev.CallCount)
}

// rowScanner 抽象 *sql.Row 与 *sql.Rows 的共同 Scan 能力，让单行与多行查询复用同一列序。
type rowScanner interface {
	Scan(dest ...any) error
}

func scanEvent(sc rowScanner) (Event, error) {
	var ev Event
	err := sc.Scan(&ev.ID, &ev.MergeKey, &ev.StationID, &ev.StatusCode,
		&ev.ChannelID, &ev.ChannelName, &ev.ModelName, &ev.Username, &ev.TokenName,
		&ev.FirstContent, &ev.FirstSeen, &ev.LastSeen, &ev.LogCount,
		&ev.Status, &ev.Resolution, &ev.HandledBy, &ev.HandledAt, &ev.CreatedAt,
		&ev.FirstRequestID, &ev.FirstUpstreamRequestID)
	return ev, err
}

func buildEventWhere(f EventFilter) (string, []any) {
	conds := make([]string, 0, 6)
	args := make([]any, 0, 6)
	if f.StationID != "" {
		conds = append(conds, "station_id=?")
		args = append(args, f.StationID)
	}
	if f.Status != "" {
		conds = append(conds, "status=?")
		args = append(args, f.Status)
	}
	if f.RequestID != "" {
		// 反查：事件下任意一条日志命中即算，故走子查询而非比事件首条。
		conds = append(conds,
			`id IN (SELECT event_id FROM error_log
			         WHERE request_id=? OR upstream_request_id=?)`)
		args = append(args, f.RequestID, f.RequestID)
	}
	if f.StatusCode > 0 {
		conds = append(conds, "status_code=?")
		args = append(args, f.StatusCode)
	}
	if f.StartSec > 0 {
		conds = append(conds, "last_seen>=?")
		args = append(args, f.StartSec)
	}
	if f.EndSec > 0 {
		conds = append(conds, "first_seen<=?")
		args = append(args, f.EndSec)
	}
	// 最近触发时刻区间：两端同打 last_seen，与上面的存续期重叠互不干扰，
	// 同时传入则两组条件 AND 叠加。
	if f.LastFromSec > 0 {
		conds = append(conds, "last_seen>=?")
		args = append(args, f.LastFromSec)
	}
	if f.LastToSec > 0 {
		conds = append(conds, "last_seen<=?")
		args = append(args, f.LastToSec)
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// logCols 是日志表的固定选列，与 scanLog 顺序严格对应。
const logCols = `id, station_id, src_log_id, created_at, ingested_at, username, token_id,
	token_name, ip, model_name, channel_id, channel_name, request_id, upstream_request_id,
	status_code, content, other, event_id,
	log_type, quota, prompt_tokens, completion_tokens, use_time, is_stream, user_group`

// ListEventLogs 取某事件下的报错日志明细，按发生时间升序（即调用发生顺序）。
func (s *Store) ListEventLogs(ctx context.Context, eventID int64, page, pageSize int) ([]ErrorLog, int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_log WHERE event_id=?`, eventID).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+logCols+` FROM error_log WHERE event_id=?
		  ORDER BY created_at ASC, id ASC LIMIT ? OFFSET ?`,
		eventID, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]ErrorLog, 0, pageSize)
	for rows.Next() {
		var lg ErrorLog
		if err := rows.Scan(&lg.ID, &lg.StationID, &lg.SrcLogID, &lg.CreatedAt, &lg.IngestedAt,
			&lg.Username, &lg.TokenID, &lg.TokenName, &lg.IP, &lg.ModelName,
			&lg.ChannelID, &lg.ChannelName, &lg.RequestID, &lg.UpstreamRequestID,
			&lg.StatusCode, &lg.Content, &lg.Other, &lg.EventID,
			&lg.LogType, &lg.Quota, &lg.PromptTokens, &lg.CompletionTokens,
			&lg.UseTime, &lg.IsStream, &lg.Group); err != nil {
			return nil, 0, err
		}
		out = append(out, lg)
	}
	return out, total, rows.Err()
}

// GetEventLog 按事件 + 上游日志 ID 精确取一条日志明细，供详情弹窗按需加载。
//
// 不复用 ListEventLogs：事件下的日志可达数千条，翻页拉全量只为找一条既慢又可能
// 拉不到（分页截断）。带 event_id 限定而非只按 src_log_id 查，避免跨事件取到
// 同 ID 的日志——src_log_id 只在单个业务站内唯一。
func (s *Store) GetEventLog(ctx context.Context, eventID, srcLogID int64) (ErrorLog, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+logCols+` FROM error_log WHERE event_id=? AND src_log_id=?`,
		eventID, srcLogID)
	var lg ErrorLog
	err := row.Scan(&lg.ID, &lg.StationID, &lg.SrcLogID, &lg.CreatedAt, &lg.IngestedAt,
		&lg.Username, &lg.TokenID, &lg.TokenName, &lg.IP, &lg.ModelName,
		&lg.ChannelID, &lg.ChannelName, &lg.RequestID, &lg.UpstreamRequestID,
		&lg.StatusCode, &lg.Content, &lg.Other, &lg.EventID,
		&lg.LogType, &lg.Quota, &lg.PromptTokens, &lg.CompletionTokens,
		&lg.UseTime, &lg.IsStream, &lg.Group)
	return lg, err
}

// HandleEvent 置事件为已处理/不需要处理，并记处理说明与操作人。
// 事件一旦离开 unhandled 即脱离部分唯一索引，后续同类日志会新建独立事件。
func (s *Store) HandleEvent(ctx context.Context, id int64, status, resolution, operator string, now int64) error {
	if status != StatusHandled && status != StatusIgnored {
		return fmt.Errorf("非法处置状态: %s", status)
	}
	if strings.TrimSpace(resolution) == "" {
		return errors.New("处理方案/原因为必填")
	}
	// 处置与清告警收敛状态同事务：否则「已处置但收敛记录残留」会让事件改回未处理后
	// 直接落进静默档，再次发生时不告警。
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`UPDATE error_event SET status=?, resolution=?, handled_by=?, handled_at=? WHERE id=?`,
		status, resolution, operator, now, id)
	if err != nil {
		return err
	}
	if err := requireAffected(res); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM alert_state WHERE event_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ReopenEvent 把事件改回未处理，使其重新接收满足合并键的新日志。
// 若该合并键此刻已存在另一个未处理事件，部分唯一索引会拒绝本次改回，返回冲突错误。
//
// 同时清掉告警收敛状态：改回未处理意味着问题重新进入待处置，
// 告警应从首报重新计次，而不是沿用上一轮已发过的静默态。
func (s *Store) ReopenEvent(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`UPDATE error_event SET status=?, resolution='', handled_by='', handled_at=0 WHERE id=?`,
		StatusUnhandled, id)
	if err != nil {
		if isUniqueViolation(err) {
			return errors.New("该合并键已有未处理事件，无法改回；请先处置那一个")
		}
		return err
	}
	if err := requireAffected(res); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM alert_state WHERE event_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique")
}

func requireAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// GetAlertState 读事件的告警收敛状态，未见过返回 (zero, false, nil)。
func (s *Store) GetAlertState(ctx context.Context, eventID int64) (AlertState, bool, error) {
	var st AlertState
	var acked int
	err := s.db.QueryRowContext(ctx,
		`SELECT event_id, first_at, last_at, sent_count, acked, last_log_id FROM alert_state WHERE event_id=?`,
		eventID).Scan(&st.EventID, &st.FirstAt, &st.LastAt, &st.SentCount, &acked, &st.LastLogID)
	if errors.Is(err, sql.ErrNoRows) {
		return AlertState{}, false, nil
	}
	if err != nil {
		return AlertState{}, false, err
	}
	st.Acked = acked != 0
	return st, true, nil
}

// UpsertAlertState 写告警收敛状态（INSERT OR REPLACE）。
func (s *Store) UpsertAlertState(ctx context.Context, st AlertState) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO alert_state(event_id, first_at, last_at, sent_count, acked, last_log_id)
		 VALUES (?,?,?,?,?,?)`,
		st.EventID, st.FirstAt, st.LastAt, st.SentCount, boolToInt(st.Acked), st.LastLogID)
	return err
}

// DeleteAlertState 删事件告警状态（条件消失时重置）。
func (s *Store) DeleteAlertState(ctx context.Context, eventID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM alert_state WHERE event_id=?`, eventID)
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
