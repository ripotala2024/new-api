package errmon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const defaultRetentionDays = 7

// PurgeExpired 仅删除本地过期日志，保留跨截止时间仍有日志的事件并重算其摘要。
func (s *Store) PurgeExpired(ctx context.Context, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	days := defaultRetentionDays
	err = tx.QueryRowContext(ctx, "SELECT retention_days FROM err_config WHERE id=1").Scan(&days)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// 异常配置时拒绝执行删除，不静默缩短保留期。
	if days < 1 || days > 365 {
		return fmt.Errorf("invalid retention_days")
	}
	cutoff := now - int64(days)*86400
	if _, err = tx.ExecContext(ctx, "DELETE FROM error_log WHERE created_at < ?", cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM error_event
		WHERE NOT EXISTS(SELECT 1 FROM error_log WHERE event_id=error_event.id)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE error_event SET
		log_count=(SELECT COUNT(*) FROM error_log WHERE event_id=error_event.id),
		last_seen=(SELECT MAX(created_at) FROM error_log WHERE event_id=error_event.id),
		(first_seen, username, token_name, first_content, first_request_id, first_upstream_request_id)=
			(SELECT created_at, username, token_name, content, request_id, upstream_request_id
			 FROM error_log WHERE event_id=error_event.id ORDER BY created_at,id LIMIT 1)
		WHERE first_seen < ?`, cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM alert_state
		WHERE NOT EXISTS(SELECT 1 FROM error_event WHERE id=alert_state.event_id)`); err != nil {
		return err
	}
	return tx.Commit()
}
