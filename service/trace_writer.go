package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/panjf2000/ants/v2"
)

var traceWriterPool *ants.Pool

func init() {
	// Initialize goroutine pool for async trace writing
	var err error
	traceWriterPool, err = ants.NewPool(100, ants.WithPreAlloc(true))
	if err != nil {
		common.SysError("Failed to create trace writer pool: " + err.Error())
	}
}

// AsyncWriteTraceToRedis asynchronously writes trace record to Redis queue
// Failure only logs error, does not affect main request flow
func AsyncWriteTraceToRedis(
	c *gin.Context,
	tokenID int,
	sessionID string,
	requestBody map[string]interface{},
	responseBody map[string]interface{},
	duration float64,
) {
	if !common.TraceEnabled() || !common.RedisEnabled {
		return
	}

	// Build trace record
	record := buildTraceRecord(c, tokenID, sessionID, requestBody, responseBody, duration)

	// Async write to Redis (non-blocking)
	_ = traceWriterPool.Submit(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		jsonBytes, err := common.Marshal(record)
		if err != nil {
			common.SysError("Failed to marshal trace record: " + err.Error())
			return
		}

		// RPUSH to Redis queue
		err = common.RDB.RPush(ctx, "trace:queue", jsonBytes).Err()
		if err != nil {
			common.SysError("Failed to write trace to Redis: " + err.Error())
		}
	})
}

// buildTraceRecord constructs a trace record from request/response data
func buildTraceRecord(
	c *gin.Context,
	tokenID int,
	sessionID string,
	requestBody map[string]interface{},
	responseBody map[string]interface{},
	duration float64,
) map[string]interface{} {
	flowID := uuid.New().String()
	if reqID := c.GetString("X-Request-Id"); reqID != "" {
		flowID = reqID
	}

	return map[string]interface{}{
		"request":     requestBody,
		"response":    responseBody,
		"flow_id":     flowID,
		"duration":    duration,
		"token_id":    tokenID,
		"session_id":  sessionID,
		"timestamp":   time.Now().UTC().Format(time.RFC3339),
		"instance_id": common.GetInstanceID(),
	}
}
