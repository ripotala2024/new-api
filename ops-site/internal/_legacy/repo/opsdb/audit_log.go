package opsdb

import "time"

type AuditLog struct {
	Id         int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Ts         time.Time `json:"ts" gorm:"not null"`
	Actor      string    `json:"actor" gorm:"not null"` // user 或 ops-site:auto
	ObjectType string    `json:"object_type" gorm:"not null"`
	ObjectId   string    `json:"object_id"`
	Action     string    `json:"action" gorm:"not null"`
	BeforeJson string    `json:"before_json"`
	AfterJson  string    `json:"after_json"`
	Context    string    `json:"context"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (AuditLog) TableName() string { return "audit_log" }
