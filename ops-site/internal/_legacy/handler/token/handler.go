package token

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// Service 是 handler 依赖的业务服务接口（同包外定义实现）。
type Service interface {
	ListTokens(ctx context.Context, q TokenQueryParams) (*TokenListResponse, error)
	DisableToken(ctx context.Context, tokenID int) (int, error)
	EnableToken(ctx context.Context, tokenID int) (int, error)
	UpdateQuota(ctx context.Context, tokenID, newQuota int) (int, error)
}

// Handler 暴露 4 个 HTTP endpoint。
type Handler struct {
	svc Service
}

// New 构造 Handler。
func New(svc Service) *Handler {
	return &Handler{svc: svc}
}

// List 处理 GET /api/v1/tokens
func (h *Handler) List(c *gin.Context) {
	var q TokenQueryParams
	if err := c.ShouldBindQuery(&q); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	resp, err := h.svc.ListTokens(c.Request.Context(), q)
	if err != nil {
		// 上游 sqlexec 不可用（dev 缺 admin token）：503 友好响应
		if errors.Is(err, sqlexecclient.ErrClientUnavailable) {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success": false,
				"code":    "upstream_unavailable",
				"message": "令牌查询服务未就绪：缺少主站 admin token，dev 模式下属预期。完成 Story 0.4 admin token 注入后恢复。",
			})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// writeActionHandler 是 Disable/Enable 共享的处理流程：parseID → svc 调用 → 错误映射 → 成功响应。
// fn 返回新 status；handler 把它放入 WriteResponse.Data.Status。
func (h *Handler) writeActionHandler(c *gin.Context, fn func(ctx context.Context, id int) (int, error)) {
	id, err := parseIDParam(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	newStatus, err := fn(c.Request.Context(), id)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, ErrTokenNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, WriteResponse{
		Success: true,
		Data:    WriteResponseData{TokenID: id, Status: &newStatus},
	})
}

// Disable 处理 POST /api/v1/tokens/:id/disable
func (h *Handler) Disable(c *gin.Context) {
	h.writeActionHandler(c, h.svc.DisableToken)
}

// Enable 处理 POST /api/v1/tokens/:id/enable
func (h *Handler) Enable(c *gin.Context) {
	h.writeActionHandler(c, h.svc.EnableToken)
}

// UpdateQuota 处理 PUT /api/v1/tokens/:id/quota
func (h *Handler) UpdateQuota(c *gin.Context) {
	id, err := parseIDParam(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	var req UpdateQuotaRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	newQuota, err := h.svc.UpdateQuota(c.Request.Context(), id, *req.Quota)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, ErrTokenNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, WriteResponse{
		Success: true,
		Data:    WriteResponseData{TokenID: id, Quota: &newQuota},
	})
}

// parseIDParam 解析 :id 路径参数为正整数。
func parseIDParam(c *gin.Context) (int, error) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid id: %s", idStr)
	}
	return id, nil
}
