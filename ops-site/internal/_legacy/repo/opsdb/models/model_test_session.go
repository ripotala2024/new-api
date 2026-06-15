package models

import "time"

// ModelTestSession 渠道模型测试会话主表（Story 5.1）
type ModelTestSession struct {
	ID                int64      `json:"id" gorm:"primaryKey;autoIncrement"`
	ProviderType      string     `json:"provider_type" gorm:"type:text;not null;index:idx_session_provider"`
	BaseURL           string     `json:"base_url" gorm:"type:text;not null"`
	APIKeyEncrypted   string     `json:"-" gorm:"column:api_key_encrypted;type:text;not null"`
	APIKeyMasked      string     `json:"api_key_masked" gorm:"column:api_key_masked;type:text;not null"`
	Model             string     `json:"model" gorm:"type:text;not null"`
	Label             string     `json:"label" gorm:"type:text"`
	Step1Result       string     `json:"step1_result" gorm:"type:text;not null;default:'pending'"`
	Step2Result       string     `json:"step2_result" gorm:"type:text;not null;default:'pending'"`
	Step3Result       string     `json:"step3_result" gorm:"type:text;not null;default:'pending'"`
	Step3Note         string     `json:"step3_note" gorm:"type:text"`
	FinalResult       string     `json:"final_result" gorm:"type:text;not null;default:'pending';index:idx_session_final_created,priority:1"`
	FinalMode         string     `json:"final_mode" gorm:"type:text"`
	FinalNote         string     `json:"final_note" gorm:"type:text"`
	FinalizedAt       *time.Time `json:"finalized_at"`
	CreatedBy         int64      `json:"created_by" gorm:"not null;index:idx_session_creator_created,priority:1"`
	CreatedAt         time.Time  `json:"created_at" gorm:"index:idx_session_creator_created,priority:2,sort:desc;index:idx_session_final_created,priority:2,sort:desc"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

func (ModelTestSession) TableName() string { return "model_test_session" }
