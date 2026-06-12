package opsdb

import (
	"context"
	"time"

	"gorm.io/gorm"
)

type ErrorAggregation struct {
	ID          int       `gorm:"primaryKey;autoIncrement"`
	ChannelID   int       `gorm:"not null"`
	ErrorCode   string    `gorm:"type:text;not null"`
	WindowStart time.Time `gorm:"not null"`
	WindowEnd   time.Time `gorm:"not null"`
	Count       int       `gorm:"not null"`
	Sample      string    `gorm:"type:text"`
	Source      string    `gorm:"type:text;not null"`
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

// SummaryFilter 全局聚合查询过滤条件（报错大屏）
type SummaryFilter struct {
	Source      string
	WindowStart *time.Time
	WindowEnd   *time.Time
	TopN        int
}

// ChannelErrorCount 按渠道聚合的错误计数
type ChannelErrorCount struct {
	ChannelID int `json:"channel_id"`
	Count     int `json:"count"`
}

// CodeErrorCount 按错误码聚合的计数
type CodeErrorCount struct {
	ErrorCode string `json:"error_code"`
	Count     int    `json:"count"`
}

// WindowErrorCount 按 (窗口, 错误码) 聚合的计数，供 service 层在 Go 侧按桶归并
// （不在 SQL 里做时间分桶：opsdb 的 DATETIME 文本格式依赖驱动实现，strftime 解析有坑）
type WindowErrorCount struct {
	WindowStart time.Time `json:"window_start"`
	ErrorCode   string    `json:"error_code"`
	Count       int       `json:"count"`
}

func (r *ErrorAggregationRepo) summaryBase(ctx context.Context, f SummaryFilter) *gorm.DB {
	q := r.db.WithContext(ctx).Model(&ErrorAggregation{})
	if f.Source != "" {
		q = q.Where("source = ?", f.Source)
	}
	if f.WindowStart != nil {
		q = q.Where("window_start >= ?", *f.WindowStart)
	}
	if f.WindowEnd != nil {
		q = q.Where("window_end <= ?", *f.WindowEnd)
	}
	return q
}

// SummaryTotal 时间窗内错误总次数
func (r *ErrorAggregationRepo) SummaryTotal(ctx context.Context, f SummaryFilter) (int64, error) {
	var total *int64
	err := r.summaryBase(ctx, f).Select("SUM(count)").Scan(&total).Error
	if err != nil || total == nil {
		return 0, err
	}
	return *total, nil
}

// SummaryDistinct 时间窗内涉及的渠道数与错误码种类（Top-N 列表被截断，统计卡需要全量 distinct）
type SummaryDistinct struct {
	Channels int `json:"channels"`
	Codes    int `json:"codes"`
}

func (r *ErrorAggregationRepo) SummaryDistinctCounts(ctx context.Context, f SummaryFilter) (SummaryDistinct, error) {
	var d SummaryDistinct
	err := r.summaryBase(ctx, f).
		Select("COUNT(DISTINCT channel_id) AS channels, COUNT(DISTINCT error_code) AS codes").
		Scan(&d).Error
	return d, err
}

// SummaryByChannel Top-N 渠道（按错误次数降序）
func (r *ErrorAggregationRepo) SummaryByChannel(ctx context.Context, f SummaryFilter) ([]ChannelErrorCount, error) {
	var rows []ChannelErrorCount
	err := r.summaryBase(ctx, f).
		Select("channel_id, SUM(count) AS count").
		Group("channel_id").
		Order("count DESC").
		Limit(f.TopN).
		Scan(&rows).Error
	return rows, err
}

// SummaryByCode Top-N 错误码（按次数降序）
func (r *ErrorAggregationRepo) SummaryByCode(ctx context.Context, f SummaryFilter) ([]CodeErrorCount, error) {
	var rows []CodeErrorCount
	err := r.summaryBase(ctx, f).
		Select("error_code, SUM(count) AS count").
		Group("error_code").
		Order("count DESC").
		Limit(f.TopN).
		Scan(&rows).Error
	return rows, err
}

// SummaryWindows 按 (window_start, error_code) 聚合全量窗口（用于趋势图分桶）。
// 行数上界 ≈ 窗口数 × 错误码种类（7d/5min ≈ 2016 窗），Go 侧归并代价可忽略。
func (r *ErrorAggregationRepo) SummaryWindows(ctx context.Context, f SummaryFilter) ([]WindowErrorCount, error) {
	var rows []WindowErrorCount
	err := r.summaryBase(ctx, f).
		Select("window_start, error_code, SUM(count) AS count").
		Group("window_start, error_code").
		Order("window_start ASC").
		Scan(&rows).Error
	return rows, err
}

// UpsertInTx 在事务中执行 UPSERT 操作，幂等累加 count
// ops-site opsdb 仅使用 SQLite，因此只生成 ON CONFLICT 语法
func (r *ErrorAggregationRepo) UpsertInTx(tx *gorm.DB, record *ErrorAggregation) error {
	const sql = `
		INSERT INTO error_aggregation (channel_id, error_code, window_start, window_end, count, sample, source, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT(channel_id, error_code, window_start, source) DO UPDATE SET
			count = error_aggregation.count + EXCLUDED.count,
			sample = EXCLUDED.sample,
			updated_at = CURRENT_TIMESTAMP
	`
	return tx.Exec(sql, record.ChannelID, record.ErrorCode, record.WindowStart, record.WindowEnd, record.Count, record.Sample, record.Source).Error
}
