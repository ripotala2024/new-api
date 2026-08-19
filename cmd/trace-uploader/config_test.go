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

// The uploader buffers records in memory and only flushed on idle timeout, so a
// single busy session could grow unbounded until the process was OOM-killed —
// which also loses the processing list ack and causes reprocessing on restart.
// These bounds are the defence, so their defaults have to be present even when
// nothing is configured.
func TestLoadConfig_BoundedAggregationDefaults(t *testing.T) {
	os.Setenv("REDIS_CONN_STRING", "redis://localhost:6379")
	os.Setenv("TRACE_OSS_ENDPOINT", "oss-cn-hangzhou.aliyuncs.com")
	os.Setenv("TRACE_OSS_ACCESS_KEY_ID", "k")
	os.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "s")
	os.Setenv("TRACE_OSS_BUCKET", "b")
	defer func() {
		for _, k := range []string{"REDIS_CONN_STRING", "TRACE_OSS_ENDPOINT",
			"TRACE_OSS_ACCESS_KEY_ID", "TRACE_OSS_ACCESS_KEY_SECRET", "TRACE_OSS_BUCKET"} {
			os.Unsetenv(k)
		}
	}()

	cfg, err := LoadConfig()
	assert.NoError(t, err)
	assert.Positive(t, cfg.SessionMaxRecords, "缺省必须有记录数上限")
	assert.Positive(t, cfg.SessionMaxBytes, "缺省必须有单会话字节上限")
	assert.Positive(t, cfg.AggregatorMaxBytes, "缺省必须有全局高水位")
	assert.Greater(t, cfg.AggregatorMaxBytes, cfg.SessionMaxBytes,
		"全局高水位必须高于单会话上限，否则单个会话就能永久顶住高水位")
}

func TestLoadConfig_BoundedAggregationFromEnv(t *testing.T) {
	os.Setenv("REDIS_CONN_STRING", "redis://localhost:6379")
	os.Setenv("TRACE_OSS_ENDPOINT", "oss-cn-hangzhou.aliyuncs.com")
	os.Setenv("TRACE_OSS_ACCESS_KEY_ID", "k")
	os.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "s")
	os.Setenv("TRACE_OSS_BUCKET", "b")
	os.Setenv("TRACE_SESSION_MAX_RECORDS", "7")
	os.Setenv("TRACE_SESSION_MAX_BYTES", "2048")
	os.Setenv("TRACE_AGGREGATOR_MAX_BYTES", "65536")
	defer func() {
		for _, k := range []string{"REDIS_CONN_STRING", "TRACE_OSS_ENDPOINT",
			"TRACE_OSS_ACCESS_KEY_ID", "TRACE_OSS_ACCESS_KEY_SECRET", "TRACE_OSS_BUCKET",
			"TRACE_SESSION_MAX_RECORDS", "TRACE_SESSION_MAX_BYTES", "TRACE_AGGREGATOR_MAX_BYTES"} {
			os.Unsetenv(k)
		}
	}()

	cfg, err := LoadConfig()
	assert.NoError(t, err)
	assert.Equal(t, 7, cfg.SessionMaxRecords)
	assert.Equal(t, int64(2048), cfg.SessionMaxBytes)
	assert.Equal(t, int64(65536), cfg.AggregatorMaxBytes)
}

// A non-positive bound would disable the very limit it configures, restoring the
// unbounded growth these settings exist to prevent. Falling back to the default
// keeps a typo from silently removing the ceiling.
func TestLoadConfig_NonPositiveBoundsFallBackToDefaults(t *testing.T) {
	os.Setenv("REDIS_CONN_STRING", "redis://localhost:6379")
	os.Setenv("TRACE_OSS_ENDPOINT", "oss-cn-hangzhou.aliyuncs.com")
	os.Setenv("TRACE_OSS_ACCESS_KEY_ID", "k")
	os.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "s")
	os.Setenv("TRACE_OSS_BUCKET", "b")
	os.Setenv("TRACE_SESSION_MAX_RECORDS", "0")
	os.Setenv("TRACE_SESSION_MAX_BYTES", "-1")
	os.Setenv("TRACE_AGGREGATOR_MAX_BYTES", "0")
	defer func() {
		for _, k := range []string{"REDIS_CONN_STRING", "TRACE_OSS_ENDPOINT",
			"TRACE_OSS_ACCESS_KEY_ID", "TRACE_OSS_ACCESS_KEY_SECRET", "TRACE_OSS_BUCKET",
			"TRACE_SESSION_MAX_RECORDS", "TRACE_SESSION_MAX_BYTES", "TRACE_AGGREGATOR_MAX_BYTES"} {
			os.Unsetenv(k)
		}
	}()

	cfg, err := LoadConfig()
	assert.NoError(t, err)
	assert.Positive(t, cfg.SessionMaxRecords, "0 应回落默认值而非取消上限")
	assert.Positive(t, cfg.SessionMaxBytes, "负值应回落默认值")
	assert.Positive(t, cfg.AggregatorMaxBytes)
}
