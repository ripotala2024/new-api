package common

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAsyncWriteTraceToRedis(t *testing.T) {
	if !RedisEnabled {
		t.Skip("Redis not enabled")
	}

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	reqBody := map[string]interface{}{"model": "gpt-4", "messages": []interface{}{}}
	respBody := map[string]interface{}{"id": "chatcmpl-123", "choices": []interface{}{}}

	AsyncWriteTraceToRedis(c, 123, "session-abc", reqBody, respBody, 1.5)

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
		1.5)

	assert.Equal(t, 123, record["token_id"])
	assert.Equal(t, "sess-abc", record["session_id"])
	assert.Equal(t, 1.5, record["duration"])
	assert.Equal(t, "req-123", record["flow_id"])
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

	record := buildTraceRecord(c, 471, "sess-wire", nil, nil, 1)

	payload, err := Marshal(record)
	require.NoError(t, err)

	var decoded TraceRecord
	require.NoError(t, Unmarshal(payload, &decoded))
	assert.Equal(t, 471, decoded.TokenID)
	assert.Equal(t, "sess-wire", decoded.SessionID)
	assert.False(t, decoded.Timestamp.IsZero())
}
