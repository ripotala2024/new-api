package opsdb

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type CronWatermark struct {
	JobName   string    `gorm:"primaryKey"`
	LastTs    time.Time `gorm:"not null"`
	UpdatedAt time.Time
}

func (CronWatermark) TableName() string { return "cron_watermark" }

type CronWatermarkRepo struct {
	db *gorm.DB
}

func NewCronWatermarkRepo(db *gorm.DB) *CronWatermarkRepo {
	return &CronWatermarkRepo{db: db}
}

// Get 获取 watermark，如果不存在则返回默认值（24小时前）
func (r *CronWatermarkRepo) Get(ctx context.Context, jobName string) (*CronWatermark, error) {
	var wm CronWatermark
	err := r.db.WithContext(ctx).Where("job_name = ?", jobName).First(&wm).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// 首次运行，初始化为 24 小时前
		return &CronWatermark{
			JobName: jobName,
			LastTs:  time.Now().Add(-24 * time.Hour),
		}, nil
	}
	return &wm, err
}

// UpdateInTx 在事务中更新 watermark（用于保证幂等性）
func (r *CronWatermarkRepo) UpdateInTx(tx *gorm.DB, jobName string, newTs time.Time) error {
	var sql string
	if common.UsingMySQL {
		// MySQL: ON DUPLICATE KEY UPDATE
		sql = `
			INSERT INTO cron_watermark (job_name, last_ts, updated_at)
			VALUES (?, ?, CURRENT_TIMESTAMP)
			ON DUPLICATE KEY UPDATE
				last_ts = VALUES(last_ts),
				updated_at = CURRENT_TIMESTAMP
		`
	} else {
		// SQLite/PostgreSQL: ON CONFLICT DO UPDATE
		sql = `
			INSERT INTO cron_watermark (job_name, last_ts, updated_at)
			VALUES (?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(job_name) DO UPDATE SET
				last_ts = EXCLUDED.last_ts,
				updated_at = CURRENT_TIMESTAMP
		`
	}
	return tx.Exec(sql, jobName, newTs).Error
}
