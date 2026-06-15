package models

import "time"

// DegradationRule 失败趋势规则
type DegradationRule struct {
	ID          int64     `gorm:"primaryKey"`
	Name        string    `gorm:"type:text;not null"`
	Type        string    `gorm:"type:text;not null"` // consecutive_fail | window_fail_count
	FailCount   *int64    `gorm:"type:integer"`       // consecutive_fail 用
	WindowSec   *int64    `gorm:"type:integer"`       // window_fail_count 用
	WindowCount *int64    `gorm:"type:integer"`       // window_fail_count 用
	Action      string    `gorm:"type:text;not null;default:disable"` // disable | alert | noop
	Enabled     bool      `gorm:"not null;default:1"`
	ConfigJSON  string    `gorm:"type:text"` // 预留扩展参数
	CreatedAt   time.Time `gorm:"autoCreateTime"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime"`
}

func (DegradationRule) TableName() string {
	return "degradation_rule"
}
