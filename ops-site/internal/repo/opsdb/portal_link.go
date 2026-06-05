package opsdb

import "time"

// Why: D1.1 表名严格单数；GORM 默认复数化在此处会与 baseline DDL 冲突
// Why no `default:true` on Enabled: GORM 对带 default tag 的 zero-value bool 会跳过写入，
// 导致 Create(enabled=false) 实际落库为 true。DB 层 default 由 baseline.sql 保证（review #2）。
type PortalLink struct {
	Id           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name         string    `json:"name" gorm:"not null"`
	URL          string    `json:"url" gorm:"column:url;not null"`
	Region       string    `json:"region"`
	Icon         string    `json:"icon"`
	Category     string    `json:"category"`
	DisplayOrder int       `json:"display_order" gorm:"not null;default:0"`
	Enabled      bool      `json:"enabled" gorm:"not null"`
	OpenMode     string    `json:"open_mode" gorm:"not null;default:'new_tab'"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (PortalLink) TableName() string { return "portal_link" }
