package opsdb

import "time"

// Why: dedup_key 故意非 UNIQUE — FR-22 抖动期 900s 去重靠应用层
// SELECT WHERE dedup_key=? AND ts>now()-window 实现，UNIQUE 会让同 key 永久挡死。
type AlertHistory struct {
	Id        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	RuleId    int64     `json:"rule_id" gorm:"not null"`
	Ts        time.Time `json:"ts" gorm:"not null"`
	Channel   string    `json:"channel" gorm:"not null"`
	Payload   string    `json:"payload" gorm:"not null"`
	OK        bool      `json:"ok" gorm:"not null"`
	ErrMsg    string    `json:"err_msg"`
	DedupKey  string    `json:"dedup_key" gorm:"not null;index:idx_alert_history_dedup"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (AlertHistory) TableName() string { return "alert_history" }
