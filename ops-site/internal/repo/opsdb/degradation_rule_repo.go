package opsdb

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"gorm.io/gorm"
)

type DegradationRuleRepo struct {
	db *gorm.DB
}

func NewDegradationRuleRepo(db *gorm.DB) *DegradationRuleRepo {
	return &DegradationRuleRepo{db: db}
}

// GetEnabled 获取所有启用的规则
func (r *DegradationRuleRepo) GetEnabled(ctx context.Context) ([]models.DegradationRule, error) {
	var rules []models.DegradationRule
	err := r.db.WithContext(ctx).
		Where("enabled = ?", true).
		Order("id ASC").
		Find(&rules).Error
	return rules, err
}

// GetByID 根据 ID 获取规则
func (r *DegradationRuleRepo) GetByID(ctx context.Context, id int64) (*models.DegradationRule, error) {
	var rule models.DegradationRule
	err := r.db.WithContext(ctx).First(&rule, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &rule, nil
}

// List 列表查询
func (r *DegradationRuleRepo) List(ctx context.Context) ([]models.DegradationRule, error) {
	var rules []models.DegradationRule
	err := r.db.WithContext(ctx).
		Order("id ASC").
		Find(&rules).Error
	return rules, err
}

// Create 创建规则
func (r *DegradationRuleRepo) Create(ctx context.Context, rule *models.DegradationRule) error {
	return r.db.WithContext(ctx).Create(rule).Error
}

// Update 更新规则
func (r *DegradationRuleRepo) Update(ctx context.Context, rule *models.DegradationRule) error {
	return r.db.WithContext(ctx).Save(rule).Error
}

// Delete 删除规则
func (r *DegradationRuleRepo) Delete(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Delete(&models.DegradationRule{}, id).Error
}
