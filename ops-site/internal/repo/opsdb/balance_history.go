package opsdb

import (
	"database/sql"
	"time"
)

type BalanceHistory struct {
	ID        int64           `json:"id" gorm:"primaryKey;autoIncrement"`
	StationID int64           `json:"station_id" gorm:"not null;index:idx_balance_history_station_ts;constraint:OnDelete:CASCADE"`
	Ts        time.Time       `json:"ts" gorm:"not null;index:idx_balance_history_station_ts,idx_balance_history_ts"`
	Quota     sql.NullFloat64 `json:"quota" gorm:"type:numeric(15,6)"`
	UsedQuota sql.NullFloat64 `json:"used_quota" gorm:"type:numeric(15,6)"`
	Balance   sql.NullFloat64 `json:"balance" gorm:"type:numeric(15,6)"`
	Currency  sql.NullString  `json:"currency"`
	Status    sql.NullString  `json:"status"`                 // sufficient | warning | insufficient
	Source    string          `json:"source" gorm:"not null"` // cron | manual
	ErrorMsg  sql.NullString  `json:"error_msg"`
	CreatedAt time.Time       `json:"created_at" gorm:"not null;autoCreateTime"`
}

func (BalanceHistory) TableName() string { return "balance_history" }
