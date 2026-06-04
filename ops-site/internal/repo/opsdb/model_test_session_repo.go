package opsdb

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"gorm.io/gorm"
)

// ModelTestSessionRepo 渠道模型测试会话主表 CRUD（Story 5.1）
type ModelTestSessionRepo struct {
	db *gorm.DB
}

func NewModelTestSessionRepo(db *gorm.DB) *ModelTestSessionRepo {
	return &ModelTestSessionRepo{db: db}
}

func (r *ModelTestSessionRepo) Insert(ctx context.Context, s *models.ModelTestSession) error {
	return r.db.WithContext(ctx).Create(s).Error
}

func (r *ModelTestSessionRepo) GetByID(ctx context.Context, id int64) (*models.ModelTestSession, error) {
	var s models.ModelTestSession
	if err := r.db.WithContext(ctx).First(&s, id).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// UpdateFields 仅更新指定字段，避免 GORM Updates 的零值忽略陷阱与覆盖 created_at。
func (r *ModelTestSessionRepo) UpdateFields(ctx context.Context, id int64, fields map[string]any) error {
	return r.db.WithContext(ctx).
		Model(&models.ModelTestSession{}).
		Where("id = ?", id).
		Updates(fields).Error
}

// ModelTestSessionFilter 列表筛选条件。
type ModelTestSessionFilter struct {
	ProviderType string
	FinalResult  string
	Keyword      string
	CreatedFrom  *time.Time
	CreatedTo    *time.Time
	CreatedBy    int64 // 0 = 不限
	Limit        int
	Offset       int
}

func (r *ModelTestSessionRepo) List(ctx context.Context, f ModelTestSessionFilter) (items []models.ModelTestSession, total int64, err error) {
	q := r.db.WithContext(ctx).Model(&models.ModelTestSession{})
	if f.ProviderType != "" {
		q = q.Where("provider_type = ?", f.ProviderType)
	}
	if f.FinalResult != "" {
		q = q.Where("final_result = ?", f.FinalResult)
	}
	if f.Keyword != "" {
		like := "%" + f.Keyword + "%"
		q = q.Where("label LIKE ? OR model LIKE ? OR base_url LIKE ?", like, like, like)
	}
	if f.CreatedFrom != nil {
		q = q.Where("created_at >= ?", *f.CreatedFrom)
	}
	if f.CreatedTo != nil {
		q = q.Where("created_at <= ?", *f.CreatedTo)
	}
	if f.CreatedBy > 0 {
		q = q.Where("created_by = ?", f.CreatedBy)
	}
	if err = q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 20
	}
	err = q.Order("created_at DESC").Limit(f.Limit).Offset(f.Offset).Find(&items).Error
	return
}
