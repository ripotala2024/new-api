package datasourcestore

import (
	"context"
	"database/sql"
	"errors"
)

// MonitorConfig 是一个上游站点的余额监控配置（阈值 + 告警联系人/开票），存 ds_balance_monitor_config。
type MonitorConfig struct {
	TargetID    int64
	Threshold   float64
	ContactType string
	Contact     string
	InvoiceType string
}

// GetMonitorConfig 按 target_id 取某站点监控配置。不存在时返回零值 config（Threshold=0）+ nil error。
func (s *Store) GetMonitorConfig(ctx context.Context, targetID int64) (MonitorConfig, error) {
	cfg := MonitorConfig{TargetID: targetID}
	err := s.db.QueryRowContext(ctx,
		`SELECT target_id, threshold, contact_type, contact, invoice_type
		 FROM ds_balance_monitor_config WHERE target_id=?`,
		targetID).
		Scan(&cfg.TargetID, &cfg.Threshold, &cfg.ContactType, &cfg.Contact, &cfg.InvoiceType)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return MonitorConfig{}, err
	}
	return cfg, nil
}

// UpsertMonitorConfig 写入/更新某 target 的监控配置（按 target_id 主键 upsert）。
func (s *Store) UpsertMonitorConfig(ctx context.Context, c MonitorConfig) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_balance_monitor_config(target_id, threshold, contact_type, contact, invoice_type)
		 VALUES(?, ?, ?, ?, ?)
		 ON CONFLICT(target_id) DO UPDATE SET
		   threshold=excluded.threshold, contact_type=excluded.contact_type,
		   contact=excluded.contact, invoice_type=excluded.invoice_type`,
		c.TargetID, c.Threshold, c.ContactType, c.Contact, c.InvoiceType)
	return err
}

// UpsertMonitorConfigTx 同 UpsertMonitorConfig，但在调用方给定事务内执行（供迁移原子写入）。
func (s *Store) UpsertMonitorConfigTx(ctx context.Context, tx *sql.Tx, c MonitorConfig) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO ds_balance_monitor_config(target_id, threshold, contact_type, contact, invoice_type)
		 VALUES(?, ?, ?, ?, ?)
		 ON CONFLICT(target_id) DO UPDATE SET
		   threshold=excluded.threshold, contact_type=excluded.contact_type,
		   contact=excluded.contact, invoice_type=excluded.invoice_type`,
		c.TargetID, c.Threshold, c.ContactType, c.Contact, c.InvoiceType)
	return err
}
