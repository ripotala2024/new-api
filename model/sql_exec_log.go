package model

import (
	"github.com/QuantumNous/new-api/common"
)

// SqlExecLog 审计日志
type SqlExecLog struct {
	Id               int64  `json:"id" gorm:"primaryKey"`
	TemplateName     string `json:"template_name" gorm:"type:varchar(128);index"`
	DbOp             string `json:"db_op" gorm:"type:varchar(8)"`
	ParamsJSON       string `json:"params_json" gorm:"type:text"`
	ExecutorUserID   int    `json:"executor_user_id" gorm:"index"`
	ExecutorUsername string `json:"executor_username" gorm:"type:varchar(64)"`
	SourceIP         string `json:"source_ip" gorm:"type:varchar(64);index"`
	Status           string `json:"status" gorm:"type:varchar(16);index"`
	RowCount         int    `json:"row_count"`
	ErrorMsg         string `json:"error_msg" gorm:"type:varchar(512)"`
	DurationMs       int    `json:"duration_ms"`
	CreatedAt        int64  `json:"created_at" gorm:"bigint;index"`
}

func (SqlExecLog) TableName() string { return "sql_exec_logs" }

// 状态常量
const (
	SqlExecStatusSuccess         = "success"
	SqlExecStatusForbidden       = "forbidden"
	SqlExecStatusValidationError = "validation_error"
	SqlExecStatusSqlError        = "sql_error"
	SqlExecStatusTimeout         = "timeout"
)

// CreateSqlExecLog 写一条审计日志，自动填 created_at
func CreateSqlExecLog(l *SqlExecLog) error {
	if l.CreatedAt == 0 {
		l.CreatedAt = common.GetTimestamp() * 1000
	}
	if len(l.ErrorMsg) > 512 {
		l.ErrorMsg = l.ErrorMsg[:509] + "..."
	}
	return DB.Create(l).Error
}

// SqlExecLogFilter 查询过滤条件
type SqlExecLogFilter struct {
	TemplateName string
	UserID       int
	Status       string
	StartMs      int64
	EndMs        int64
}

// SearchSqlExecLogs 分页查询审计日志（admin 用）
func SearchSqlExecLogs(filter SqlExecLogFilter, offset, limit int) ([]*SqlExecLog, int64, error) {
	tx := DB.Model(&SqlExecLog{})
	if filter.TemplateName != "" {
		tx = tx.Where("template_name = ?", filter.TemplateName)
	}
	if filter.UserID > 0 {
		tx = tx.Where("executor_user_id = ?", filter.UserID)
	}
	if filter.Status != "" {
		tx = tx.Where("status = ?", filter.Status)
	}
	if filter.StartMs > 0 {
		tx = tx.Where("created_at >= ?", filter.StartMs)
	}
	if filter.EndMs > 0 {
		tx = tx.Where("created_at <= ?", filter.EndMs)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []*SqlExecLog
	if err := tx.Order("created_at DESC").Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// PurgeOldSqlExecLogs 删除 cutoffMs 之前的审计日志
func PurgeOldSqlExecLogs(cutoffMs int64) (int64, error) {
	res := DB.Where("created_at < ?", cutoffMs).Delete(&SqlExecLog{})
	return res.RowsAffected, res.Error
}
