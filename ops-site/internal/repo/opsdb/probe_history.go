package opsdb

import "time"

type ProbeHistory struct {
	Id         int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId  int64     `json:"channel_id" gorm:"not null"`
	Endpoint   string    `json:"endpoint"`
	HTTPStatus int       `json:"http_status"`
	ErrMsg     string    `json:"err_msg"`
	LatencyMs  int       `json:"latency_ms"`
	Source     string    `json:"source" gorm:"not null;default:'cron'"` // cron | manual
	Ts         time.Time `json:"ts" gorm:"not null;index"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (ProbeHistory) TableName() string { return "probe_history" }
