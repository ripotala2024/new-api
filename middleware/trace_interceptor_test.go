package middleware

import (
	"bytes"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func TestTraceInterceptor_NonStreamingRequest(t *testing.T) {
	os.Setenv("TRACE_ENABLED", "true")
	defer os.Unsetenv("TRACE_ENABLED")

	if !common.RedisEnabled {
		t.Skip("Redis not enabled")
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(TraceInterceptor())
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		// Simulate relay response
		c.JSON(200, gin.H{"id": "chatcmpl-123", "choices": []gin.H{}})
	})

	reqBody := `{"model":"gpt-4","messages":[]}`
	req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewBufferString(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-claude-code-session-id", "sess-test")
	req.Header.Set("Authorization", "Bearer sk-test")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	// Wait for async write
	time.Sleep(100 * time.Millisecond)

	// Verify Redis queue has entry (basic smoke test)
	// Full validation is in trace_writer_test.go
}
