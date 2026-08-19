package main

import (
	"fmt"
	"os"
	"strconv"
)

// Config holds configuration for trace uploader
type Config struct {
	RedisURL               string
	OSSEndpoint            string
	OSSAccessKeyID         string
	OSSAccessKeySecret     string
	OSSBucket              string
	UploadIntervalSeconds  int
	SessionTimeoutSeconds  int
	QueueKey               string
	SessionPrefix          string

	// Bounded aggregation. Idle timeout used to be the only flush trigger, so a
	// session that kept receiving records never went stale and the buffer grew
	// until the process was OOM-killed — which also strands the processing list
	// unacked and causes reprocessing on restart.
	//
	// SessionMaxRecords / SessionMaxBytes bound one session; a few long-context
	// records can outweigh many small ones, so both dimensions are needed.
	SessionMaxRecords int
	SessionMaxBytes   int64
	// AggregatorMaxBytes bounds the process. Per-session ceilings do not: many
	// concurrently active sessions each stay under their own limit while the
	// total keeps growing.
	AggregatorMaxBytes int64
}

// LoadConfig loads configuration from environment variables
func LoadConfig() (*Config, error) {
	cfg := &Config{
		RedisURL:               os.Getenv("REDIS_CONN_STRING"),
		OSSEndpoint:            os.Getenv("TRACE_OSS_ENDPOINT"),
		OSSAccessKeyID:         os.Getenv("TRACE_OSS_ACCESS_KEY_ID"),
		OSSAccessKeySecret:     os.Getenv("TRACE_OSS_ACCESS_KEY_SECRET"),
		OSSBucket:              os.Getenv("TRACE_OSS_BUCKET"),
		UploadIntervalSeconds:  getEnvInt("TRACE_UPLOAD_INTERVAL", 3600),
		SessionTimeoutSeconds:  getEnvInt("TRACE_SESSION_TIMEOUT", 1800),
		QueueKey:               getEnvString("TRACE_QUEUE_KEY", "trace:queue"),
		SessionPrefix:          getEnvString("TRACE_SESSION_PREFIX", "trace:session:"),
		SessionMaxRecords:      positiveEnvInt("TRACE_SESSION_MAX_RECORDS", defaultSessionMaxRecords),
		SessionMaxBytes:        positiveEnvInt64("TRACE_SESSION_MAX_BYTES", defaultSessionMaxBytes),
		AggregatorMaxBytes:     positiveEnvInt64("TRACE_AGGREGATOR_MAX_BYTES", defaultAggregatorMaxBytes),
	}

	// Validate required fields
	if cfg.RedisURL == "" {
		return nil, fmt.Errorf("REDIS_CONN_STRING is required")
	}
	if cfg.OSSEndpoint == "" {
		return nil, fmt.Errorf("TRACE_OSS_ENDPOINT is required")
	}
	if cfg.OSSAccessKeyID == "" {
		return nil, fmt.Errorf("TRACE_OSS_ACCESS_KEY_ID is required")
	}
	if cfg.OSSAccessKeySecret == "" {
		return nil, fmt.Errorf("TRACE_OSS_ACCESS_KEY_SECRET is required")
	}
	if cfg.OSSBucket == "" {
		return nil, fmt.Errorf("TRACE_OSS_BUCKET is required")
	}

	return cfg, nil
}

// Bounded aggregation defaults. AggregatorMaxBytes stays well above
// SessionMaxBytes so a single session cannot hold the process at the watermark
// on its own.
const (
	defaultSessionMaxRecords  = 50
	defaultSessionMaxBytes    = 4 * 1024 * 1024   // 4 MiB
	defaultAggregatorMaxBytes = 192 * 1024 * 1024 // 192 MiB
)

// positiveEnvInt / positiveEnvInt64 reject non-positive overrides: a bound of 0
// would remove the very ceiling it configures and restore unbounded growth, so a
// typo must not silently disable the limit.
func positiveEnvInt(key string, defaultValue int) int {
	if value := getEnvInt(key, defaultValue); value > 0 {
		return value
	}
	return defaultValue
}

func positiveEnvInt64(key string, defaultValue int64) int64 {
	if raw := os.Getenv(key); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			return parsed
		}
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if val := os.Getenv(key); val != "" {
		if intVal, err := strconv.Atoi(val); err == nil {
			return intVal
		}
	}
	return defaultValue
}

func getEnvString(key string, defaultValue string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultValue
}
