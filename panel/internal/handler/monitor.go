package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/monitor"
	"github.com/QuantumNous/new-api-panel/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/jmoiron/sqlx"
)

var (
	monitorPoller   *monitor.Poller
	monitorSQLiteDB *sqlx.DB
)

// InitMonitor 由 main.go 调用，注入依赖
func InitMonitor(poller *monitor.Poller, sqliteDB *sqlx.DB) {
	monitorPoller = poller
	monitorSQLiteDB = sqliteDB
}

// MonitorSSE SSE 实时推送错误流
func MonitorSSE(c *gin.Context) {
	ch := monitorPoller.Subscribe()
	defer monitorPoller.Unsubscribe(ch)

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	flusher, _ := c.Writer.(http.Flusher)

	for {
		select {
		case ce, ok := <-ch:
			if !ok {
				return
			}
			data, _ := json.Marshal(ce)
			fmt.Fprintf(c.Writer, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		case <-c.Request.Context().Done():
			return
		}
	}
}

// MonitorErrors 错误列表（分页、筛选）
func MonitorErrors(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"data": []interface{}{}, "message": "use SSE for real-time errors"})
}

// MonitorStats 统计概览
func MonitorStats(c *gin.Context) {
	var stats struct {
		Level1 int `db:"level1" json:"level1"`
		Level2 int `db:"level2" json:"level2"`
		Level3 int `db:"level3" json:"level3"`
	}

	monitorSQLiteDB.Get(&stats.Level1,
		"SELECT COUNT(*) FROM alert_history WHERE level = 1 AND created_at > datetime('now', '-1 hour')")
	monitorSQLiteDB.Get(&stats.Level2,
		"SELECT COUNT(*) FROM alert_history WHERE level = 2 AND created_at > datetime('now', '-1 hour')")
	monitorSQLiteDB.Get(&stats.Level3,
		"SELECT COUNT(*) FROM alert_history WHERE level = 3 AND created_at > datetime('now', '-1 hour')")

	c.JSON(http.StatusOK, gin.H{"data": stats})
}

// GetDutyConfig 获取值班配置
func GetDutyConfig(c *gin.Context) {
	var cfg store.DutyConfig
	err := monitorSQLiteDB.Get(&cfg, "SELECT * FROM duty_config WHERE id = 1")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	duty := monitor.NewDutyChecker()
	onDuty := duty.IsOnDuty(&cfg, time.Now())

	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"config":  cfg,
		"on_duty": onDuty,
	}})
}

// UpdateDutyConfig 更新值班配置
func UpdateDutyConfig(c *gin.Context) {
	var req struct {
		WorkStart string `json:"work_start"`
		WorkEnd   string `json:"work_end"`
		WorkDays  string `json:"work_days"`
		Timezone  string `json:"timezone"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	_, err := monitorSQLiteDB.Exec(
		`UPDATE duty_config SET work_start = ?, work_end = ?, work_days = ?, timezone = ?, updated_at = CURRENT_TIMESTAMP WHERE id = 1`,
		req.WorkStart, req.WorkEnd, req.WorkDays, req.Timezone)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "ok"})
}

// OverrideDuty 手动切换值班状态
func OverrideDuty(c *gin.Context) {
	var req struct {
		ManualOverride int `json:"manual_override"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	_, err := monitorSQLiteDB.Exec(
		"UPDATE duty_config SET manual_override = ?, updated_at = CURRENT_TIMESTAMP WHERE id = 1",
		req.ManualOverride)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "ok"})
}

// GetAlertRules 获取告警规则列表
func GetAlertRules(c *gin.Context) {
	var rules []store.AlertRule
	err := monitorSQLiteDB.Select(&rules, "SELECT * FROM alert_rules ORDER BY id DESC")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rules})
}

// CreateAlertRule 新增告警规则
func CreateAlertRule(c *gin.Context) {
	var req store.AlertRule
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := monitorSQLiteDB.Exec(
		`INSERT INTO alert_rules (error_code, error_type, status_code, keyword, level, enabled)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		req.ErrorCode, req.ErrorType, req.StatusCode, req.Keyword, req.Level, req.Enabled)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	id, _ := result.LastInsertId()
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"id": id}})
}

// UpdateAlertRule 更新告警规则
func UpdateAlertRule(c *gin.Context) {
	id := c.Param("id")
	var req store.AlertRule
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	_, err := monitorSQLiteDB.Exec(
		`UPDATE alert_rules SET error_code = ?, error_type = ?, status_code = ?, keyword = ?, level = ?, enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		req.ErrorCode, req.ErrorType, req.StatusCode, req.Keyword, req.Level, req.Enabled, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "ok"})
}

// DeleteAlertRule 删除告警规则
func DeleteAlertRule(c *gin.Context) {
	id := c.Param("id")
	_, err := monitorSQLiteDB.Exec("DELETE FROM alert_rules WHERE id = ?", id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "ok"})
}

// GetAlertHistory 告警发送历史
func GetAlertHistory(c *gin.Context) {
	limit := 100
	if l := c.Query("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 && v <= 500 {
			limit = v
		}
	}

	var history []store.AlertHistory
	err := monitorSQLiteDB.Select(&history,
		"SELECT * FROM alert_history ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": history})
}
