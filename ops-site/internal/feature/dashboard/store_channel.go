package dashboard

import "context"

// store_channel.go 渠道质量中心的按渠道时序读写（与 health_snapshot 分离，便于维护）。

// InsertChannel5min 批量写入一个 5min 时间点的各渠道增量计数（calls/errors 为该周期增量）。
func (s *Store) InsertChannel5min(ctx context.Context, ts int64, counts []ChannelCount) error {
	for _, c := range counts {
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO channel_snapshot_5min(ts, channel_id, calls, errors) VALUES(?,?,?,?)`,
			ts, c.ChannelID, c.Calls, c.Errors); err != nil {
			return err
		}
	}
	return nil
}

// RollupDaily 把 [dayStart,dayEnd) 的 5min 行按渠道汇总写入 channel_daily(day=dayStart)。
// 先删该 day 已有行再插，保证可重复执行（幂等）。
func (s *Store) RollupDaily(ctx context.Context, dayStart, dayEnd int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM channel_daily WHERE day=?`, dayStart); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO channel_daily(day, channel_id, calls, errors)
		 SELECT ?, channel_id, SUM(calls), SUM(errors)
		 FROM channel_snapshot_5min WHERE ts >= ? AND ts < ?
		 GROUP BY channel_id`, dayStart, dayStart, dayEnd)
	return err
}

// QueryDailyRange 取 [from,to) 天表行（按 day,channel_id 升序）。
func (s *Store) QueryDailyRange(ctx context.Context, from, to int64) ([]ChannelDailyRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT day, channel_id, calls, errors FROM channel_daily
		 WHERE day >= ? AND day < ? ORDER BY day, channel_id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelDailyRow
	for rows.Next() {
		var r ChannelDailyRow
		if err := rows.Scan(&r.Day, &r.ChannelID, &r.Calls, &r.Errors); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Query5minRange 取 [from,to) 5min 表行（按 ts,channel_id 升序）。
func (s *Store) Query5minRange(ctx context.Context, from, to int64) ([]Channel5minRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ts, channel_id, calls, errors FROM channel_snapshot_5min
		 WHERE ts >= ? AND ts < ? ORDER BY ts, channel_id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel5minRow
	for rows.Next() {
		var r Channel5minRow
		if err := rows.Scan(&r.TS, &r.ChannelID, &r.Calls, &r.Errors); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PruneChannel5minBefore 删除 ts < cutoff 的 5min 行，返回删除行数。
func (s *Store) PruneChannel5minBefore(ctx context.Context, cutoff int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM channel_snapshot_5min WHERE ts < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PruneChannelDailyBefore 删除 day < cutoff 的天表行，返回删除行数。
func (s *Store) PruneChannelDailyBefore(ctx context.Context, cutoff int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM channel_daily WHERE day < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
