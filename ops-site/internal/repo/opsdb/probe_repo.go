package opsdb

import (
	"context"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"gorm.io/gorm"
)

// ProbeRepo probe_history 仓储层
type ProbeRepo struct {
	db *gorm.DB
}

// NewProbeRepo 创建 repo 实例
func NewProbeRepo(db *gorm.DB) *ProbeRepo {
	return &ProbeRepo{db: db}
}

// Insert 插入一条探活记录
func (r *ProbeRepo) Insert(ctx context.Context, p *models.ProbeHistory) error {
	return r.db.WithContext(ctx).Create(p).Error
}

// LatestSuccessByChannel 获取某渠道最近一次成功的探活记录（供 Story 1.4 复用）
func (r *ProbeRepo) LatestSuccessByChannel(ctx context.Context, channelID int64) (*models.ProbeHistory, error) {
	var p models.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("channel_id = ? AND http_status >= 200 AND http_status < 300", channelID).
		Order("ts DESC").
		First(&p).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	return &p, err
}

// LatestByChannel 获取某渠道最近一次探活记录（不限成功/失败）
func (r *ProbeRepo) LatestByChannel(ctx context.Context, channelID int64) (*models.ProbeHistory, error) {
	var p models.ProbeHistory
	err := r.db.WithContext(ctx).
		Where("channel_id = ?", channelID).
		Order("ts DESC").
		First(&p).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	return &p, err
}
