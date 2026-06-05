package token

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// Service 是 handler 依赖的业务服务接口（同包外定义实现）。
type Service interface {
	ListTokens(ctx context.Context, q TokenQueryParams) (*TokenListResponse, error)
	DisableToken(ctx context.Context, tokenID int) error
	EnableToken(ctx context.Context, tokenID int) error
	UpdateQuota(ctx context.Context, tokenID, newQuota int) error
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
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}

// Disable 处理 POST /api/v1/tokens/:id/disable
func (h *Handler) Disable(c *gin.Context) {
	id, err := parseIDParam(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := h.svc.DisableToken(c.Request.Context(), id); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, ErrTokenNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, SimpleResponse{Success: true, Message: "Token disabled"})
}

// Enable 处理 POST /api/v1/tokens/:id/enable
func (h *Handler) Enable(c *gin.Context) {
	id, err := parseIDParam(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := h.svc.EnableToken(c.Request.Context(), id); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, ErrTokenNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, SimpleResponse{Success: true, Message: "Token enabled"})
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
	if err := h.svc.UpdateQuota(c.Request.Context(), id, *req.Quota); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, ErrTokenNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, SimpleResponse{Success: true, Message: "Token quota updated"})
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
