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
