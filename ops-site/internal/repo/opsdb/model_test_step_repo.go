package opsdb

import (
	"context"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"gorm.io/gorm"
)

// ModelTestStepRepo 模型测试单步明细 CRUD（Story 5.1）
type ModelTestStepRepo struct {
	db *gorm.DB
}

func NewModelTestStepRepo(db *gorm.DB) *ModelTestStepRepo {
	return &ModelTestStepRepo{db: db}
}

func (r *ModelTestStepRepo) Insert(ctx context.Context, s *models.ModelTestStep) error {
	return r.db.WithContext(ctx).Create(s).Error
}

func (r *ModelTestStepRepo) GetByID(ctx context.Context, id int64) (*models.ModelTestStep, error) {
	var s models.ModelTestStep
	if err := r.db.WithContext(ctx).First(&s, id).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// ListBySession 按 (step_no, seq) 升序返回某 session 的所有步骤
func (r *ModelTestStepRepo) ListBySession(ctx context.Context, sessionID int64) ([]models.ModelTestStep, error) {
	var steps []models.ModelTestStep
	err := r.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Order("step_no ASC, seq ASC").
		Find(&steps).Error
	return steps, err
}

// UpdateJudgement 仅人工判读字段，避免覆盖 raw_body 等 LLM 响应字段
func (r *ModelTestStepRepo) UpdateJudgement(ctx context.Context, id int64, judgement, note string) error {
	return r.db.WithContext(ctx).
		Model(&models.ModelTestStep{}).
		Where("id = ?", id).
		Updates(map[string]any{"judgement": judgement, "judge_note": note}).Error
}
