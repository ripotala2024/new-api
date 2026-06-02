package opsdb

import "time"

type DegradationRule struct {
	Id        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name      string    `json:"name" gorm:"not null"`
	Enabled   bool      `json:"enabled" gorm:"not null;default:true"`
	Kind      string    `json:"kind" gorm:"not null"` // consecutive_fail | window_fail_count
	Params    string    `json:"params" gorm:"not null"`
	Action    string    `json:"action" gorm:"not null"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (DegradationRule) TableName() string { return "degradation_rule" }
