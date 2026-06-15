package models

import "time"

// ProbeHistory 探活历史记录
type ProbeHistory struct {
	ID           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelID    int       `json:"channel_id" gorm:"not null;index:idx_probe_history_channel_ts"`
	Endpoint     string    `json:"endpoint" gorm:"type:text"`
	HTTPStatus   int       `json:"http_status"`
	ErrorMsg     string    `json:"err_msg" gorm:"column:err_msg;type:text"` // baseline 列名是 err_msg
	DurationMs   int       `json:"latency_ms" gorm:"column:latency_ms"`      // baseline 列名是 latency_ms
	MetadataJSON string    `json:"metadata_json" gorm:"type:text"`           // Story 1.4: 上游元数据 JSON（models 列表等）
	Source       string    `json:"source" gorm:"type:text;not null;default:'cron'"`
	TS           time.Time `json:"ts" gorm:"not null;index:idx_probe_history_ts;index:idx_probe_history_channel_ts"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Success 返回探活是否成功（HTTPStatus 2xx 视为成功）
func (p *ProbeHistory) Success() bool {
	return p.HTTPStatus >= 200 && p.HTTPStatus < 300
}

// TableName 返回表名（Story 0.2 baseline 已建表）
func (ProbeHistory) TableName() string {
	return "probe_history"
}
