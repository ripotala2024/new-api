package opsdb

import "time"

type ErrorAggregation struct {
	Id          int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId   int64     `json:"channel_id" gorm:"not null"`
	ErrorCode   string    `json:"error_code" gorm:"not null"`
	Source      string    `json:"source" gorm:"not null;default:'mainstation'"`
	WindowStart time.Time `json:"window_start" gorm:"not null"`
	WindowEnd   time.Time `json:"window_end" gorm:"not null"`
	Count       int       `json:"count" gorm:"not null"`
	Sample      string    `json:"sample"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (ErrorAggregation) TableName() string { return "error_aggregation" }
