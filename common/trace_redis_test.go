package common

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resetTraceRedisForTest clears both the client singleton and the config it
// reads, so each case observes only its own environment.
func resetTraceRedisForTest() {
	if traceRedisClient != nil {
		_ = traceRedisClient.Close()
	}
	traceRedisClient = nil
	traceRedisOnce = sync.Once{}
	ResetTraceConfigForTest()
}

// TestGetTraceRedisClient_NotConfigured pins the fallback contract: with no
// dedicated Redis configured, the getter must return nil so callers keep using
// the shared RDB instead of losing trace entirely.
func TestGetTraceRedisClient_NotConfigured(t *testing.T) {
	t.Setenv("TRACE_REDIS_CONN_STRING", "")
	os.Unsetenv("TRACE_REDIS_CONN_STRING")
	resetTraceRedisForTest()
	defer resetTraceRedisForTest()

	assert.Nil(t, GetTraceRedisClient(), "未配置独立 Redis 应返回 nil 以触发回退")
}

// TestGetTraceRedisClient_InvalidConnString guards startup safety: a typo in the
// connection string must not panic or abort boot, it must degrade to nil.
func TestGetTraceRedisClient_InvalidConnString(t *testing.T) {
	t.Setenv("TRACE_REDIS_CONN_STRING", "invalid://bad-url")
	resetTraceRedisForTest()
	defer resetTraceRedisForTest()

	assert.Nil(t, GetTraceRedisClient(), "连接串非法应返回 nil 而非 panic")
}

// TestGetTraceRedisClient_UnreachableHost covers the case the isolation design
// exists for: the dedicated trace Redis being down must not fail the getter in
// a way that blocks the caller, it must return nil promptly.
func TestGetTraceRedisClient_UnreachableHost(t *testing.T) {
	// Port 1 is reserved and never listening, so Ping fails fast.
	t.Setenv("TRACE_REDIS_CONN_STRING", "redis://127.0.0.1:1/0")
	resetTraceRedisForTest()
	defer resetTraceRedisForTest()

	assert.Nil(t, GetTraceRedisClient(), "连不通的独立 Redis 应返回 nil")
}

// TestGetTraceRedisClient_AppliesPoolSizeAndSingleton verifies the dedicated
// client is actually usable and that its pool size comes from config — the pool
// is what keeps large trace RPUSH payloads off main-business connections.
func TestGetTraceRedisClient_AppliesPoolSizeAndSingleton(t *testing.T) {
	server := miniredis.RunT(t)

	t.Setenv("TRACE_REDIS_CONN_STRING", "redis://"+server.Addr()+"/0")
	t.Setenv("TRACE_REDIS_POOL_SIZE", "7")
	resetTraceRedisForTest()
	defer resetTraceRedisForTest()

	client := GetTraceRedisClient()
	require.NotNil(t, client, "可用的独立 Redis 应返回非 nil 客户端")
	assert.Equal(t, 7, client.Options().PoolSize, "连接池大小应取自 TRACE_REDIS_POOL_SIZE")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	require.NoError(t, client.Ping(ctx).Err())

	assert.Same(t, client, GetTraceRedisClient(), "应复用同一客户端实例")
}
