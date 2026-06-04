package errorhandler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	errorservice "github.com/QuantumNous/new-api/ops-site/internal/service/errors"
)

// Handler 错误聚合 handler
type Handler struct {
	svc *errorservice.Service
}

// New 创建 Handler
func New(svc *errorservice.Service) *Handler {
	return &Handler{svc: svc}
}

// ListErrors GET /api/v1/errors
// 查询参数：channel_id, source, window_start, window_end, page, page_size
func (h *Handler) ListErrors(c *gin.Context) {
	req := errorservice.ListRequest{
		Source: c.Query("source"),
	}

	// 解析 channel_id
	if v := c.Query("channel_id"); v != "" {
		id, err := strconv.Atoi(v)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   "invalid channel_id: must be integer",
			})
			return
		}
		req.ChannelID = &id
	}

	// 解析 window_start（RFC3339 格式，如 2026-06-01T00:00:00Z）
	if v := c.Query("window_start"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   "invalid window_start: use RFC3339 format",
			})
			return
		}
		req.WindowStart = &t
	}

	// 解析 window_end
	if v := c.Query("window_end"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   "invalid window_end: use RFC3339 format",
			})
			return
		}
		req.WindowEnd = &t
	}

	// 解析分页参数
	if v := c.Query("page"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   "invalid page: must be positive integer",
			})
			return
		}
		req.Page = p
	}

	if v := c.Query("page_size"); v != "" {
		ps, err := strconv.Atoi(v)
		if err != nil || ps < 1 {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   "invalid page_size: must be positive integer",
			})
			return
		}
		req.PageSize = ps
	}

	resp, err := h.svc.List(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    resp,
	})
}
