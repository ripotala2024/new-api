package token

import (
	"context"
	"net/http"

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
