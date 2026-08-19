package common

import (
	"os"
	"strings"
	"sync"
)

// TraceRecordingEnabled is the runtime switch for session trace capture/query UI.
// Seeded from TRACE_ENABLED env at startup; overridable via system option "TraceEnabled".
var TraceRecordingEnabled = false

// InitTraceFromEnv loads the initial value from TRACE_ENABLED (default false).
func InitTraceFromEnv() {
	TraceRecordingEnabled = GetEnvOrDefaultBool("TRACE_ENABLED", false)
	startTraceDropReporter()
}

// TraceEnabled reports whether trace recording is currently enabled.
func TraceEnabled() bool {
	return TraceRecordingEnabled
}

// SetTraceEnabled updates the runtime switch (used by option updates).
func SetTraceEnabled(enabled bool) {
	TraceRecordingEnabled = enabled
}

// TraceReadMaxBytes caps how much of a trace JSONL object the query side reads.
// A single record carries the full request/response bodies, so a cap below one
// record truncates the line and makes it unparseable. Seeded from
// TRACE_READ_MAX_BYTES; overridable via system option "TraceReadMaxBytes".
var TraceReadMaxBytes int64 = defaultTraceReadMaxBytes

const (
	defaultTraceReadMaxBytes = 8 << 20 // 8 MiB
	minTraceReadMaxBytes     = 1 << 20 // 1 MiB — one long-context record
)

// InitTraceReadMaxBytesFromEnv loads the initial cap from TRACE_READ_MAX_BYTES.
func InitTraceReadMaxBytesFromEnv() {
	SetTraceReadMaxBytes(int64(GetEnvOrDefault("TRACE_READ_MAX_BYTES", defaultTraceReadMaxBytes)))
}

// GetTraceReadMaxBytes reports the current read cap in bytes.
func GetTraceReadMaxBytes() int64 {
	return TraceReadMaxBytes
}

// SetTraceReadMaxBytes updates the read cap, clamping values that are too small
// to hold a single record.
func SetTraceReadMaxBytes(limit int64) {
	if limit < minTraceReadMaxBytes {
		limit = minTraceReadMaxBytes
	}
	TraceReadMaxBytes = limit
}

// TraceConfig holds the resource bounds for trace capture on the write path.
// Trace is fire-and-forget: every knob here exists so that a trace backlog,
// an oversized body, or a stalled Redis can never consume unbounded request
// memory or block the main business flow.
type TraceConfig struct {
	// RequestMaxBytes / ResponseMaxBytes cap how much of a single body is
	// captured. Bodies beyond the cap are truncated, not dropped.
	RequestMaxBytes  int
	ResponseMaxBytes int
	// WorkerPoolSize bounds concurrent async writers. Combined with a
	// nonblocking pool, an exhausted pool drops traces instead of parking
	// request goroutines.
	WorkerPoolSize int
	// TraceRedisConnString selects a dedicated Redis for the trace queue.
	// Empty means callers fall back to the shared RDB, which keeps local
	// development working without extra infrastructure.
	TraceRedisConnString string
	// TraceRedisPoolSize sizes the dedicated client's connection pool so
	// large RPUSH payloads cannot starve main-business connections.
	TraceRedisPoolSize int
	// TraceRedisWriteTimeoutMs bounds a single queue write so a stalled
	// trace Redis cannot pin a worker indefinitely.
	TraceRedisWriteTimeoutMs int
	// QueueKey names the Redis list this process writes trace records to.
	// The uploader reads TRACE_QUEUE_KEY for the same list, so a value set on
	// only one side leaves the two pointed at different keys: records pile up
	// on the write-side key with nothing consuming them.
	QueueKey string
}

const (
	defaultTraceRequestMaxBytes     = 1 << 20 // 1 MiB
	defaultTraceResponseMaxBytes    = 1 << 20 // 1 MiB
	defaultTraceWorkerPoolSize      = 100
	defaultTraceRedisPoolSize       = 10
	defaultTraceRedisWriteTimeoutMs = 2000
	// defaultTraceQueueKey must stay in sync with the uploader's own default
	// for TRACE_QUEUE_KEY; the two sides only meet on this key.
	defaultTraceQueueKey = "trace:queue"
)

var (
	traceConfig     *TraceConfig
	traceConfigOnce sync.Once
)

// GetTraceConfig returns the process-wide trace configuration. It is resolved
// once so that the pool size observed at init matches what later callers read.
func GetTraceConfig() *TraceConfig {
	traceConfigOnce.Do(func() {
		traceConfig = &TraceConfig{
			RequestMaxBytes:          positiveEnvOrDefault("TRACE_REQUEST_MAX_BYTES", defaultTraceRequestMaxBytes),
			ResponseMaxBytes:         positiveEnvOrDefault("TRACE_RESPONSE_MAX_BYTES", defaultTraceResponseMaxBytes),
			WorkerPoolSize:           positiveEnvOrDefault("TRACE_WORKER_POOL_SIZE", defaultTraceWorkerPoolSize),
			TraceRedisConnString:     os.Getenv("TRACE_REDIS_CONN_STRING"),
			TraceRedisPoolSize:       positiveEnvOrDefault("TRACE_REDIS_POOL_SIZE", defaultTraceRedisPoolSize),
			TraceRedisWriteTimeoutMs: positiveEnvOrDefault("TRACE_REDIS_WRITE_TIMEOUT_MS", defaultTraceRedisWriteTimeoutMs),
			QueueKey:                 nonEmptyEnvOrDefault("TRACE_QUEUE_KEY", defaultTraceQueueKey),
		}
	})
	return traceConfig
}

// SetTraceConfigForTest overrides the resolved configuration and returns a
// restore function.
//
// GetTraceConfig latches its result through sync.Once, so a test cannot reach
// the caps by setting environment variables — the config may already be
// resolved. Tests that need a small cap have no other way in.
func SetTraceConfigForTest(cfg TraceConfig) (restore func()) {
	traceConfigOnce.Do(func() {})
	previous := traceConfig
	replacement := cfg
	traceConfig = &replacement
	return func() { traceConfig = previous }
}

// nonEmptyEnvOrDefault rejects a blank override. RPUSH to "" succeeds against a
// key no consumer reads, so an empty value would silently discard every record
// rather than fail loudly.
func nonEmptyEnvOrDefault(env string, defaultValue string) string {
	if value := strings.TrimSpace(os.Getenv(env)); value != "" {
		return value
	}
	return defaultValue
}

// positiveEnvOrDefault rejects non-positive overrides. A cap of 0 would drop
// every body and a pool size of 0 makes ants.NewPool fail, either of which
// disables trace silently instead of bounding it.
func positiveEnvOrDefault(env string, defaultValue int) int {
	value := GetEnvOrDefault(env, defaultValue)
	if value <= 0 {
		SysLog("Invalid " + env + ", falling back to default")
		return defaultValue
	}
	return value
}

// TraceOSSConfig holds OSS configuration for trace storage
type TraceOSSConfig struct {
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	BucketName      string
}

// GetTraceOSSConfig returns OSS configuration from environment variables
func GetTraceOSSConfig() *TraceOSSConfig {
	return &TraceOSSConfig{
		Endpoint:        os.Getenv("TRACE_OSS_ENDPOINT"),
		AccessKeyID:     os.Getenv("TRACE_OSS_ACCESS_KEY_ID"),
		AccessKeySecret: os.Getenv("TRACE_OSS_ACCESS_KEY_SECRET"),
		BucketName:      GetEnvOrDefaultString("TRACE_OSS_BUCKET", "lingmiao-newapi"),
	}
}
