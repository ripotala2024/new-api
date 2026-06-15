package opsdb

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// SystemConfigRepo 自有 SQLite 中 system_config 表的 CRUD 封装。
// 只暴露 GetValue/SetValue —— 业务上 system_config 永远是 key/value 形态。
type SystemConfigRepo struct {
	db *gorm.DB
}

func NewSystemConfigRepo(db *gorm.DB) *SystemConfigRepo {
	return &SystemConfigRepo{db: db}
}

// GetValue 不存在返回 ""（不报错），便于"无配置走默认值"场景。
func (r *SystemConfigRepo) GetValue(ctx context.Context, key string) (string, error) {
	var row SystemConfig
	err := r.db.WithContext(ctx).Where("key = ?", key).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return row.Value, nil
}

// SetValue 不存在则 INSERT，存在则 UPDATE。GORM 跨库不支持 ON CONFLICT，故拆 SELECT+UPDATE/INSERT。
func (r *SystemConfigRepo) SetValue(ctx context.Context, key, value, updatedBy string) error {
	var existing SystemConfig
	err := r.db.WithContext(ctx).Where("key = ?", key).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.WithContext(ctx).Create(&SystemConfig{
			Key: key, Value: value, UpdatedBy: updatedBy,
		}).Error
	}
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Model(&SystemConfig{}).
		Where("key = ?", key).
		Updates(map[string]any{"value": value, "updated_by": updatedBy}).Error
}
