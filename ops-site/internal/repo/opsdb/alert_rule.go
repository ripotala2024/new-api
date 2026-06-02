package opsdb

import "time"

type AlertRule struct {
	Id              int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name            string    `json:"name" gorm:"not null"`
	Enabled         bool      `json:"enabled" gorm:"not null;default:true"`
	Kind            string    `json:"kind" gorm:"not null"`
	Params          string    `json:"params" gorm:"not null"`
	Channels        string    `json:"channels" gorm:"not null"` // JSON 数组：["dingtalk","email","webhook"]
	DedupWindowSec  int       `json:"dedup_window_sec" gorm:"not null;default:900"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (AlertRule) TableName() string { return "alert_rule" }
