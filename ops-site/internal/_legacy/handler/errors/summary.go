package errorhandler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	errorservice "github.com/QuantumNous/new-api/ops-site/internal/service/errors"
)

// Summary GET /api/v1/errors/summary
// 报错大屏全局概览：总数 + Top-N 渠道/错误码 + 分桶趋势。
// 查询参数：source, window_start, window_end (RFC3339), bucket_sec, top_n
func (h *Handler) Summary(c *gin.Context) {
	req := errorservice.SummaryRequest{
		Source: c.Query("source"),
	}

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

	if v := c.Query("bucket_sec"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   "invalid bucket_sec: must be positive integer",
			})
			return
		}
		req.BucketSec = n
	}

	if v := c.Query("top_n"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   "invalid top_n: must be positive integer",
			})
			return
		}
		req.TopN = n
	}

	resp, err := h.svc.Summary(c.Request.Context(), req)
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
