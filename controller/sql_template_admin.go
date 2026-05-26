package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/sqltpl"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

type sqlTemplateUpsertRequest struct {
	Name        string             `json:"name" binding:"required"`
	DbOp        string             `json:"db_op" binding:"required"`
	SqlText     string             `json:"sql_text" binding:"required"`
	Params      []sqltpl.ParamSpec `json:"params"`
	Description string             `json:"description"`
	MinRole     int                `json:"min_role"`
	AllowedIPs  []string           `json:"allowed_ips"`
	Enabled     bool               `json:"enabled"`
	MaxRows     int                `json:"max_rows"`
	TimeoutMs   int                `json:"timeout_ms"`
}

type sqlTemplateToggleRequest struct {
	Enabled bool `json:"enabled"`
}

func ListSqlTemplates(c *gin.Context) {
	rows, err := model.GetAllSqlTemplates()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows})
}

func GetSqlTemplate(c *gin.Context) {
	name := c.Param("name")
	row, err := model.GetSqlTemplateByName(name)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": row})
}

func CreateSqlTemplate(c *gin.Context) {
	upsertSqlTemplateInternal(c, false)
}

func UpdateSqlTemplate(c *gin.Context) {
	upsertSqlTemplateInternal(c, true)
}

func upsertSqlTemplateInternal(c *gin.Context, viaPathName bool) {
	var req sqlTemplateUpsertRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "bad json: " + err.Error()})
		return
	}
	if viaPathName {
		req.Name = c.Param("name")
	}

	op := sqltpl.DbOp(req.DbOp)
	if op != sqltpl.DbOpQuery && op != sqltpl.DbOpExec {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "db_op must be 'query' or 'exec'"})
		return
	}
	if err := sqltpl.Validate(req.SqlText, op); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "sql_static_invalid", "message": err.Error()})
		return
	}

	paramsJSON, _ := common.Marshal(req.Params)
	ipsJSON, _ := common.Marshal(req.AllowedIPs)
	t := &model.SqlTemplate{
		Name:         req.Name,
		DbOp:         req.DbOp,
		SqlText:      req.SqlText,
		ParamsSchema: string(paramsJSON),
		Description:  req.Description,
		MinRole:      req.MinRole,
		AllowedIPs:   string(ipsJSON),
		Enabled:      req.Enabled,
		MaxRows:      req.MaxRows,
		TimeoutMs:    req.TimeoutMs,
		UpdatedBy:    c.GetInt("id"),
	}
	if !viaPathName {
		t.CreatedBy = c.GetInt("id")
	}

	if err := model.UpsertSqlTemplate(t); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	if err := service.ReloadTemplateByName(req.Name); err != nil {
		common.SysLog("sql_template upsert: local reload failed: " + err.Error())
	}
	service.PublishTemplateInvalidation(req.Name, "upsert")

	c.JSON(http.StatusOK, gin.H{"success": true, "data": t})
}

func DeleteSqlTemplate(c *gin.Context) {
	name := c.Param("name")
	if err := model.DeleteSqlTemplateByName(name); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	service.EvictTemplateByName(name)
	service.PublishTemplateInvalidation(name, "delete")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func ToggleSqlTemplate(c *gin.Context) {
	name := c.Param("name")
	var req sqlTemplateToggleRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "bad json: " + err.Error()})
		return
	}

	row, err := model.GetSqlTemplateByName(name)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	row.Enabled = req.Enabled
	row.UpdatedBy = c.GetInt("id")
	if err := model.UpsertSqlTemplate(row); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	if err := service.ReloadTemplateByName(name); err != nil {
		common.SysLog("sql_template toggle: local reload failed: " + err.Error())
	}
	service.PublishTemplateInvalidation(name, "upsert")

	c.JSON(http.StatusOK, gin.H{"success": true, "data": row})
}

func ListSqlExecLogs(c *gin.Context) {
	filter := model.SqlExecLogFilter{
		TemplateName: c.Query("template_name"),
		Status:       c.Query("status"),
	}
	if v := c.Query("user_id"); v != "" {
		filter.UserID, _ = strconv.Atoi(v)
	}
	if v := c.Query("start_ms"); v != "" {
		filter.StartMs, _ = strconv.ParseInt(v, 10, 64)
	}
	if v := c.Query("end_ms"); v != "" {
		filter.EndMs, _ = strconv.ParseInt(v, 10, 64)
	}
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit > 500 {
		limit = 500
	}

	rows, total, err := model.SearchSqlExecLogs(filter, offset, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"rows":   rows,
		"total":  total,
		"offset": offset,
		"limit":  limit,
	}})
}
