package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// LoginLog 登录审计日志独立存储（与统一 logs 表解耦）。
// 整表即登录日志，无需 Type 字段区分。
// login_method 提为独立列便于 DB 层筛选；Other 保留 op/user_agent 等结构化信息，
// 供前端在渲染期本地化展示（沿用统一日志的 Other.op 渲染契约）。
type LoginLog struct {
	Id          int    `json:"id"`
	UserId      int    `json:"user_id" gorm:"index;index:idx_login_user_id_id,priority:1"`
	Username    string `json:"username" gorm:"index;default:''"`
	CreatedAt   int64  `json:"created_at" gorm:"bigint;index:idx_login_created_at"`
	LoginMethod string `json:"login_method" gorm:"index;default:''"`
	Ip          string `json:"ip" gorm:"index;default:''"`
	Content     string `json:"content"`
	Other       string `json:"other"`
}

func (LoginLog) TableName() string {
	return "login_logs"
}

// formatUserLoginLogs 普通用户查询时对 Other 做脱敏并重排展示 id。
// 登录日志的 Other 当前不含敏感字段（仅 op/login_method/user_agent），
// 仍按统一日志的约定剥离潜在管理员字段，保持前向兼容。
func formatUserLoginLogs(logs []*LoginLog, startIdx int) {
	for i := range logs {
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			delete(otherMap, "admin_info")
			delete(otherMap, "audit_info")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
		logs[i].Id = startIdx + i + 1
	}
}

// applyLoginLogFilters 应用管理员/用户登录日志查询的公共过滤条件。
func applyLoginLogFilters(tx *gorm.DB, loginMethod string, ip string, startTimestamp int64, endTimestamp int64) (*gorm.DB, error) {
	if loginMethod != "" {
		tx = tx.Where("login_logs.login_method = ?", loginMethod)
	}
	if ip != "" {
		tx = tx.Where("login_logs.ip = ?", ip)
	}
	if startTimestamp != 0 {
		tx = tx.Where("login_logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("login_logs.created_at <= ?", endTimestamp)
	}
	return tx, nil
}

// GetAllLoginLogs 管理员查询全部登录日志。
func GetAllLoginLogs(startTimestamp int64, endTimestamp int64, username string, loginMethod string, ip string, startIdx int, num int) (logs []*LoginLog, total int64, err error) {
	tx := LOG_DB.Model(&LoginLog{})
	if tx, err = applyExplicitLogTextFilter(tx, "login_logs.username", username); err != nil {
		return nil, 0, err
	}
	if tx, err = applyLoginLogFilters(tx, loginMethod, ip, startTimestamp, endTimestamp); err != nil {
		return nil, 0, err
	}
	if err = tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err = tx.Order("login_logs.created_at desc, login_logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	return logs, total, nil
}

// GetUserLoginLogs 普通用户查询自己的登录日志。
func GetUserLoginLogs(userId int, startTimestamp int64, endTimestamp int64, loginMethod string, ip string, startIdx int, num int) (logs []*LoginLog, total int64, err error) {
	tx := LOG_DB.Model(&LoginLog{}).Where("login_logs.user_id = ?", userId)
	if tx, err = applyLoginLogFilters(tx, loginMethod, ip, startTimestamp, endTimestamp); err != nil {
		return nil, 0, err
	}
	if err = tx.Limit(logSearchCountLimit).Count(&total).Error; err != nil {
		common.SysError("failed to count user login logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	err = tx.Order("login_logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user login logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	formatUserLoginLogs(logs, startIdx)
	return logs, total, nil
}

// DeleteOldLoginLogs 按时间清理过期登录日志，与 DeleteOldLog 联动调用。
func DeleteOldLoginLogs(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	var total int64 = 0
	for {
		if nil != ctx.Err() {
			return total, ctx.Err()
		}
		result := LOG_DB.Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&LoginLog{})
		if nil != result.Error {
			return total, result.Error
		}
		total += result.RowsAffected
		if result.RowsAffected < int64(limit) {
			break
		}
	}
	return total, nil
}
