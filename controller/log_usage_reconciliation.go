package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func GetFailedUsageBackfillLogs(c *gin.Context) {
	end := time.Now().Unix()
	if text := c.Query("end_timestamp"); text != "" {
		value, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			c.JSON(400, gin.H{"success": false, "message": "invalid end_timestamp"})
			return
		}
		end = value
	}
	start := end - 60
	if text := c.Query("start_timestamp"); text != "" {
		value, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			c.JSON(400, gin.H{"success": false, "message": "invalid start_timestamp"})
			return
		}
		start = value
	}
	limit := 100
	if text := c.Query("limit"); text != "" {
		value, err := strconv.Atoi(text)
		if err != nil || value < 1 || value > 200 {
			c.JSON(400, gin.H{"success": false, "message": "limit must be between 1 and 200"})
			return
		}
		limit = value
	}
	after := 0
	if text := c.Query("after_id"); text != "" {
		value, err := strconv.Atoi(text)
		if err != nil || value < 0 {
			c.JSON(400, gin.H{"success": false, "message": "invalid after_id"})
			return
		}
		after = value
	}
	if start < 0 || end < start || end-start > 300 {
		c.JSON(400, gin.H{"success": false, "message": "query window must be between 0 and 300 seconds"})
		return
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		c.JSON(422, gin.H{"success": false, "message": "failure cursor queries require a transactional SQL log database"})
		return
	}
	logs, err := model.GetRecentUsageBackfillFailures(start, end, after, limit+1)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	hasMore := len(logs) > limit
	if hasMore {
		logs = logs[:limit]
	}
	next := after
	if len(logs) > 0 {
		next = logs[len(logs)-1].Id
	}
	if logs == nil {
		logs = []model.Log{}
	}
	common.ApiSuccess(c, gin.H{"items": logs, "has_more": hasMore, "next_after_id": next, "start_timestamp": start, "end_timestamp": end})
}

func ReconcileConsumeLogUsage(c *gin.Context) {
	var body struct {
		RequestId string `json:"request_id" binding:"required,max=64"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(400, gin.H{"success": false, "message": "a request_id of at most 64 characters is required"})
		return
	}
	result, err := service.ReconcileLogUsage(c, body.RequestId)
	if err != nil {
		status := http.StatusUnprocessableEntity
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusNotFound
		}
		if errors.Is(err, model.ErrUsageReconciliationConflict) {
			status = http.StatusConflict
		}
		response := gin.H{"success": false, "message": err.Error()}
		if value, exists := c.Get("usage_backfill"); exists {
			if details, ok := value.(map[string]any); ok && details["status"] != "success" {
				response["reason"] = details["reason"]
			}
		}
		c.JSON(status, response)
		return
	}
	recordManageAudit(c, "log.usage_reconcile", map[string]any{"request_id": body.RequestId,
		"reconciliation_id": result.Receipt.Id, "old_quota": result.Receipt.OldQuota, "new_quota": result.Receipt.NewQuota,
		"delta": result.Receipt.Delta, "already_applied": result.AlreadyApplied, "status": result.Status})
	common.ApiSuccess(c, result)
}

type AdjustConsumeLogUsageRequest struct {
	RequestId           string `json:"request_id" binding:"required,max=64"`
	AmountUSD           string `json:"amount_usd" binding:"required"`
	InputTokens         *int   `json:"input_tokens" binding:"required"`
	CacheTokens         *int   `json:"cache_tokens" binding:"required"`
	CacheCreationTokens *int   `json:"cache_creation_tokens"`
	OutputTokens        *int   `json:"output_tokens"`
}

func AdjustConsumeLogUsage(c *gin.Context) {
	var body AdjustConsumeLogUsageRequest
	if err := c.ShouldBindJSON(&body); err != nil || body.InputTokens == nil || body.CacheTokens == nil ||
		*body.InputTokens < 0 || *body.CacheTokens < 0 ||
		(body.CacheCreationTokens != nil && *body.CacheCreationTokens < 0) ||
		(body.OutputTokens != nil && *body.OutputTokens < 0) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "request_id, non-negative token counts, and amount_usd are required"})
		return
	}
	result, err := service.AdjustLogUsage(c, body.RequestId, body.AmountUSD, *body.InputTokens, *body.CacheTokens, body.CacheCreationTokens, body.OutputTokens)
	if err != nil {
		status := http.StatusUnprocessableEntity
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusNotFound
		}
		if errors.Is(err, model.ErrUsageReconciliationConflict) {
			status = http.StatusConflict
		}
		if strings.Contains(err.Error(), "amount_usd") || strings.Contains(err.Error(), "token counts") {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	recordManageAudit(c, "log.usage_adjustment", map[string]any{"request_id": body.RequestId, "amount_usd": body.AmountUSD,
		"reconciliation_id": result.Receipt.Id, "old_quota": result.Receipt.OldQuota, "new_quota": result.Receipt.NewQuota,
		"delta": result.Receipt.Delta, "already_applied": result.AlreadyApplied, "status": result.Status})
	common.ApiSuccess(c, result)
}
