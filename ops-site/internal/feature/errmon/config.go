package errmon

import (
	"context"
	"database/sql"
	"errors"
)

// Config 是 errmon 的全局配置（err_config 保留期 + errmon_config 再次告警）。
//
// 再次告警：事件首报后若一直未处置，新报错会持续合并进来但不再通知。
// 开启后，上次推送之后在最近 RealertWindowMin 分钟内新合并的报错达到
// RealertMinLogs 条，即再推一次。两者均为 0 表示关闭（只告警一次）。
type Config struct {
	RetentionDays    int    `json:"retention_days"`
	RealertWindowMin int    `json:"realert_window_min"`
	RealertMinLogs   int    `json:"realert_min_logs"`
	UpdatedAt        int64  `json:"updated_at"`
	UpdatedBy        string `json:"updated_by"`
}

// ValidateRetentionDays 校验本地报错日志保留天数（1..365）。
func ValidateRetentionDays(days int) error {
	if days < 1 || days > 365 {
		return errors.New("保留天数需在 1..365 之间")
	}
	return nil
}

// RealertEnabled 报告再次告警是否开启。
func (c Config) RealertEnabled() bool {
	return c.RealertWindowMin > 0 && c.RealertMinLogs > 0
}

// ValidateConfig 校验配置。两项要么都为 0（关闭），要么都在合法区间内；
// 只填一项会让规则语义不完整，直接拒绝而不是猜默认值。
func ValidateConfig(c Config) error {
	if c.RealertWindowMin == 0 && c.RealertMinLogs == 0 {
		return nil
	}
	if c.RealertWindowMin < 1 || c.RealertWindowMin > 1440 {
		return errors.New("统计窗口需在 1..1440 分钟之间（两项均填 0 表示关闭）")
	}
	if c.RealertMinLogs < 1 || c.RealertMinLogs > 100000 {
		return errors.New("新增报错条数需在 1..100000 之间（两项均填 0 表示关闭）")
	}
	return nil
}

// GetConfig 读全局配置；未保存过时保留期默认 7 天、再次告警默认关闭。
func (s *Store) GetConfig(ctx context.Context) (Config, error) {
	c := Config{RetentionDays: defaultRetentionDays}
	err := s.db.QueryRowContext(ctx, `SELECT retention_days FROM err_config WHERE id=1`).Scan(&c.RetentionDays)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Config{}, err
	}
	err = s.db.QueryRowContext(ctx,
		`SELECT realert_window_min, realert_min_logs, updated_at, updated_by
		   FROM errmon_config WHERE id=1`).
		Scan(&c.RealertWindowMin, &c.RealertMinLogs, &c.UpdatedAt, &c.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	return c, err
}

// SaveRetention 保存报错日志保留天数（err_config id=1）。
func (s *Store) SaveRetention(ctx context.Context, days int) error {
	if err := ValidateRetentionDays(days); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO err_config(id, retention_days) VALUES(1,?)
		ON CONFLICT(id) DO UPDATE SET retention_days=excluded.retention_days`, days)
	return err
}

// SaveConfig 写全局再次告警配置（upsert 到 errmon_config id=1）；若同时提供合法保留天数也一并落库。
func (s *Store) SaveConfig(ctx context.Context, c Config, operator string, now int64) error {
	if c.RetentionDays > 0 {
		if err := s.SaveRetention(ctx, c.RetentionDays); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO errmon_config(id, realert_window_min, realert_min_logs, updated_at, updated_by)
		 VALUES (1,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET
			realert_window_min=excluded.realert_window_min,
			realert_min_logs=excluded.realert_min_logs,
			updated_at=excluded.updated_at,
			updated_by=excluded.updated_by`,
		c.RealertWindowMin, c.RealertMinLogs, now, operator)
	return err
}

// MaxEventLogID 返回事件已归入的最大 error_log.id，作为告警水位；无日志返回 0。
func (s *Store) MaxEventLogID(ctx context.Context, eventID int64) (int64, error) {
	var id sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT MAX(id) FROM error_log WHERE event_id=?`, eventID).Scan(&id)
	return id.Int64, err
}

// CountNewEventLogs 统计事件在水位 afterID 之后、且发生时间不早于 since 的报错条数。
// 走 idx_error_log_event(event_id, created_at)。
func (s *Store) CountNewEventLogs(ctx context.Context, eventID, afterID, since int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_log WHERE event_id=? AND created_at>=? AND id>?`,
		eventID, since, afterID).Scan(&n)
	return n, err
}
