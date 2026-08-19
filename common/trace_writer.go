package common

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
	"github.com/panjf2000/ants/v2"
)

var (
	traceWriterPool     *ants.Pool
	traceWriterPoolOnce sync.Once

	// traceDroppedCount accumulates records shed since the last log line. It is
	// the only externally visible signal that trace is losing data.
	traceDroppedCount int64
	// traceDropLastLoggedUnixNano rate-limits the overload log. Overload arrives
	// in bursts, so one line per window carrying the aggregate keeps the signal
	// without turning the log itself into an incident. Zero means never logged.
	traceDropLastLoggedUnixNano atomic.Int64
)

// traceDropLogInterval is the minimum gap between two overload log lines.
const traceDropLogInterval = 10 * time.Second

// traceWriterPoolInstance returns the shared worker pool, building it on first
// use.
//
// Construction is deliberately lazy rather than done in init(): .env is loaded
// from main(), which runs after package init, so sizing the pool at init time
// would silently ignore TRACE_WORKER_POOL_SIZE set in .env.
func traceWriterPoolInstance() *ants.Pool {
	traceWriterPoolOnce.Do(func() {
		traceWriterPool = newTraceWriterPool(GetTraceConfig().WorkerPoolSize)
	})
	return traceWriterPool
}

// newTraceWriterPool builds a nonblocking pool of the given size.
//
// Nonblocking is the load-shedding guarantee: with a blocking pool, a saturated
// worker set parks the caller's goroutine until a slot frees, making a slow trace
// Redis inflate user-visible request latency. Overload must drop traces instead.
func newTraceWriterPool(size int) *ants.Pool {
	pool, err := ants.NewPool(size, ants.WithPreAlloc(true), ants.WithNonblocking(true))
	if err != nil {
		SysError("Failed to create trace writer pool: " + err.Error())
		return nil
	}
	return pool
}

// recordTraceDropped counts one shed record and returns the running total.
func recordTraceDropped() int64 {
	return atomic.AddInt64(&traceDroppedCount, 1)
}

// drainTraceDroppedCount atomically takes the accumulated total and resets it,
// so a reported window is never counted twice.
func drainTraceDroppedCount() int64 {
	return atomic.SwapInt64(&traceDroppedCount, 0)
}

// logTraceDroppedIfNeeded emits at most one aggregated overload line per
// interval, reporting whether it logged. Drops accumulated inside a window are
// preserved for the next one rather than discarded.
func logTraceDroppedIfNeeded() bool {
	now := time.Now()
	if last := traceDropLastLoggedUnixNano.Load(); last != 0 && now.Sub(time.Unix(0, last)) < traceDropLogInterval {
		return false
	}
	dropped := drainTraceDroppedCount()
	if dropped == 0 {
		return false
	}
	traceDropLastLoggedUnixNano.Store(now.UnixNano())
	SysError(fmt.Sprintf("Trace worker pool overloaded, dropped %d records since last report", dropped))
	return true
}

// traceDropReporterOnce guards the background reporter so repeated
// InitTraceFromEnv calls (tests, option reloads) cannot stack goroutines.
var traceDropReporterOnce sync.Once

// startTraceDropReporter periodically flushes stranded drop counts.
//
// Reporting used to be driven only by the next drop: a drop inside the rate-limit
// window incremented the counter and returned early, so if the overload ended
// inside that window nothing ever called the logger again and the tail of the
// burst was never reported. Short bursts are the common shape of overload and
// the drop count is the only external signal that trace is losing data, so the
// tail is exactly what must not go missing.
func startTraceDropReporter() {
	traceDropReporterOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(traceDropLogInterval)
			defer ticker.Stop()
			for range ticker.C {
				logTraceDroppedIfNeeded()
			}
		}()
	})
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
	requestTruncated bool,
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
	record := buildTraceRecord(c, tokenID, sessionID, requestBody, responseBody, duration, status, requestTruncated)

	pool := traceWriterPoolInstance()
	if pool == nil {
		return
	}

	// Async write to Redis (non-blocking)
	err := pool.Submit(func() {
		timeout := time.Duration(GetTraceConfig().TraceRedisWriteTimeoutMs) * time.Millisecond
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		jsonBytes, err := Marshal(record)
		if err != nil {
			SysError("Failed to marshal trace record: " + err.Error())
			return
		}

		// RPUSH to Redis queue. The key must come from config: the uploader
		// honours TRACE_QUEUE_KEY, so hardcoding here would send records to a
		// key it never reads whenever that variable is set.
		err = redisClient.RPush(ctx, GetTraceConfig().QueueKey, jsonBytes).Err()
		if err != nil {
			SysError("Failed to write trace to Redis: " + err.Error())
		}
	})
	// Shedding the record is the intended outcome under overload; only the
	// aggregate is worth reporting.
	if err != nil {
		recordTraceDropped()
		logTraceDroppedIfNeeded()
	}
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
	requestTruncated bool,
) map[string]interface{} {
	flowID := uuid.New().String()
	if reqID := c.GetString("X-Request-Id"); reqID != "" {
		flowID = reqID
	}

	record := map[string]interface{}{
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

	// 只在真截断时写入，与 TraceRecord.RequestTruncated 的 omitempty 保持一致：
	// 恒定写 false 会让每条记录都带该字段，标记也就失去了区分意义。
	if requestTruncated {
		record["request_truncated"] = true
	}

	return record
}
