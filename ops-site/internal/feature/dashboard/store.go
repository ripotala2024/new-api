package dashboard

import (
	"context"
	"database/sql"
)

// Store 封装 dashboard 本地库操作。
type Store struct{ db *sql.DB }

// NewStore 构造 Store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// InsertSnapshot 落一条健康快照，返回新行 id。
func (s *Store) InsertSnapshot(ctx context.Context, snap HealthSnapshot) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO health_snapshot(ts, total, enabled, manually_disabled, auto_disabled, window_sec, total_errors, detail_json)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		snap.TS, snap.Total, snap.Enabled, snap.ManuallyDisabled, snap.AutoDisabled,
		snap.WindowSec, snap.TotalErrors, marshalDetail(snap.TopErrors))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// LatestSnapshot 返回最新一条快照（无数据返回 sql.ErrNoRows）。
func (s *Store) LatestSnapshot(ctx context.Context) (HealthSnapshot, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, ts, total, enabled, manually_disabled, auto_disabled, window_sec, total_errors, detail_json
		 FROM health_snapshot ORDER BY ts DESC, id DESC LIMIT 1`)
	return scanSnapshot(row)
}

// ListSnapshots 返回最近 limit 条快照（按时间升序，便于趋势图）。
func (s *Store) ListSnapshots(ctx context.Context, limit int) ([]HealthSnapshot, error) {
	if limit <= 0 {
		limit = 100
	}
	// 子查询取最近 N 条后再升序，保证趋势图左旧右新。
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, ts, total, enabled, manually_disabled, auto_disabled, window_sec, total_errors, detail_json
		 FROM (SELECT * FROM health_snapshot ORDER BY ts DESC, id DESC LIMIT ?)
		 ORDER BY ts ASC, id ASC`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HealthSnapshot
	for rows.Next() {
		snap, err := scanSnapshotRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, snap)
	}
	return out, rows.Err()
}

// PruneBefore 删除 ts 早于 cutoff 的快照（保留窗口外清理），返回删除行数。
func (s *Store) PruneBefore(ctx context.Context, cutoff int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM health_snapshot WHERE ts < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// scanner 抽象 *sql.Row / *sql.Rows 的 Scan，复用扫描逻辑。
type scanner interface {
	Scan(dest ...any) error
}

func scanInto(sc scanner) (HealthSnapshot, error) {
	var snap HealthSnapshot
	var detail string
	err := sc.Scan(&snap.ID, &snap.TS, &snap.Total, &snap.Enabled, &snap.ManuallyDisabled,
		&snap.AutoDisabled, &snap.WindowSec, &snap.TotalErrors, &detail)
	if err != nil {
		return HealthSnapshot{}, err
	}
	snap.TopErrors = unmarshalDetail(detail)
	return snap, nil
}

func scanSnapshot(row *sql.Row) (HealthSnapshot, error)       { return scanInto(row) }
func scanSnapshotRows(rows *sql.Rows) (HealthSnapshot, error) { return scanInto(rows) }
