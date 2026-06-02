package opsdb

import "time"

type BalanceThreshold struct {
	Id           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId    int64     `json:"channel_id" gorm:"not null;uniqueIndex:uniq_balance_threshold_channel"`
	EnoughAbove  float64   `json:"enough_above"`
	WarnBelow    float64   `json:"warn_below"`
	LowBelow     float64   `json:"low_below"`
	Unit         string    `json:"unit" gorm:"not null;default:'USD'"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (BalanceThreshold) TableName() string { return "balance_threshold" }
