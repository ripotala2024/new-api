package common

import (
	"context"
	"time"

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
		SysError("Failed to create trace writer pool: " + err.Error())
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
	status int,
) {
	// RedisEnabled defaults to true and is only cleared once InitRedisClient runs,
	// so RDB can still be nil here. Dereferencing it inside the worker goroutine
	// panics outside the request's recovery middleware.
	if !TraceEnabled() || !RedisEnabled || RDB == nil {
		return
	}

	// Build trace record
	record := buildTraceRecord(c, tokenID, sessionID, requestBody, responseBody, duration, status)

	// Async write to Redis (non-blocking)
	_ = traceWriterPool.Submit(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		jsonBytes, err := Marshal(record)
		if err != nil {
			SysError("Failed to marshal trace record: " + err.Error())
			return
		}

		// RPUSH to Redis queue
		err = RDB.RPush(ctx, "trace:queue", jsonBytes).Err()
		if err != nil {
			SysError("Failed to write trace to Redis: " + err.Error())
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
	status int,
) map[string]interface{} {
	flowID := uuid.New().String()
	if reqID := c.GetString("X-Request-Id"); reqID != "" {
		flowID = reqID
	}

	// 从 context 读取令牌名称（优先用缓存的，缺失时兜底空串）
	tokenName := ""
	if nameRaw, exists := c.Get("token_name"); exists {
		if name, ok := nameRaw.(string); ok {
			tokenName = name
		}
	}

	return map[string]interface{}{
		"request":     requestBody,
		"response":    responseBody,
		"flow_id":     flowID,
		"duration":    duration,
		"token_id":    tokenID,
		"token_name":  tokenName, // NEW: 令牌名称
		"session_id":  sessionID,
		"instance_id": GetInstanceID(),
		"status":      status,
		// RFC3339 而非 Unix 秒：TraceRecord.Timestamp 是 time.Time，
		// 整数会让 uploader 反序列化失败并丢弃整条记录
		"timestamp": time.Now().Format(time.RFC3339),
	}
}
