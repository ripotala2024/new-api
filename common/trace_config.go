package common

import (
	"os"
)

// TraceEnabled returns whether trace recording is enabled
func TraceEnabled() bool {
	return GetEnvOrDefaultBool("TRACE_ENABLED", false)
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
