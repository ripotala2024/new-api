package degradationrulehandler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	svc "github.com/QuantumNous/new-api/ops-site/internal/service/degradation_rule"
)

type Handler struct {
	svc *svc.Service
}

func New(db *gorm.DB) *Handler {
	return &Handler{svc: svc.New(db)}
}

// List 列表查询
func (h *Handler) List(c *gin.Context) {
	rules, err := h.svc.List(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    rules,
	})
}

// Get 根据 ID 获取规则
func (h *Handler) Get(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "invalid id",
		})
		return
	}

	rule, err := h.svc.GetByID(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	if rule == nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"error":   "rule not found",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    rule,
	})
}

type createRequest struct {
	Name        string `json:"name" binding:"required"`
	Type        string `json:"type" binding:"required"`
	FailCount   *int64 `json:"fail_count"`
	WindowSec   *int64 `json:"window_sec"`
	WindowCount *int64 `json:"window_count"`
	Action      string `json:"action" binding:"required"`
	Enabled     *bool  `json:"enabled"`
	ConfigJSON  string `json:"config_json"`
}

// Create 创建规则
func (h *Handler) Create(c *gin.Context) {
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	rule := &models.DegradationRule{
		Name:        req.Name,
		Type:        req.Type,
		FailCount:   req.FailCount,
		WindowSec:   req.WindowSec,
		WindowCount: req.WindowCount,
		Action:      req.Action,
		ConfigJSON:  req.ConfigJSON,
	}

	// 处理 enabled 字段（默认 true）
	if req.Enabled != nil {
		rule.Enabled = *req.Enabled
	} else {
		rule.Enabled = true
	}

	// 从中间件获取用户 ID
	uid, _ := c.Get("id")
	if err := h.svc.Create(c.Request.Context(), uid.(int), rule); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    rule,
	})
}

type updateRequest struct {
	Name        string `json:"name" binding:"required"`
	Type        string `json:"type" binding:"required"`
	FailCount   *int64 `json:"fail_count"`
	WindowSec   *int64 `json:"window_sec"`
	WindowCount *int64 `json:"window_count"`
	Action      string `json:"action" binding:"required"`
	Enabled     bool   `json:"enabled"`
	ConfigJSON  string `json:"config_json"`
}

// Update 更新规则
func (h *Handler) Update(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "invalid id",
		})
		return
	}

	var req updateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	rule := &models.DegradationRule{
		Name:        req.Name,
		Type:        req.Type,
		FailCount:   req.FailCount,
		WindowSec:   req.WindowSec,
		WindowCount: req.WindowCount,
		Action:      req.Action,
		Enabled:     req.Enabled,
		ConfigJSON:  req.ConfigJSON,
	}

	// 从中间件获取用户 ID
	uid, _ := c.Get("id")
	if err := h.svc.Update(c.Request.Context(), uid.(int), id, rule); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
	})
}

// Delete 删除规则
func (h *Handler) Delete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "invalid id",
		})
		return
	}

	// 从中间件获取用户 ID
	uid, _ := c.Get("id")
	if err := h.svc.Delete(c.Request.Context(), uid.(int), id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
	})
}
