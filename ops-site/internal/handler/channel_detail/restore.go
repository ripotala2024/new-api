// ops-site/internal/handler/channel_detail/restore.go
package channeldetail

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// RestoreChannelRequest 恢复渠道请求体
type RestoreChannelRequest struct {
	Reason string `json:"reason" binding:"required"`
}

// RestoreChannel 恢复渠道（设置 status=1）
// POST /api/v1/channels/:id/restore
func (h *Handler) RestoreChannel(c *gin.Context) {
	// 1. 解析 channel ID
	idStr := c.Param("id")
	channelID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "invalid channel id",
		})
		return
	}

	// 2. 解析请求体
	var req RestoreChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   fmt.Sprintf("invalid request body: %v", err),
		})
		return
	}

	// 3. 获取当前操作者（来自 MainStationAuth middleware）
	username, exists := c.Get("username")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"error":   "actor not found in context",
		})
		return
	}
	actor := fmt.Sprintf("ops-site:user:%v", username)

	ctx := c.Request.Context()

	// 4. 调用 AdminClient.RestoreChannel（内部会先写审计日志再调主站 API）
	if err := h.adminClient.RestoreChannel(ctx, int(channelID), req.Reason); err != nil {
		// adminclient 错误已包含审计失败/主站 API 失败的区分
		c.JSON(http.StatusBadGateway, gin.H{
			"success": false,
			"error":   fmt.Sprintf("restore channel failed: %v", err),
		})
		return
	}

	// 5. 失效缓存（使下次 probe_tick 立即生效）
	if h.channelCache != nil {
		h.channelCache.Invalidate()
	}

	// 6. 返回成功
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"channel_id": channelID,
			"action":     "restored",
			"actor":      actor,
		},
	})
}
