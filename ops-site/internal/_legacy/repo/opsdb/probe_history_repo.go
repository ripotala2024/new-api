package opsdb

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"gorm.io/gorm"
)

type ProbeHistoryRepo struct {
	db *gorm.DB
}

func NewProbeHistoryRepo(db *gorm.DB) *ProbeHistoryRepo {
	return &ProbeHistoryRepo{db: db}
}

// GetLatestN 获取指定渠道最近 N 条探活记录（按时间降序）
func (r *ProbeHistoryRepo) GetLatestN(ctx context.Context, channelID int64, limit int) ([]models.ProbeHistory, error) {
	var probes []models.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("channel_id = ?", int(channelID)).
		Order("ts DESC").
		Limit(limit).
		Find(&probes).Error
	return probes, err
}

// GetSince 获取指定渠道从某时间点后的所有探活记录
func (r *ProbeHistoryRepo) GetSince(ctx context.Context, channelID int64, since time.Time) ([]models.ProbeHistory, error) {
	var probes []models.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("channel_id = ? AND ts >= ?", int(channelID), since).
		Order("ts DESC").
		Find(&probes).Error
	return probes, err
}

// Insert 插入探活记录
func (r *ProbeHistoryRepo) Insert(ctx context.Context, probe *models.ProbeHistory) error {
	return r.db.WithContext(ctx).Create(probe).Error
}

// LatestSuccessByChannel 查询指定渠道最近一次成功探活记录（HTTP 2xx）
// 按时间戳降序排列，返回第一条记录
// 如果无成功记录，返回 gorm.ErrRecordNotFound
func (r *ProbeHistoryRepo) LatestSuccessByChannel(ctx context.Context, channelID int64) (*models.ProbeHistory, error) {
	var probe models.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("channel_id = ? AND http_status >= 200 AND http_status < 300", int(channelID)).
		Order("ts DESC").
		First(&probe).Error
	if err != nil {
		return nil, err
	}
	return &probe, nil
}

// GetFailedSince 获取指定时间范围内的失败探活记录
func (r *ProbeHistoryRepo) GetFailedSince(ctx context.Context, since, until time.Time) ([]models.ProbeHistory, error) {
	var histories []models.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("ts > ? AND ts <= ?", since, until).
		Where("http_status < 200 OR http_status >= 300").
		Order("ts ASC").
		Find(&histories).Error
	return histories, err
}
