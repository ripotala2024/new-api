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
