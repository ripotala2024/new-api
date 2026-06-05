package opsdb

import (
	"context"

	"gorm.io/gorm"
)

// CreatePortalLink 创建 portal_link 行。
// 移除 Enabled 字段的 `default:true` tag 后，GORM 会正常写入 false（review finding #2）。
func CreatePortalLink(ctx context.Context, db *gorm.DB, pl *PortalLink) error {
	return db.WithContext(ctx).Create(pl).Error
}

func FindEnabledPortalLinks(ctx context.Context, db *gorm.DB) ([]PortalLink, error) {
	var out []PortalLink
	err := db.WithContext(ctx).
		Where("enabled = ?", true).
		Order("category ASC, display_order ASC, id ASC").
		Find(&out).Error
	return out, err
}

func FindAllPortalLinks(ctx context.Context, db *gorm.DB) ([]PortalLink, error) {
	var out []PortalLink
	err := db.WithContext(ctx).
		Order("category ASC, display_order ASC, id ASC").
		Find(&out).Error
	return out, err
}

func FindPortalLinkByID(ctx context.Context, db *gorm.DB, id int64) (*PortalLink, error) {
	var pl PortalLink
	if err := db.WithContext(ctx).First(&pl, id).Error; err != nil {
		return nil, err
	}
	return &pl, nil
}

func UpdatePortalLink(ctx context.Context, db *gorm.DB, id int64, fields map[string]any) error {
	return db.WithContext(ctx).Model(&PortalLink{}).Where("id = ?", id).Updates(fields).Error
}

func SetPortalLinkEnabled(ctx context.Context, db *gorm.DB, id int64, enabled bool) error {
	return db.WithContext(ctx).Model(&PortalLink{}).Where("id = ?", id).
		Update("enabled", enabled).Error
}

func CountPortalLinks(ctx context.Context, db *gorm.DB) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&PortalLink{}).Count(&n).Error
	return n, err
}
