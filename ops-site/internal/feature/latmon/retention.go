package latmon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// PurgeExpired 清理本地过期命中样本与空事件，保留仍活跃的事件及最新判定窗口快照。
func (s *Store) PurgeExpired(ctx context.Context, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	days := DefaultConfig().RetentionDays
	err = tx.QueryRowContext(ctx, "SELECT retention_days FROM lat_config WHERE id=1").Scan(&days)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if days < 1 || days > 365 {
		return fmt.Errorf("invalid retention_days")
	}
	cutoff := now - int64(days)*86400
	if _, err = tx.ExecContext(ctx, "DELETE FROM lat_sample WHERE created_at < ?", cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM lat_event
		WHERE NOT EXISTS(SELECT 1 FROM lat_sample WHERE event_id=lat_event.id)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE lat_event SET
		(first_seen,last_seen,hit_count,stream_hits,nonstream_hits,max_latency_ms)=
			(SELECT MIN(created_at),MAX(created_at),COUNT(*),
			 SUM(CASE WHEN is_stream<>0 THEN 1 ELSE 0 END),
			 SUM(CASE WHEN is_stream=0 THEN 1 ELSE 0 END),MAX(latency_ms)
			 FROM lat_sample WHERE event_id=lat_event.id)
		WHERE first_seen < ?`, cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM lat_alert_state
		WHERE NOT EXISTS(SELECT 1 FROM lat_event WHERE id=lat_alert_state.event_id)`); err != nil {
		return err
	}
	// lat_cursor 不是历史样本，不能随过期事件删除。
	return tx.Commit()
}
