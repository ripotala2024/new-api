package common

import (
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTraceEnabled_WhenEnvTrue(t *testing.T) {
	os.Setenv("TRACE_ENABLED", "true")
	defer os.Unsetenv("TRACE_ENABLED")
	InitTraceFromEnv()

	if !TraceEnabled() {
		t.Error("Expected TraceEnabled() to return true when TRACE_ENABLED=true")
	}
}

func TestTraceEnabled_WhenEnvFalse(t *testing.T) {
	os.Setenv("TRACE_ENABLED", "false")
	defer os.Unsetenv("TRACE_ENABLED")
	InitTraceFromEnv()

	if TraceEnabled() {
		t.Error("Expected TraceEnabled() to return false when TRACE_ENABLED=false")
	}
}

func TestTraceEnabled_DefaultFalse(t *testing.T) {
	os.Unsetenv("TRACE_ENABLED")
	InitTraceFromEnv()

	if TraceEnabled() {
		t.Error("Expected TraceEnabled() to return false by default")
	}
}

func TestSetTraceEnabled_OverridesEnv(t *testing.T) {
	os.Setenv("TRACE_ENABLED", "false")
	defer os.Unsetenv("TRACE_ENABLED")
	InitTraceFromEnv()
	SetTraceEnabled(true)
	if !TraceEnabled() {
		t.Error("Expected SetTraceEnabled(true) to override env false")
	}
	SetTraceEnabled(false)
	if TraceEnabled() {
		t.Error("Expected SetTraceEnabled(false) to disable")
	}
}

func TestTraceReadMaxBytes_FromEnv(t *testing.T) {
	original := GetTraceReadMaxBytes()
	defer SetTraceReadMaxBytes(original)

	t.Setenv("TRACE_READ_MAX_BYTES", strconv.Itoa(16<<20))
	InitTraceReadMaxBytesFromEnv()
	assert.Equal(t, int64(16<<20), GetTraceReadMaxBytes())

	os.Unsetenv("TRACE_READ_MAX_BYTES")
	InitTraceReadMaxBytesFromEnv()
	assert.Equal(t, int64(defaultTraceReadMaxBytes), GetTraceReadMaxBytes())
}

// TestTraceReadMaxBytes_ClampsBelowOneRecord guards the bug this config was
// introduced for: a cap smaller than a single record cuts the JSONL line in
// half, so every record in the object fails to parse and the query returns an
// empty list. The old hard-coded 100 KiB sat below a real record.
func TestTraceReadMaxBytes_ClampsBelowOneRecord(t *testing.T) {
	original := GetTraceReadMaxBytes()
	defer SetTraceReadMaxBytes(original)

	SetTraceReadMaxBytes(102400)
	assert.Equal(t, int64(minTraceReadMaxBytes), GetTraceReadMaxBytes())

	SetTraceReadMaxBytes(0)
	assert.Equal(t, int64(minTraceReadMaxBytes), GetTraceReadMaxBytes())
}

func TestGetTraceConfig_Defaults(t *testing.T) {
	for _, key := range []string{
		"TRACE_REQUEST_MAX_BYTES",
		"TRACE_RESPONSE_MAX_BYTES",
		"TRACE_WORKER_POOL_SIZE",
		"TRACE_REDIS_CONN_STRING",
		"TRACE_REDIS_POOL_SIZE",
		"TRACE_REDIS_WRITE_TIMEOUT_MS",
	} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	ResetTraceConfigForTest()
	defer ResetTraceConfigForTest()

	cfg := GetTraceConfig()
	require.NotNil(t, cfg)

	assert.Equal(t, 1<<20, cfg.RequestMaxBytes, "请求体默认上限 1 MiB")
	assert.Equal(t, 1<<20, cfg.ResponseMaxBytes, "响应体默认上限 1 MiB")
	assert.Equal(t, 100, cfg.WorkerPoolSize, "worker 池默认 100")
	assert.Equal(t, "", cfg.TraceRedisConnString, "未配置独立 Redis 时为空串，调用方回退共享 RDB")
	assert.Equal(t, 10, cfg.TraceRedisPoolSize, "独立 Redis 连接池默认 10")
	assert.Equal(t, 2000, cfg.TraceRedisWriteTimeoutMs, "写超时默认 2000ms")
}

func TestGetTraceConfig_CustomValues(t *testing.T) {
	t.Setenv("TRACE_REQUEST_MAX_BYTES", "2097152")
	t.Setenv("TRACE_RESPONSE_MAX_BYTES", "4194304")
	t.Setenv("TRACE_WORKER_POOL_SIZE", "200")
	t.Setenv("TRACE_REDIS_CONN_STRING", "redis://trace-redis:6379/1")
	t.Setenv("TRACE_REDIS_POOL_SIZE", "32")
	t.Setenv("TRACE_REDIS_WRITE_TIMEOUT_MS", "500")
	ResetTraceConfigForTest()
	defer ResetTraceConfigForTest()

	cfg := GetTraceConfig()
	require.NotNil(t, cfg)

	assert.Equal(t, 2097152, cfg.RequestMaxBytes)
	assert.Equal(t, 4194304, cfg.ResponseMaxBytes)
	assert.Equal(t, 200, cfg.WorkerPoolSize)
	assert.Equal(t, "redis://trace-redis:6379/1", cfg.TraceRedisConnString)
	assert.Equal(t, 32, cfg.TraceRedisPoolSize)
	assert.Equal(t, 500, cfg.TraceRedisWriteTimeoutMs)
}

// TestGetTraceConfig_RejectsNonPositive guards the resource-isolation contract:
// a cap or pool size of 0 or below would either drop every body or make
// ants.NewPool fail, silently disabling trace instead of bounding it. Such
// values must fall back to the safe defaults rather than propagate.
func TestGetTraceConfig_RejectsNonPositive(t *testing.T) {
	t.Setenv("TRACE_REQUEST_MAX_BYTES", "0")
	t.Setenv("TRACE_RESPONSE_MAX_BYTES", "-1")
	t.Setenv("TRACE_WORKER_POOL_SIZE", "0")
	t.Setenv("TRACE_REDIS_POOL_SIZE", "-5")
	t.Setenv("TRACE_REDIS_WRITE_TIMEOUT_MS", "0")
	ResetTraceConfigForTest()
	defer ResetTraceConfigForTest()

	cfg := GetTraceConfig()
	require.NotNil(t, cfg)

	assert.Equal(t, 1<<20, cfg.RequestMaxBytes)
	assert.Equal(t, 1<<20, cfg.ResponseMaxBytes)
	assert.Equal(t, 100, cfg.WorkerPoolSize)
	assert.Equal(t, 10, cfg.TraceRedisPoolSize)
	assert.Equal(t, 2000, cfg.TraceRedisWriteTimeoutMs)
}

// TestGetTraceConfig_IsSingleton pins the singleton contract that trace_writer
// relies on: the pool size read at init must match what later callers observe,
// so a mid-flight env change must not produce two different configs.
func TestGetTraceConfig_IsSingleton(t *testing.T) {
	t.Setenv("TRACE_WORKER_POOL_SIZE", "77")
	ResetTraceConfigForTest()
	defer ResetTraceConfigForTest()

	first := GetTraceConfig()
	require.NotNil(t, first)
	assert.Equal(t, 77, first.WorkerPoolSize)

	t.Setenv("TRACE_WORKER_POOL_SIZE", "999")
	second := GetTraceConfig()
	assert.Same(t, first, second, "同一进程内应返回同一实例")
	assert.Equal(t, 77, second.WorkerPoolSize, "单例建立后不再重读环境变量")
}
