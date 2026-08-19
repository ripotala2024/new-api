package common

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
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
	if !TraceEnabled() {
		return
	}

	// Prefer the dedicated trace Redis so a trace backlog cannot compete with
	// token cache and quota state. Capture the client on the request goroutine:
	// resolving it inside the worker would race with a nil RDB and panic outside
	// the request's recovery middleware.
	redisClient := resolveTraceRedisClient()
	if redisClient == nil {
		return
	}

	// Build trace record
	record := buildTraceRecord(c, tokenID, sessionID, requestBody, responseBody, duration, status)

	// Async write to Redis (non-blocking)
	_ = traceWriterPool.Submit(func() {
		timeout := time.Duration(GetTraceConfig().TraceRedisWriteTimeoutMs) * time.Millisecond
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		jsonBytes, err := Marshal(record)
		if err != nil {
			SysError("Failed to marshal trace record: " + err.Error())
			return
		}

		// RPUSH to Redis queue
		err = redisClient.RPush(ctx, "trace:queue", jsonBytes).Err()
		if err != nil {
			SysError("Failed to write trace to Redis: " + err.Error())
		}
	})
}

// resolveTraceRedisClient picks the queue's Redis client, returning nil when no
// usable client exists.
//
// The dedicated client bypasses RedisEnabled on purpose: that flag describes the
// main-business Redis, and a configured trace instance stays writable even when
// the shared one is disabled. The shared fallback still honours the flag, and
// RedisEnabled defaults to true until InitRedisClient runs, so RDB must be
// nil-checked rather than trusted.
func resolveTraceRedisClient() *redis.Client {
	if client := GetTraceRedisClient(); client != nil {
		return client
	}
	if !RedisEnabled || RDB == nil {
		return nil
	}
	return RDB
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

	return map[string]interface{}{
		"request":     requestBody,
		"response":    responseBody,
		"flow_id":     flowID,
		"duration":    duration,
		"token_id":    tokenID,
		"session_id":  sessionID,
		"instance_id": GetInstanceID(),
		"status":      status,
		// RFC3339 而非 Unix 秒：TraceRecord.Timestamp 是 time.Time，
		// 整数会让 uploader 反序列化失败并丢弃整条记录
		"timestamp": time.Now().Format(time.RFC3339),
	}
}
