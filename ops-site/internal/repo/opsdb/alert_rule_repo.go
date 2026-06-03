package opsdb

import (
	"context"

	"gorm.io/gorm"
)

type AlertRuleFilter struct {
	Enabled *bool
	Kind    string
}

func ListAlertRules(ctx context.Context, db *gorm.DB, f AlertRuleFilter) ([]AlertRule, int64, error) {
	q := db.WithContext(ctx).Model(&AlertRule{})
	if f.Enabled != nil {
		q = q.Where("enabled = ?", *f.Enabled)
	}
	if f.Kind != "" {
		q = q.Where("kind = ?", f.Kind)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rules []AlertRule
	err := q.Find(&rules).Error
	return rules, total, err
}

func CreateAlertRule(ctx context.Context, db *gorm.DB, r *AlertRule) error {
	return db.WithContext(ctx).Create(r).Error
}

func UpdateAlertRule(ctx context.Context, db *gorm.DB, id int64, fields map[string]any) error {
	return db.WithContext(ctx).Model(&AlertRule{}).Where("id = ?", id).Updates(fields).Error
}

func SoftDeleteAlertRule(ctx context.Context, db *gorm.DB, id int64) error {
	return db.WithContext(ctx).Model(&AlertRule{}).Where("id = ?", id).
		Update("enabled", false).Error
}

func GetAlertRule(ctx context.Context, db *gorm.DB, id int64) (*AlertRule, error) {
	var r AlertRule
	err := db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	return &r, err
}
