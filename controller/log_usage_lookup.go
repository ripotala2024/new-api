package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// GetConsumeUsageByRequestId 按 request_id 返回本站记录的那次请求的真实 usage。
//
// 用途：作为上游被下游回查。流式响应把真实 usage 放在最后一帧，下游一旦在末帧到达前
// 断流（客户端断开 / 网络抖断 / 超时），就只能回落本地估算计费，与本站记录的真实用量不一致。
// 下游拿它记录的 upstream_request_id 调本接口，即可取回真实用量再结算。
//
// 鉴权走 TokenAuthReadOnly：调用方用发起该次请求时所用的那个令牌来查，
// 并且只能查回由该令牌产生的日志，无法枚举他人记录。
func GetConsumeUsageByRequestId(c *gin.Context) {
	requestId := c.Query("request_id")
	if requestId == "" {
		common.ApiErrorMsg(c, "request_id is required")
		return
	}

	// 限定只能查该令牌自己产生的日志，防止借本接口越权读取他人用量
	tokenId := c.GetInt("token_id")
	if tokenId == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": "invalid token",
		})
		return
	}

	usage, err := service.ResolveConsumeUsageLookup(c.Request.Context(), requestId, tokenId, c.GetHeader(service.UsageLookupDirectHeader) != "1")
	if err != nil {
		if errors.Is(err, model.ErrUsageLookupNotFound) {
			// 未找到是预期结果之一：日志可能还没落库，或该请求本就没产生消费日志。
			// 用 success=false + 明确 message 表达，调用方据此回落自己的兜底逻辑。
			common.ApiErrorMsg(c, "usage not found")
			return
		}
		common.ApiError(c, err)
		return
	}

	common.ApiSuccess(c, usage)
}
