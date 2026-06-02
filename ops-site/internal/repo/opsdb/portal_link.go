package opsdb

import "time"

// Why: D1.1 表名严格单数；GORM 默认复数化在此处会与 baseline DDL 冲突
type PortalLink struct {
	Id           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name         string    `json:"name" gorm:"not null"`
	URL          string    `json:"url" gorm:"column:url;not null"`
	Region       string    `json:"region"`
	Icon         string    `json:"icon"`
	Category     string    `json:"category"`
	DisplayOrder int       `json:"display_order" gorm:"not null;default:0"`
	Enabled      bool      `json:"enabled" gorm:"not null;default:true"`
	OpenMode     string    `json:"open_mode" gorm:"not null;default:'new_tab'"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (PortalLink) TableName() string { return "portal_link" }
