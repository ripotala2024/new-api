package opsdb

import "time"

type SystemConfig struct {
	Id        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Key       string    `json:"key" gorm:"column:key;not null;uniqueIndex:uniq_system_config_key"`
	Value     string    `json:"value"`
	UpdatedBy string    `json:"updated_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SystemConfig) TableName() string { return "system_config" }
