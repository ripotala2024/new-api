package opsdb

import "time"

// BalanceThreshold 站点余额阈值配置
// Story 3.2: 用于三态阈值判定 (sufficient | warning | insufficient)
type BalanceThreshold struct {
	ID            int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	StationID     int64     `json:"station_id" gorm:"not null;uniqueIndex:idx_balance_threshold_station;constraint:OnDelete:CASCADE"`
	SufficientMin float64   `json:"sufficient_min" gorm:"not null;type:numeric(15,6)"`
	WarningMin    float64   `json:"warning_min" gorm:"not null;type:numeric(15,6)"`
	CreatedAt     time.Time `json:"created_at" gorm:"not null;autoCreateTime"`
	UpdatedAt     time.Time `json:"updated_at" gorm:"not null;autoUpdateTime"`
}

func (BalanceThreshold) TableName() string { return "balance_threshold" }
