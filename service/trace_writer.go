package service

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// AsyncWriteTraceToRedis is deprecated, use common.AsyncWriteTraceToRedis instead
// Kept for backward compatibility
func AsyncWriteTraceToRedis(
	c *gin.Context,
	tokenID int,
	sessionID string,
	requestBody map[string]interface{},
	responseBody map[string]interface{},
	duration float64,
) {
	common.AsyncWriteTraceToRedis(c, tokenID, sessionID, requestBody, responseBody, duration)
}
