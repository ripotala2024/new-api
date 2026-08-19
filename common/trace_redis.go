package common

import (
	"context"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
)

var (
	traceRedisClient *redis.Client
	traceRedisOnce   sync.Once
)

// traceRedisPingTimeout bounds the one-off connectivity probe. Trace must never
// delay startup, so an unreachable dedicated Redis fails fast into the fallback.
const traceRedisPingTimeout = 5 * time.Second

// GetTraceRedisClient returns the Redis client dedicated to the trace queue.
//
// Trace writes carry full request/response bodies, so sharing the main Redis
// lets a trace backlog compete for memory with token cache and quota state, and
// lets large RPUSH payloads occupy connections the billing path needs. A
// dedicated instance removes both couplings.
//
// Returns nil when TRACE_REDIS_CONN_STRING is unset or the instance is
// unreachable; callers fall back to the shared RDB. Failure is never fatal —
// trace must not prevent the service from starting.
func GetTraceRedisClient() *redis.Client {
	traceRedisOnce.Do(func() {
		cfg := GetTraceConfig()
		if cfg.TraceRedisConnString == "" {
			SysLog("TRACE_REDIS_CONN_STRING not set, trace queue will use the shared Redis")
			return
		}

		opt, err := redis.ParseURL(cfg.TraceRedisConnString)
		if err != nil {
			SysError("Failed to parse TRACE_REDIS_CONN_STRING, falling back to shared Redis: " + err.Error())
			return
		}
		opt.PoolSize = cfg.TraceRedisPoolSize

		client := redis.NewClient(opt)
		ctx, cancel := context.WithTimeout(context.Background(), traceRedisPingTimeout)
		defer cancel()
		if err := client.Ping(ctx).Err(); err != nil {
			SysError("Failed to connect to trace Redis, falling back to shared Redis: " + err.Error())
			_ = client.Close()
			return
		}

		traceRedisClient = client
		SysLog("Trace Redis client initialized")
	})
	return traceRedisClient
}
