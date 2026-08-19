package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoadConfig_FromEnv(t *testing.T) {
	os.Setenv("REDIS_CONN_STRING", "redis://localhost:6379")
	os.Setenv("TRACE_OSS_ENDPOINT", "oss-cn-hangzhou.aliyuncs.com")
	os.Setenv("TRACE_OSS_ACCESS_KEY_ID", "test-key-id")
	os.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "test-secret")
	os.Setenv("TRACE_OSS_BUCKET", "test-bucket")
	os.Setenv("TRACE_UPLOAD_INTERVAL", "1800")
	os.Setenv("TRACE_SESSION_TIMEOUT", "900")
	defer func() {
		os.Unsetenv("REDIS_CONN_STRING")
		os.Unsetenv("TRACE_OSS_ENDPOINT")
		os.Unsetenv("TRACE_OSS_ACCESS_KEY_ID")
		os.Unsetenv("TRACE_OSS_ACCESS_KEY_SECRET")
		os.Unsetenv("TRACE_OSS_BUCKET")
		os.Unsetenv("TRACE_UPLOAD_INTERVAL")
		os.Unsetenv("TRACE_SESSION_TIMEOUT")
	}()

	cfg, err := LoadConfig()
	assert.NoError(t, err)
	assert.Equal(t, "redis://localhost:6379", cfg.RedisURL)
	assert.Equal(t, "oss-cn-hangzhou.aliyuncs.com", cfg.OSSEndpoint)
	assert.Equal(t, "test-key-id", cfg.OSSAccessKeyID)
	assert.Equal(t, "test-secret", cfg.OSSAccessKeySecret)
	assert.Equal(t, "test-bucket", cfg.OSSBucket)
	assert.Equal(t, 1800, cfg.UploadIntervalSeconds)
	assert.Equal(t, 900, cfg.SessionTimeoutSeconds)
}

func TestLoadConfig_Defaults(t *testing.T) {
	os.Setenv("REDIS_CONN_STRING", "redis://localhost:6379")
	os.Setenv("TRACE_OSS_ENDPOINT", "oss-cn-hangzhou.aliyuncs.com")
	os.Setenv("TRACE_OSS_ACCESS_KEY_ID", "test-key")
	os.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "test-secret")
	os.Setenv("TRACE_OSS_BUCKET", "test-bucket")
	defer func() {
		os.Unsetenv("REDIS_CONN_STRING")
		os.Unsetenv("TRACE_OSS_ENDPOINT")
		os.Unsetenv("TRACE_OSS_ACCESS_KEY_ID")
		os.Unsetenv("TRACE_OSS_ACCESS_KEY_SECRET")
		os.Unsetenv("TRACE_OSS_BUCKET")
	}()

	cfg, err := LoadConfig()
	assert.NoError(t, err)
	assert.Equal(t, 3600, cfg.UploadIntervalSeconds)     // Default 1 hour
	assert.Equal(t, 1800, cfg.SessionTimeoutSeconds)     // Default 30 min
	assert.Equal(t, "trace:queue", cfg.QueueKey)         // Default queue key
	assert.Equal(t, "trace:session:", cfg.SessionPrefix) // Default session prefix
}

func TestLoadConfig_MissingRequired(t *testing.T) {
	// 只清 LoadConfig 读取的变量。os.Clearenv() 会连 SystemRoot 一起清掉，
	// 之后同进程内所有 net.Listen 都会失败（Windows 上 winsock 初始化依赖它），
	// 导致后续用到 miniredis 的测试全部误报。
	for _, key := range []string{
		"REDIS_CONN_STRING",
		"TRACE_OSS_ENDPOINT",
		"TRACE_OSS_ACCESS_KEY_ID",
		"TRACE_OSS_ACCESS_KEY_SECRET",
		"TRACE_OSS_BUCKET",
		"TRACE_UPLOAD_INTERVAL",
		"TRACE_SESSION_TIMEOUT",
		"TRACE_QUEUE_KEY",
		"TRACE_SESSION_PREFIX",
	} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}

	_, err := LoadConfig()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "REDIS_CONN_STRING")
}
