package datasourcestore

import (
	"context"
	"database/sql"
	"errors"
)

// DailyConsumeRow 是 ds_upstream_daily_consume 的一行（供 handler 分窗聚合）。
type DailyConsumeRow struct {
	Date     string
	QuotaUSD float64
}

// UpsertDailyConsume 幂等写某 target 某日消耗（USD）。按 (target_id,date) 覆盖。
func (s *Store) UpsertDailyConsume(ctx context.Context, targetID int64, date string, quotaUSD float64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_daily_consume(target_id, date, quota_usd, updated_at)
		 VALUES(?, ?, ?, strftime('%s','now'))
		 ON CONFLICT(target_id, date) DO UPDATE SET
		   quota_usd=excluded.quota_usd, updated_at=excluded.updated_at`,
		targetID, date, quotaUSD)
	return err
}

// ConsumeWindowSince 取某 target 自 fromDate(含)起的按天消耗行，date 升序。
func (s *Store) ConsumeWindowSince(ctx context.Context, targetID int64, fromDate string) ([]DailyConsumeRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT date, quota_usd FROM ds_upstream_daily_consume
		 WHERE target_id = ? AND date >= ? ORDER BY date ASC`,
		targetID, fromDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DailyConsumeRow
	for rows.Next() {
		var r DailyConsumeRow
		if err := rows.Scan(&r.Date, &r.QuotaUSD); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpsertConsumeTotal 写某 target 的累计总消耗快照（USD）。
func (s *Store) UpsertConsumeTotal(ctx context.Context, targetID int64, totalUSD float64, checkedAt int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_consume_total(target_id, total_usd, checked_at)
		 VALUES(?, ?, ?)
		 ON CONFLICT(target_id) DO UPDATE SET
		   total_usd=excluded.total_usd, checked_at=excluded.checked_at`,
		targetID, totalUSD, checkedAt)
	return err
}

// GetConsumeTotal 取某 target 总消耗；ok=false 表示无记录。
func (s *Store) GetConsumeTotal(ctx context.Context, targetID int64) (float64, bool, error) {
	var total float64
	err := s.db.QueryRowContext(ctx,
		`SELECT total_usd FROM ds_upstream_consume_total WHERE target_id=?`, targetID).Scan(&total)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return total, true, nil
}

// PurgeDailyConsumeBefore 删除 date < beforeDate 的按天消耗行，返回删除行数。
func (s *Store) PurgeDailyConsumeBefore(ctx context.Context, beforeDate string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ds_upstream_daily_consume WHERE date < ?`, beforeDate)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
