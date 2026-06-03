package models

import "time"

// ProbeHistory 探活记录
type ProbeHistory struct {
	ID        int64     `gorm:"primaryKey"`
	ChannelID int64     `gorm:"not null;index"`
	Success   bool      `gorm:"not null"`
	Ts        time.Time `gorm:"not null;index"`
	Latency   *int64    `gorm:"type:integer"` // 毫秒，失败时为 null
	ErrMsg    string    `gorm:"type:text"`
}

func (ProbeHistory) TableName() string {
	return "probe_history"
}
