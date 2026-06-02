package opsdb

import "time"

type BalanceHistory struct {
	Id          int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ChannelId   int64     `json:"channel_id" gorm:"not null"`
	Balance     float64   `json:"balance"`
	Unit        string    `json:"unit"`
	Unsupported bool      `json:"unsupported" gorm:"not null;default:false"`
	Ts          time.Time `json:"ts" gorm:"not null;index"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (BalanceHistory) TableName() string { return "balance_history" }
