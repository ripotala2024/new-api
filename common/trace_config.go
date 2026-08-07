package common

import "os"

// TraceRecordingEnabled is the runtime switch for session trace capture/query UI.
// Seeded from TRACE_ENABLED env at startup; overridable via system option "TraceEnabled".
var TraceRecordingEnabled = false

// InitTraceFromEnv loads the initial value from TRACE_ENABLED (default false).
func InitTraceFromEnv() {
	TraceRecordingEnabled = GetEnvOrDefaultBool("TRACE_ENABLED", false)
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
