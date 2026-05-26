package controller

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/sqltpl"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// ============== 请求/响应 ==============

type sqlExecRequest struct {
	Name   string                 `json:"name" binding:"required"`
	Params map[string]interface{} `json:"params"`
}

type sqlExecQueryData struct {
	Columns    []string        `json:"columns"`
	Rows       [][]interface{} `json:"rows"`
	RowCount   int             `json:"row_count"`
	DurationMs int             `json:"duration_ms"`
	Truncated  bool            `json:"truncated"`
}

type sqlExecExecData struct {
	RowCount   int `json:"row_count"`
	DurationMs int `json:"duration_ms"`
}

// ============== 主入口 ==============

// ExecuteSQL 处理 POST /api/sql/exec
func ExecuteSQL(c *gin.Context) {
	startedAt := time.Now()

	if !system_setting.SqlExecEnabled {
		writeSqlError(c, http.StatusForbidden, "feature_disabled", "sql exec is disabled", "", nil, startedAt)
		return
	}

	tpl, gormArgs, redacted, ok := prepareSqlExec(c, startedAt)
	if !ok {
		return
	}

	ctx, cancel := sqlExecContext(c, tpl)
	defer cancel()
	maxRows := sqlExecMaxRows(tpl)

	switch tpl.DbOp {
	case sqltpl.DbOpQuery:
		executeQuery(c, ctx, tpl, gormArgs, maxRows, redacted, startedAt)
	case sqltpl.DbOpExec:
		executeExec(c, ctx, tpl, gormArgs, redacted, startedAt)
	default:
		writeSqlError(c, http.StatusInternalServerError, "sql_static_invalid", "unknown db_op", tpl.Name, redacted, startedAt)
	}
}

func prepareSqlExec(c *gin.Context, startedAt time.Time) (*sqltpl.Template, []interface{}, map[string]interface{}, bool) {
	var req sqlExecRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		writeSqlError(c, http.StatusBadRequest, "param_invalid", "bad json: "+err.Error(), "", nil, startedAt)
		return nil, nil, nil, false
	}

	tpl, ok := service.GetTemplate(req.Name)
	if !ok {
		writeSqlError(c, http.StatusNotFound, "template_not_found", "template not found or disabled: "+req.Name, req.Name, nil, startedAt)
		return nil, nil, nil, false
	}
	if !checkSqlExecAccess(c, tpl, startedAt) {
		return nil, nil, nil, false
	}

	args, redacted, err := sqltpl.BindParams(tpl.Params, req.Params)
	if err != nil {
		writeSqlError(c, http.StatusBadRequest, "param_invalid", err.Error(), req.Name, nil, startedAt)
		return nil, nil, nil, false
	}
	if err := sqltpl.Validate(tpl.SQLText, tpl.DbOp); err != nil {
		writeSqlError(c, http.StatusInternalServerError, "sql_static_invalid", err.Error(), req.Name, redacted, startedAt)
		return nil, nil, nil, false
	}
	gormArgs := make([]interface{}, 0, len(args))
	for _, a := range args {
		gormArgs = append(gormArgs, a)
	}
	return tpl, gormArgs, redacted, true
}

func checkSqlExecAccess(c *gin.Context, tpl *sqltpl.Template, startedAt time.Time) bool {
	// 模板级 IP 白名单（空则继承全局，已被 middleware.SqlIPWhitelist 通过）
	if len(tpl.AllowedIPs) > 0 {
		if !common.IsIpInCIDRList(common.ParseIP(c.ClientIP()), tpl.AllowedIPs) {
			writeSqlError(c, http.StatusForbidden, "ip_forbidden", "ip not allowed for template", tpl.Name, nil, startedAt)
			return false
		}
	}

	// 角色校验
	if c.GetInt("role") < tpl.MinRole {
		writeSqlError(c, http.StatusForbidden, "role_forbidden", "role below template min_role", tpl.Name, nil, startedAt)
		return false
	}
	return true
}

func sqlExecContext(c *gin.Context, tpl *sqltpl.Template) (context.Context, context.CancelFunc) {
	timeout := time.Duration(tpl.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return context.WithTimeout(c.Request.Context(), timeout)
}

func sqlExecMaxRows(tpl *sqltpl.Template) int {
	maxRows := tpl.MaxRows
	if maxRows <= 0 || maxRows > system_setting.SqlExecMaxRowsHardLimit {
		maxRows = system_setting.SqlExecMaxRowsHardLimit
	}
	return maxRows
}

// executeQuery 走 db.Raw + Rows() 流式扫描，截断到 maxRows
func executeQuery(c *gin.Context, ctx context.Context, tpl *sqltpl.Template, args []interface{}, maxRows int, redacted map[string]interface{}, startedAt time.Time) {
	rows, err := model.DB.WithContext(ctx).Raw(tpl.SQLText, args...).Rows()
	if err != nil {
		status := classifySqlError(ctx, err)
		writeSqlError(c, sqlErrorHTTPStatus(status), sqlErrorCode(status), err.Error(), tpl.Name, redacted, startedAt)
		return
	}
	defer rows.Close()

	cols, out, truncated, err := scanSqlRows(rows, maxRows)
	if err != nil {
		writeSqlError(c, http.StatusInternalServerError, "sql_exec_error", err.Error(), tpl.Name, redacted, startedAt)
		return
	}

	durationMs := int(time.Since(startedAt).Milliseconds())
	writeSqlAudit(tpl, redacted, c, model.SqlExecStatusSuccess, len(out), "", durationMs)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": sqlExecQueryData{
			Columns:    cols,
			Rows:       out,
			RowCount:   len(out),
			DurationMs: durationMs,
			Truncated:  truncated,
		},
	})
}

func scanSqlRows(rows interface {
	Columns() ([]string, error)
	Next() bool
	Scan(dest ...interface{}) error
	Err() error
}, maxRows int) ([]string, [][]interface{}, bool, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, false, err
	}

	out := make([][]interface{}, 0, 64)
	truncated := false
	for rows.Next() {
		if len(out) >= maxRows {
			truncated = true
			break
		}
		holders := make([]interface{}, len(cols))
		ptrs := make([]interface{}, len(cols))
		for i := range holders {
			ptrs[i] = &holders[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, false, err
		}
		out = append(out, normalizeSqlRow(holders))
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	return cols, out, truncated, nil
}

func normalizeSqlRow(row []interface{}) []interface{} {
	// driver 返回的 []byte 转 string，便于 JSON 序列化
	for i, v := range row {
		if b, ok := v.([]byte); ok {
			row[i] = string(b)
		}
	}
	return row
}

// executeExec 走 db.Exec
func executeExec(c *gin.Context, ctx context.Context, tpl *sqltpl.Template, args []interface{}, redacted map[string]interface{}, startedAt time.Time) {
	res := model.DB.WithContext(ctx).Exec(tpl.SQLText, args...)
	if res.Error != nil {
		status := classifySqlError(ctx, res.Error)
		writeSqlError(c, sqlErrorHTTPStatus(status), sqlErrorCode(status), res.Error.Error(), tpl.Name, redacted, startedAt)
		return
	}
	durationMs := int(time.Since(startedAt).Milliseconds())
	writeSqlAudit(tpl, redacted, c, model.SqlExecStatusSuccess, int(res.RowsAffected), "", durationMs)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": sqlExecExecData{
			RowCount:   int(res.RowsAffected),
			DurationMs: durationMs,
		},
	})
}

// ============== 错误响应 + 审计帮助函数 ==============

// writeSqlError 写错误响应 + 审计日志
func writeSqlError(c *gin.Context, httpStatus int, code, message, templateName string, redacted map[string]interface{}, startedAt time.Time) {
	durationMs := int(time.Since(startedAt).Milliseconds())
	auditStatus := codeToAuditStatus(code)

	// 记审计（异步，避免阻塞响应）
	userID := c.GetInt("id")
	username := c.GetString("username")
	clientIP := c.ClientIP()
	dbOp := ""
	if templateName != "" {
		if tpl, ok := service.GetTemplate(templateName); ok {
			dbOp = string(tpl.DbOp)
		}
	}
	paramsJSON := ""
	if redacted != nil {
		if b, err := common.Marshal(redacted); err == nil {
			paramsJSON = string(b)
		}
	}
	go func() {
		l := &model.SqlExecLog{
			TemplateName:     templateName,
			DbOp:             dbOp,
			ParamsJSON:       paramsJSON,
			ExecutorUserID:   userID,
			ExecutorUsername: username,
			SourceIP:         clientIP,
			Status:           auditStatus,
			ErrorMsg:         message,
			DurationMs:       durationMs,
		}
		if err := model.CreateSqlExecLog(l); err != nil {
			common.SysLog("sql-exec audit insert failed: " + err.Error())
		}
	}()

	common.SysLog("sql-exec error: tpl=" + templateName + " code=" + code + " msg=" + message)
	c.JSON(httpStatus, gin.H{
		"success": false,
		"code":    code,
		"message": message,
	})
}

// writeSqlAudit 成功路径异步审计
func writeSqlAudit(tpl *sqltpl.Template, redacted map[string]interface{}, c *gin.Context, status string, rowCount int, errMsg string, durationMs int) {
	userID := c.GetInt("id")
	username := c.GetString("username")
	clientIP := c.ClientIP()
	paramsJSON := ""
	if redacted != nil {
		if b, err := common.Marshal(redacted); err == nil {
			paramsJSON = string(b)
		}
	}
	go func() {
		l := &model.SqlExecLog{
			TemplateName:     tpl.Name,
			DbOp:             string(tpl.DbOp),
			ParamsJSON:       paramsJSON,
			ExecutorUserID:   userID,
			ExecutorUsername: username,
			SourceIP:         clientIP,
			Status:           status,
			RowCount:         rowCount,
			ErrorMsg:         errMsg,
			DurationMs:       durationMs,
		}
		if err := model.CreateSqlExecLog(l); err != nil {
			common.SysLog("sql-exec audit insert failed: " + err.Error())
		}
	}()
	common.SysLog("sql-exec ok: tpl=" + tpl.Name + " rows=" + strconv.Itoa(rowCount) + " duration=" + strconv.Itoa(durationMs) + "ms")
}

// classifySqlError 把 GORM/driver 报错分类为审计 status
func classifySqlError(ctx context.Context, err error) string {
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded {
		return model.SqlExecStatusTimeout
	}
	return model.SqlExecStatusSqlError
}

func sqlErrorHTTPStatus(auditStatus string) int {
	switch auditStatus {
	case model.SqlExecStatusTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}

func sqlErrorCode(auditStatus string) string {
	switch auditStatus {
	case model.SqlExecStatusTimeout:
		return "sql_timeout"
	default:
		return "sql_exec_error"
	}
}

// codeToAuditStatus 把 HTTP 错误业务 code 字符串映射到审计 status
func codeToAuditStatus(code string) string {
	switch code {
	case "feature_disabled", "ip_forbidden", "role_forbidden":
		return model.SqlExecStatusForbidden
	case "param_invalid", "template_not_found", "b64_decode_error", "sql_static_invalid":
		return model.SqlExecStatusValidationError
	case "sql_timeout":
		return model.SqlExecStatusTimeout
	default:
		return model.SqlExecStatusSqlError
	}
}
