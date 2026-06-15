package opsdb

import (
	"context"
	"errors"
	"time"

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
		return &CronWatermark{
			JobName: jobName,
			LastTs:  time.Now().Add(-24 * time.Hour),
		}, nil
	}
	return &wm, err
}

// UpdateInTx 在事务中更新 watermark
// ops-site opsdb 仅使用 SQLite，因此只生成 ON CONFLICT 语法
func (r *CronWatermarkRepo) UpdateInTx(tx *gorm.DB, jobName string, newTs time.Time) error {
	const sql = `
		INSERT INTO cron_watermark (job_name, last_ts, updated_at)
		VALUES (?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(job_name) DO UPDATE SET
			last_ts = EXCLUDED.last_ts,
			updated_at = CURRENT_TIMESTAMP
	`
	return tx.Exec(sql, jobName, newTs).Error
}
