package models

import "time"

// ModelTestStep 模型测试单步明细（Story 5.1）
type ModelTestStep struct {
	ID           int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	SessionID    int64     `json:"session_id" gorm:"not null;index:idx_step_session_step_seq,priority:1"`
	StepNo       int       `json:"step_no" gorm:"not null;index:idx_step_session_step_seq,priority:2"`
	Seq          int       `json:"seq" gorm:"not null;index:idx_step_session_step_seq,priority:3"`
	QuestionID   string    `json:"question_id" gorm:"type:text"`
	Prompt       string    `json:"prompt" gorm:"type:text;not null"`
	Response     string    `json:"response" gorm:"type:text"`
	RawBody      string    `json:"raw_body" gorm:"type:text"`
	StatusCode   int       `json:"status_code" gorm:"not null;default:0"`
	LatencyMs    int64     `json:"latency_ms" gorm:"not null;default:0"`
	ErrorMessage string    `json:"error_message" gorm:"type:text"`
	Judgement    string    `json:"judgement" gorm:"type:text;not null;default:'pending'"`
	JudgeNote    string    `json:"judge_note" gorm:"type:text"`
	CreatedAt    time.Time `json:"created_at"`
}

func (ModelTestStep) TableName() string { return "model_test_step" }
