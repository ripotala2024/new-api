package opsdb

import "time"

type CronRunHistory struct {
	Id         int64      `json:"id" gorm:"primaryKey;autoIncrement"`
	JobId      string     `json:"job_id" gorm:"not null"`
	StartedAt  time.Time  `json:"started_at" gorm:"not null"`
	FinishedAt *time.Time `json:"finished_at"`
	Status     string     `json:"status" gorm:"not null"` // success | fail | running
	ErrMsg     string     `json:"err_msg"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (CronRunHistory) TableName() string { return "cron_run_history" }
