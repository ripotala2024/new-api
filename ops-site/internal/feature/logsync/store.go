package logsync

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrRuleNotFound 表示规则不存在。
var ErrRuleNotFound = errors.New("同步规则不存在")

// ErrDuplicateRoute 表示同「源站→目标站→日志类型」的规则已存在。
var ErrDuplicateRoute = errors.New("该「源站→目标站→日志类型」的同步规则已存在")

// ErrSameStation 表示源站与目标站相同。自己同步给自己会把本站日志按
// (site, request_id) 重复写回本站，故直接拒绝。
var ErrSameStation = errors.New("源站与目标站不能相同")

// Store 封装 logsync 本地库读写。
type Store struct {
	db  *sql.DB
	now func() int64 // 可注入，测试用
}

// NewStore 构造 store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// ApplyMigrations 逐条执行 DDL，容忍 ADD COLUMN 的 duplicate column 幂等错误。
// 生产路径由 localstore.DB 做同样容错；此函数供不经 localstore 的调用方（测试）复用同一契约。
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

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "unique failed")
}

func (s *Store) nowSec() int64 {
	if s.now != nil {
		return s.now()
	}
	return time.Now().Unix()
}

const ruleColumns = `id, name, src_station, dst_station, log_type, enabled, cursor_sec,
	last_run_at, last_status, last_error, synced_total, created_at, updated_at`

func scanRule(sc interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	var enabled int
	err := sc.Scan(&r.ID, &r.Name, &r.SrcStation, &r.DstStation, &r.LogType, &enabled,
		&r.CursorSec, &r.LastRunAt, &r.LastStatus, &r.LastError, &r.SyncedTotal,
		&r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return Rule{}, err
	}
	r.Enabled = enabled != 0
	return r, nil
}

// ListRules 返回全部规则，按 id 升序（UI 展示顺序稳定）。
func (s *Store) ListRules(ctx context.Context) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+ruleColumns+` FROM logsync_rule ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Rule, 0, 8)
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListEnabledRules 返回启用中的规则，供同步任务遍历。
func (s *Store) ListEnabledRules(ctx context.Context) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+ruleColumns+` FROM logsync_rule WHERE enabled=1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Rule, 0, 8)
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRule 按 id 取规则，不存在返回 ErrRuleNotFound。
func (s *Store) GetRule(ctx context.Context, id int64) (Rule, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+ruleColumns+` FROM logsync_rule WHERE id=?`, id)
	r, err := scanRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Rule{}, ErrRuleNotFound
	}
	return r, err
}

// CreateRule 新建规则，返回自增 id。
// 源站与目标站相同、或同路由规则已存在时报错。
func (s *Store) CreateRule(ctx context.Context, r Rule) (int64, error) {
	if r.SrcStation == "" || r.DstStation == "" {
		return 0, errors.New("源站与目标站不能为空")
	}
	if r.SrcStation == r.DstStation {
		return 0, ErrSameStation
	}
	now := s.nowSec()
	enabled := 0
	if r.Enabled {
		enabled = 1
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO logsync_rule(name, src_station, dst_station, log_type, enabled,
			cursor_sec, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?)`,
		r.Name, r.SrcStation, r.DstStation, r.LogType, enabled, r.CursorSec, now, now)
	if err != nil {
		if isUniqueViolation(err) {
			return 0, ErrDuplicateRoute
		}
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateRule 更新规则的可编辑字段（名称/路由/类型/启停）。
// 不触碰 cursor_sec 与运行状态：改路由不应顺带重置进度，重置由 ResetCursor 显式完成。
func (s *Store) UpdateRule(ctx context.Context, r Rule) error {
	if r.SrcStation == "" || r.DstStation == "" {
		return errors.New("源站与目标站不能为空")
	}
	if r.SrcStation == r.DstStation {
		return ErrSameStation
	}
	enabled := 0
	if r.Enabled {
		enabled = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE logsync_rule SET name=?, src_station=?, dst_station=?, log_type=?,
			enabled=?, updated_at=? WHERE id=?`,
		r.Name, r.SrcStation, r.DstStation, r.LogType, enabled, s.nowSec(), r.ID)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrDuplicateRoute
		}
		return err
	}
	return requireAffected(res)
}

// SetEnabled 启停单条规则。
func (s *Store) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE logsync_rule SET enabled=?, updated_at=? WHERE id=?`, v, s.nowSec(), id)
	if err != nil {
		return err
	}
	return requireAffected(res)
}

// DeleteRule 删除规则。
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM logsync_rule WHERE id=?`, id)
	if err != nil {
		return err
	}
	return requireAffected(res)
}

// ResetCursor 把游标置为指定秒值（0 表示回到「首次运行」态）。
// 用于人工回溯补数：置早即可让下一轮从该时间点重新拉取，
// 已同步的部分靠目标站幂等跳过，不会产生重复。
func (s *Store) ResetCursor(ctx context.Context, id int64, cursorSec int64) error {
	if cursorSec < 0 {
		cursorSec = 0
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE logsync_rule SET cursor_sec=?, updated_at=? WHERE id=?`,
		cursorSec, s.nowSec(), id)
	if err != nil {
		return err
	}
	return requireAffected(res)
}

// AdvanceCursor 推进游标并累加已同步计数，同时记成功状态。
// 游标只增不减：并发或乱序回写时不能把进度往回拨，否则会反复重拉同一区间。
func (s *Store) AdvanceCursor(ctx context.Context, id int64, cursorSec int64, inserted int) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE logsync_rule
		 SET cursor_sec=MAX(cursor_sec, ?), synced_total=synced_total+?,
			 last_run_at=?, last_status=?, last_error='', updated_at=?
		 WHERE id=?`,
		cursorSec, inserted, s.nowSec(), StatusOK, s.nowSec(), id)
	if err != nil {
		return err
	}
	return requireAffected(res)
}

// MarkFailed 记录本轮失败原因，不动游标（下一轮从同一位点重试）。
func (s *Store) MarkFailed(ctx context.Context, id int64, msg string) error {
	const maxErrLen = 500 // 上游错误可能很长，截断避免本地库膨胀
	if len(msg) > maxErrLen {
		msg = msg[:maxErrLen]
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE logsync_rule SET last_run_at=?, last_status=?, last_error=?, updated_at=?
		 WHERE id=?`,
		s.nowSec(), StatusFailed, msg, s.nowSec(), id)
	if err != nil {
		return err
	}
	return requireAffected(res)
}

// requireAffected 把「0 行受影响」翻译为 ErrRuleNotFound，
// 让上层能区分「规则不存在」与「数据库出错」并返回 404 而非 500。
func requireAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrRuleNotFound
	}
	return nil
}
