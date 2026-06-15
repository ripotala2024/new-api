package opsdb

import "time"

type UpstreamStation struct {
	ID           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name         string    `json:"name" gorm:"not null;uniqueIndex"`
	Type         string    `json:"type" gorm:"not null"` // new-api | sub2api | custom
	BaseURL      string    `json:"base_url" gorm:"not null"`
	UserTokenRef string    `json:"user_token_ref" gorm:"not null"`
	Enabled      bool      `json:"enabled" gorm:"not null;default:true"`
	CreatedAt    time.Time `json:"created_at" gorm:"not null;autoCreateTime"`
	UpdatedAt    time.Time `json:"updated_at" gorm:"not null;autoUpdateTime"`
}

func (UpstreamStation) TableName() string {
	return "upstream_station"
}
