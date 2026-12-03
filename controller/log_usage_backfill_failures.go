package controller

import (
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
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
	// Match the upstream console log visibility boundary. Do not return
	// root-only metadata to an ordinary administrator or scoped PAT.
	items := make([]*model.Log, len(logs))
	for i := range logs {
		items[i] = &logs[i]
	}
	if c.GetInt("role") < common.RoleRootUser {
		model.FormatAdminLogs(items)
	} else {
		model.FormatRootLogs(items)
	}
	common.ApiSuccess(c, gin.H{"items": items, "has_more": hasMore, "next_after_id": next, "start_timestamp": start, "end_timestamp": end})
}
