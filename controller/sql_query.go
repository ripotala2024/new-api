package controller

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

type sqlQueryRequest struct {
	SQL     string `json:"sql" binding:"required"`
	MaxRows int    `json:"max_rows"`
}

// ExecuteRawQuery 处理 POST /api/sql/query — 受控只读直发。
// 受 SqlExecEnabled && SqlQueryPassthroughEnabled 双开关 + SELECT 护栏 +
// 行数上限 + sql_exec_logs 审计四重约束。仅 query（只读）类用，exec 类仍走模板登记。
func ExecuteRawQuery(c *gin.Context) {
	startedAt := time.Now()
	if !system_setting.SqlExecEnabled || !system_setting.SqlQueryPassthroughEnabled {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "sql query passthrough disabled"})
		return
	}
	var req sqlQueryRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "bad json"})
		return
	}
	if err := validateReadOnlySQL(req.SQL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	maxRows := req.MaxRows
	if maxRows <= 0 || maxRows > system_setting.SqlExecMaxRowsHardLimit {
		maxRows = system_setting.SqlExecMaxRowsHardLimit
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	rows, err := model.DB.WithContext(ctx).Raw(req.SQL).Rows()
	if err != nil {
		writeRawQueryAudit(c, req.SQL, model.SqlExecStatusSqlError, 0, err.Error(), startedAt)
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	defer rows.Close()
	cols, out, truncated, err := scanSqlRows(rows, maxRows)
	if err != nil {
		writeRawQueryAudit(c, req.SQL, model.SqlExecStatusSqlError, 0, err.Error(), startedAt)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	durationMs := int(time.Since(startedAt).Milliseconds())
	writeRawQueryAudit(c, req.SQL, model.SqlExecStatusSuccess, len(out), "", startedAt)
	c.JSON(http.StatusOK, gin.H{
		"success": true, "message": "",
		"data": sqlExecQueryData{Columns: cols, Rows: out, RowCount: len(out), DurationMs: durationMs, Truncated: truncated},
	})
}

// writeRawQueryAudit 把裸 SQL 直发写入 sql_exec_logs（template_name 存截断后的 SQL，db_op=query）。
func writeRawQueryAudit(c *gin.Context, rawSQL, status string, rowCount int, errMsg string, startedAt time.Time) {
	name := rawSQL
	if len(name) > 128 {
		name = name[:125] + "..."
	}
	durationMs := int(time.Since(startedAt).Milliseconds())
	userID := c.GetInt("id")
	username := c.GetString("username")
	clientIP := c.ClientIP()
	go func() {
		l := &model.SqlExecLog{
			TemplateName:     name,
			DbOp:             "query",
			ExecutorUserID:   userID,
			ExecutorUsername: username,
			SourceIP:         clientIP,
			Status:           status,
			RowCount:         rowCount,
			ErrorMsg:         errMsg,
			DurationMs:       durationMs,
		}
		if err := model.CreateSqlExecLog(l); err != nil {
			common.SysLog("sql-query audit insert failed: " + err.Error())
		}
	}()
	common.SysLog("sql-query " + status + ": rows=" + strconv.Itoa(rowCount) + " duration=" + strconv.Itoa(durationMs) + "ms")
}
