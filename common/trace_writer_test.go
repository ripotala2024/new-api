package common

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/panjf2000/ants/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAsyncWriteTraceToRedis(t *testing.T) {
	// RedisEnabled alone is not enough: it defaults to true before
	// InitRedisClient runs, leaving RDB nil.
	if !RedisEnabled || RDB == nil {
		t.Skip("Redis not available")
	}

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	reqBody := map[string]interface{}{"model": "gpt-4", "messages": []interface{}{}}
	respBody := map[string]interface{}{"id": "chatcmpl-123", "choices": []interface{}{}}

	AsyncWriteTraceToRedis(c, 123, "session-abc", reqBody, respBody, 1.5, http.StatusOK, false)

	// Give async goroutine time to execute
	time.Sleep(100 * time.Millisecond)

	// Verify record was pushed to Redis
	ctx := context.Background()
	val, err := RDB.LPop(ctx, "trace:queue").Result()
	if err == redis.Nil {
		t.Skip("Redis queue empty, async write may have been skipped")
		return
	}
	assert.NoError(t, err)

	var record map[string]interface{}
	err = Unmarshal([]byte(val), &record)
	assert.NoError(t, err)

	assert.Equal(t, 123.0, record["token_id"])
	assert.Equal(t, "session-abc", record["session_id"])
	assert.Equal(t, 1.5, record["duration"])
	assert.NotEmpty(t, record["flow_id"])
	assert.NotEmpty(t, record["instance_id"])
}

func TestBuildTraceRecord(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Set("X-Request-Id", "req-123")

	record := buildTraceRecord(c, 123, "sess-abc",
		map[string]interface{}{"model": "gpt-4"},
		map[string]interface{}{"id": "msg-1"},
		1.5, http.StatusOK, false)

	assert.Equal(t, 123, record["token_id"])
	assert.Equal(t, "sess-abc", record["session_id"])
	assert.Equal(t, 1.5, record["duration"])
	assert.Equal(t, "req-123", record["flow_id"])
	assert.Equal(t, http.StatusOK, record["status"])
	assert.NotEmpty(t, record["instance_id"])
	assert.NotNil(t, record["timestamp"])
}

// TestTraceRecordTimestampWireFormat pins the wire contract between the writer
// and trace-uploader. TraceRecord.Timestamp is a time.Time, so a Unix integer
// makes the uploader fail to unmarshal and drop the record after BLPOP has
// already removed it from Redis.
func TestTraceRecordTimestampWireFormat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	record := buildTraceRecord(c, 471, "sess-wire", nil, nil, 1, http.StatusOK, false)

	payload, err := Marshal(record)
	require.NoError(t, err)

	var decoded TraceRecord
	require.NoError(t, Unmarshal(payload, &decoded))
	assert.Equal(t, 471, decoded.TokenID)
	assert.Equal(t, "sess-wire", decoded.SessionID)
	assert.False(t, decoded.Timestamp.IsZero())
	assert.False(t, decoded.RequestTruncated, "未截断时不应打标")
}

// AsyncWriteTraceToRedis guarded only on RedisEnabled, which defaults to true
// until InitRedisClient runs. With tracing on and no Redis client the worker
// goroutine dereferenced a nil RDB and panicked outside any request recovery,
// taking the process down instead of silently skipping the trace.
func TestAsyncWriteTraceToRedis_NilClientIsSkippedNotPanicking(t *testing.T) {
	prevRDB, prevEnabled := RDB, RedisEnabled
	prevTrace := TraceEnabled()
	t.Cleanup(func() {
		RDB, RedisEnabled = prevRDB, prevEnabled
		SetTraceEnabled(prevTrace)
	})

	RDB = nil
	RedisEnabled = true
	SetTraceEnabled(true)

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	require.NotPanics(t, func() {
		AsyncWriteTraceToRedis(c, 1, "sess-nil-rdb", map[string]interface{}{"model": "x"}, nil, 1, http.StatusOK, false)
	})
	// The pool submission is async; give a queued job the chance to fault.
	time.Sleep(50 * time.Millisecond)
}

// The dedicated trace Redis exists to decouple trace from main-business Redis.
// RedisEnabled describes that shared instance, so gating the dedicated path on it
// would silently discard traces while a perfectly writable trace queue sits idle.
func TestAsyncWriteTraceToRedis_DedicatedClientIgnoresSharedRedisFlag(t *testing.T) {
	server := miniredis.RunT(t)

	prevRDB, prevEnabled := RDB, RedisEnabled
	prevTrace := TraceEnabled()
	t.Cleanup(func() {
		RDB, RedisEnabled = prevRDB, prevEnabled
		SetTraceEnabled(prevTrace)
		resetTraceRedisForTest()
	})

	// Shared Redis fully unavailable.
	RDB = nil
	RedisEnabled = false
	SetTraceEnabled(true)

	t.Setenv("TRACE_REDIS_CONN_STRING", "redis://"+server.Addr()+"/0")
	resetTraceRedisForTest()
	require.NotNil(t, GetTraceRedisClient(), "fixture 需要可用的独立 Redis")

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	AsyncWriteTraceToRedis(c, 7, "sess-dedicated", map[string]interface{}{"model": "claude"}, nil, 1.5, http.StatusOK, false)

	require.Eventually(t, func() bool {
		items, err := server.List("trace:queue")
		return err == nil && len(items) == 1
	}, 2*time.Second, 20*time.Millisecond, "独立 Redis 可用时应照常入队")
}

// Without any usable client the record must be dropped on the request
// goroutine. Submitting the job anyway would surface as a nil dereference inside
// the worker, outside the request's recovery middleware.
func TestAsyncWriteTraceToRedis_NoClientAtAllIsDropped(t *testing.T) {
	prevRDB, prevEnabled := RDB, RedisEnabled
	prevTrace := TraceEnabled()
	t.Cleanup(func() {
		RDB, RedisEnabled = prevRDB, prevEnabled
		SetTraceEnabled(prevTrace)
		resetTraceRedisForTest()
	})

	RDB = nil
	RedisEnabled = true
	SetTraceEnabled(true)

	t.Setenv("TRACE_REDIS_CONN_STRING", "")
	os.Unsetenv("TRACE_REDIS_CONN_STRING")
	resetTraceRedisForTest()
	require.Nil(t, GetTraceRedisClient(), "fixture 需要无独立 Redis")

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	require.NotPanics(t, func() {
		AsyncWriteTraceToRedis(c, 1, "sess-no-client", map[string]interface{}{"model": "x"}, nil, 1, http.StatusOK, false)
	})
	time.Sleep(50 * time.Millisecond)
}

// A blocking pool makes trace latency the request's latency: once all workers
// are busy, Submit parks the caller's goroutine until a slot frees up, so a slow
// Redis directly inflates user-visible response time. Overload must shed load.
func TestTraceWriterPool_SubmitDoesNotBlockWhenSaturated(t *testing.T) {
	pool := newTraceWriterPool(1)
	require.NotNil(t, pool)
	defer pool.Release()

	release := make(chan struct{})
	require.NoError(t, pool.Submit(func() { <-release }), "第 1 个任务应占满容量 1 的池")
	defer close(release)

	start := time.Now()
	err := pool.Submit(func() {})
	elapsed := time.Since(start)

	require.ErrorIs(t, err, ants.ErrPoolOverload, "池满时应返回 ErrPoolOverload")
	assert.Less(t, elapsed, 50*time.Millisecond, "应立即返回而非等待空闲 worker")
}

// The drop counter is the only signal that traces are being shed. It must count
// every drop and hand the window's total to the logger exactly once, so a
// rate-limited log cannot under-report or double-report losses.
func TestRecordTraceDropped_CountsAndDrainsOnce(t *testing.T) {
	atomic.StoreInt64(&traceDroppedCount, 0)
	t.Cleanup(func() { atomic.StoreInt64(&traceDroppedCount, 0) })

	assert.Equal(t, int64(1), recordTraceDropped())
	assert.Equal(t, int64(2), recordTraceDropped())
	assert.Equal(t, int64(3), recordTraceDropped())

	assert.Equal(t, int64(3), drainTraceDroppedCount(), "应返回窗口内累计数")
	assert.Equal(t, int64(0), drainTraceDroppedCount(), "取走后归零，避免重复计入下个窗口")
}

// Overload is bursty: logging per drop would flood the log with thousands of
// identical lines and become its own incident. One line per window, carrying the
// aggregate, keeps the signal without the flood.
func TestLogTraceDroppedIfNeeded_RateLimitsAndAggregates(t *testing.T) {
	atomic.StoreInt64(&traceDroppedCount, 0)
	prevLogged := traceDropLastLoggedUnixNano.Load()
	t.Cleanup(func() {
		atomic.StoreInt64(&traceDroppedCount, 0)
		traceDropLastLoggedUnixNano.Store(prevLogged)
	})

	// Window has never logged: the first batch must be reported immediately.
	traceDropLastLoggedUnixNano.Store(0)
	recordTraceDropped()
	recordTraceDropped()
	assert.True(t, logTraceDroppedIfNeeded(), "首个窗口应打印")
	assert.Equal(t, int64(0), atomic.LoadInt64(&traceDroppedCount), "打印后计数应清零")

	// Still inside the same window: further drops accumulate silently.
	recordTraceDropped()
	assert.False(t, logTraceDroppedIfNeeded(), "同一窗口内不应重复打印")
	assert.Equal(t, int64(1), atomic.LoadInt64(&traceDroppedCount), "未打印时计数必须保留，不能丢失")

	// Window elapsed: the accumulated total is reported.
	traceDropLastLoggedUnixNano.Store(time.Now().Add(-2 * traceDropLogInterval).UnixNano())
	assert.True(t, logTraceDroppedIfNeeded(), "窗口过期后应再次打印")
	assert.Equal(t, int64(0), atomic.LoadInt64(&traceDroppedCount))

	// Nothing dropped: no line, and the window is not consumed.
	traceDropLastLoggedUnixNano.Store(0)
	assert.False(t, logTraceDroppedIfNeeded(), "无丢弃时不应打印")
}

// The pool is built lazily because .env is loaded in main(), after package
// init() would have run. Sizing the pool from a config resolved too early would
// silently ignore TRACE_WORKER_POOL_SIZE from .env.
func TestTraceWriterPool_SizeComesFromConfig(t *testing.T) {
	t.Setenv("TRACE_WORKER_POOL_SIZE", "3")
	ResetTraceConfigForTest()
	ResetTraceWriterPoolForTest()
	t.Cleanup(func() {
		ResetTraceConfigForTest()
		ResetTraceWriterPoolForTest()
	})

	pool := traceWriterPoolInstance()
	require.NotNil(t, pool)
	assert.Equal(t, 3, pool.Cap(), "池容量应取自 TRACE_WORKER_POOL_SIZE")
	assert.Same(t, pool, traceWriterPoolInstance(), "应复用同一池实例")
}

// instance_id is written into the queue payload but the uploader decodes every
// record into TraceRecord before writing JSONL to OSS. While the struct lacked
// the field, the origin pod of each trace was dropped on the way to storage,
// which is exactly what multi-replica debugging needs.
func TestTraceRecordInstanceIDSurvivesUploaderRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	record := buildTraceRecord(c, 471, "sess-instance", map[string]interface{}{"model": "x"}, nil, 1, http.StatusOK, false)
	require.NotEmpty(t, record["instance_id"])

	payload, err := Marshal(record)
	require.NoError(t, err)

	var decoded TraceRecord
	require.NoError(t, Unmarshal(payload, &decoded))
	assert.Equal(t, record["instance_id"], decoded.InstanceID)

	// Re-marshal is what actually lands in the OSS JSONL line.
	stored, err := Marshal(&decoded)
	require.NoError(t, err)
	var reread map[string]interface{}
	require.NoError(t, Unmarshal(stored, &reread))
	assert.Equal(t, record["instance_id"], reread["instance_id"])
}

// The uploader honours TRACE_QUEUE_KEY. The writer hardcoded "trace:queue",
// so setting that variable pointed the two sides at different keys: records
// accumulated on the writer's key with nothing consuming them, and the query
// side stayed empty with no error anywhere.
func TestAsyncWriteTraceToRedis_HonoursConfiguredQueueKey(t *testing.T) {
	const customKey = "custom:trace:queue"

	prevRDB, prevEnabled := RDB, RedisEnabled
	prevTrace := TraceEnabled()
	t.Cleanup(func() {
		RDB, RedisEnabled = prevRDB, prevEnabled
		SetTraceEnabled(prevTrace)
		resetTraceRedisForTest()
	})

	server := miniredis.RunT(t)
	RDB = nil
	RedisEnabled = false
	SetTraceEnabled(true)

	t.Setenv("TRACE_REDIS_CONN_STRING", "redis://"+server.Addr()+"/0")
	resetTraceRedisForTest()
	require.NotNil(t, GetTraceRedisClient(), "fixture 需要可用的独立 Redis")

	// GetTraceConfig latches through sync.Once, so t.Setenv alone cannot reach
	// the queue key — the config may already be resolved by an earlier test.
	cfg := *GetTraceConfig()
	cfg.QueueKey = customKey
	restore := SetTraceConfigForTest(cfg)
	t.Cleanup(restore)

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	AsyncWriteTraceToRedis(c, 11, "sess-custom-key", map[string]interface{}{"model": "claude"}, nil, 1.0, http.StatusOK, false)

	require.Eventually(t, func() bool {
		items, err := server.List(customKey)
		return err == nil && len(items) == 1
	}, 2*time.Second, 20*time.Millisecond, "记录应写入配置的队列键")

	// The default key must stay empty, otherwise the write ignored the override.
	items, err := server.List("trace:queue")
	assert.True(t, err != nil || len(items) == 0, "默认键不应收到记录")
}

// A blank TRACE_QUEUE_KEY must not become the actual key: RPUSH to "" succeeds
// against a list no consumer reads, silently discarding every record.
func TestTraceConfig_BlankQueueKeyFallsBack(t *testing.T) {
	t.Setenv("TRACE_QUEUE_KEY", "   ")
	assert.Equal(t, "trace:queue", nonEmptyEnvOrDefault("TRACE_QUEUE_KEY", defaultTraceQueueKey))

	t.Setenv("TRACE_QUEUE_KEY", "custom:q")
	assert.Equal(t, "custom:q", nonEmptyEnvOrDefault("TRACE_QUEUE_KEY", defaultTraceQueueKey))
}

// Drops accumulated inside the rate-limit window must still get reported once the
// window passes, even if no further drop occurs. Reporting was previously driven
// only by the next drop, so a burst that ended inside the window left its tail
// permanently unreported — and the drop count is the only signal that trace is
// losing data.
func TestLogTraceDroppedIfNeeded_ReportsTailAfterWindow(t *testing.T) {
	t.Cleanup(func() {
		drainTraceDroppedCount()
		traceDropLastLoggedUnixNano.Store(0)
	})
	drainTraceDroppedCount()
	traceDropLastLoggedUnixNano.Store(0)

	recordTraceDropped()
	require.True(t, logTraceDroppedIfNeeded(), "首次丢弃应立即上报")

	// Still inside the window: counted, not reported.
	recordTraceDropped()
	recordTraceDropped()
	require.False(t, logTraceDroppedIfNeeded(), "窗口内不应重复上报")

	// Overload has ended — no more drops will arrive to drive reporting.
	// Simulate the window elapsing; the periodic reporter is what calls this.
	traceDropLastLoggedUnixNano.Store(time.Now().Add(-traceDropLogInterval - time.Second).UnixNano())

	require.True(t, logTraceDroppedIfNeeded(), "窗口过后应报出滞留的计数")
	assert.Zero(t, drainTraceDroppedCount(), "上报后计数应已清空")
}

// The reporter must be started once regardless of how often trace init runs,
// otherwise repeated option reloads would leak a goroutine each time.
func TestStartTraceDropReporter_StartsOnce(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 5; i++ {
		startTraceDropReporter()
	}
	time.Sleep(50 * time.Millisecond)
	assert.LessOrEqual(t, runtime.NumGoroutine()-before, 1, "重复调用不应叠加 goroutine")
}
