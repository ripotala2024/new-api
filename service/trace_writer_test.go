package service

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

func TestAsyncWriteTraceToRedis_Success(t *testing.T) {
	// Setup: mock Redis (requires Redis running or use miniredis)
	if !common.RedisEnabled {
		t.Skip("Redis not enabled, skipping test")
	}

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	tokenID := 123
	sessionID := "sess-test-123"
	requestBody := map[string]interface{}{"model": "gpt-4", "messages": []interface{}{}}
	responseBody := map[string]interface{}{"id": "chatcmpl-123", "choices": []interface{}{}}
	duration := 2.5

	// Execute
	AsyncWriteTraceToRedis(c, tokenID, sessionID, requestBody, responseBody, duration)

	// Wait for async write (goroutine)
	time.Sleep(100 * time.Millisecond)

	// Verify: check Redis queue
	ctx := context.Background()
	result, err := common.RDB.LPop(ctx, "trace:queue").Result()
	if err == redis.Nil {
		t.Fatal("Expected trace record in Redis queue, got empty")
	}
	if err != nil {
		t.Fatalf("Redis LPop failed: %v", err)
	}

	var record map[string]interface{}
	if err := json.Unmarshal([]byte(result), &record); err != nil {
		t.Fatalf("Failed to unmarshal trace record: %v", err)
	}

	if record["session_id"] != sessionID {
		t.Errorf("Expected session_id '%s', got '%v'", sessionID, record["session_id"])
	}
}

func TestBuildTraceRecord_Structure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	record := buildTraceRecord(c, 123, "sess-abc", map[string]interface{}{"model": "gpt-4"}, map[string]interface{}{"id": "msg-1"}, 1.5)

	if record["request"] == nil {
		t.Error("Expected 'request' field in trace record")
	}
	if record["response"] == nil {
		t.Error("Expected 'response' field in trace record")
	}
	if record["flow_id"] == nil || record["flow_id"] == "" {
		t.Error("Expected non-empty 'flow_id' field")
	}
	if record["duration"] != 1.5 {
		t.Errorf("Expected duration 1.5, got %v", record["duration"])
	}
}
