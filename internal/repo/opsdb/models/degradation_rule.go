package models

import "time"

// DegradationRule 失败趋势规则
type DegradationRule struct {
	ID          int64     `gorm:"primaryKey;autoIncrement"`
	Name        string    `gorm:"type:text;not null"`
	Type        string    `gorm:"type:text;not null"` // consecutive_fail | window_fail_count
	FailCount   *int      `gorm:"type:integer"`       // consecutive_fail 用
	WindowSec   *int      `gorm:"type:integer"`       // window_fail_count 用
	WindowCount *int      `gorm:"type:integer"`       // window_fail_count 用
	Action      string    `gorm:"type:text;not null;default:disable"` // disable | alert | noop
	Enabled     bool      `gorm:"type:boolean;not null;default:true"`
	ConfigJSON  string    `gorm:"type:text"` // 预留扩展参数
	CreatedAt   time.Time `gorm:"autoCreateTime"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime"`
}

func (DegradationRule) TableName() string {
	return "degradation_rule"
}
