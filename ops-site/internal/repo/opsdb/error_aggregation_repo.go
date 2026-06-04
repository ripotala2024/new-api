package opsdb

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type ErrorAggregation struct {
	ID          int       `gorm:"primaryKey;autoIncrement"`
	ChannelID   int       `gorm:"not null;index:idx_error_aggr_channel_window,priority:1"`
	ErrorCode   string    `gorm:"type:text;not null"`
	WindowStart time.Time `gorm:"not null;index:idx_error_aggr_channel_window,priority:2,sort:desc"`
	WindowEnd   time.Time `gorm:"not null"`
	Count       int       `gorm:"not null"`
	Sample      string    `gorm:"type:text"`
	Source      string    `gorm:"type:text;not null;default:''"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (ErrorAggregation) TableName() string { return "error_aggregation" }

type ErrorAggregationRepo struct {
	db *gorm.DB
}

func NewErrorAggregationRepo(db *gorm.DB) *ErrorAggregationRepo {
	return &ErrorAggregationRepo{db: db}
}

type ListErrorAggregationFilter struct {
	ChannelID   *int
	Source      string
	WindowStart *time.Time
	WindowEnd   *time.Time
	Page        int
	PageSize    int
}

// List 查询错误聚合记录，支持过滤和分页
func (r *ErrorAggregationRepo) List(ctx context.Context, filter ListErrorAggregationFilter) ([]ErrorAggregation, int64, error) {
	query := r.db.WithContext(ctx).Model(&ErrorAggregation{})

	if filter.ChannelID != nil {
		query = query.Where("channel_id = ?", *filter.ChannelID)
	}
	if filter.Source != "" {
		query = query.Where("source = ?", filter.Source)
	}
	if filter.WindowStart != nil {
		query = query.Where("window_start >= ?", *filter.WindowStart)
	}
	if filter.WindowEnd != nil {
		query = query.Where("window_end <= ?", *filter.WindowEnd)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var records []ErrorAggregation
	offset := (filter.Page - 1) * filter.PageSize
	err := query.Order("window_start DESC").
		Limit(filter.PageSize).
		Offset(offset).
		Find(&records).Error

	return records, total, err
}

// UpsertInTx 在事务中执行 UPSERT 操作，幂等累加 count
func (r *ErrorAggregationRepo) UpsertInTx(tx *gorm.DB, record *ErrorAggregation) error {
	var sql string
	if common.UsingMySQL {
		// MySQL: ON DUPLICATE KEY UPDATE
		sql = `
			INSERT INTO error_aggregation (channel_id, error_code, window_start, window_end, count, sample, source, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
			ON DUPLICATE KEY UPDATE
				count = count + VALUES(count),
				sample = VALUES(sample),
				updated_at = CURRENT_TIMESTAMP
		`
	} else {
		// SQLite/PostgreSQL: ON CONFLICT DO UPDATE
		sql = `
			INSERT INTO error_aggregation (channel_id, error_code, window_start, window_end, count, sample, source, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
			ON CONFLICT(channel_id, error_code, window_start, source) DO UPDATE SET
				count = error_aggregation.count + EXCLUDED.count,
				sample = EXCLUDED.sample,
				updated_at = CURRENT_TIMESTAMP
		`
	}

	return tx.Exec(sql, record.ChannelID, record.ErrorCode, record.WindowStart, record.WindowEnd, record.Count, record.Sample, record.Source).Error
}
