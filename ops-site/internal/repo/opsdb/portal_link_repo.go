package opsdb

import (
	"context"

	"gorm.io/gorm"
)

// CreatePortalLink 用二段写入处理 PortalLink.Enabled 的 GORM `default:true` 约束：
// GORM v2 对带 default tag 的字段，若值为 Go zero value（bool false），插入时会被
// 强制替换为 default 值；Select 列表也无效。所以先 Create 拿 ID，若调用方显式传入
// enabled=false，再单独 Update 修正。
func CreatePortalLink(ctx context.Context, db *gorm.DB, pl *PortalLink) error {
	requestedEnabled := pl.Enabled
	db = db.WithContext(ctx)
	if err := db.Create(pl).Error; err != nil {
		return err
	}
	if !requestedEnabled {
		return db.Model(&PortalLink{}).Where("id = ?", pl.Id).Update("enabled", false).Error
	}
	return nil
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
