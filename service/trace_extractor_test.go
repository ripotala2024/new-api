package service

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestExtractSessionID_FromHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Request.Header.Set("x-claude-code-session-id", "sess-abc123")

	sessionID := ExtractSessionID(c)
	if sessionID != "sess-abc123" {
		t.Errorf("Expected session ID 'sess-abc123', got '%s'", sessionID)
	}
}

func TestExtractSessionID_FallbackUUID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)

	sessionID := ExtractSessionID(c)
	if sessionID == "" {
		t.Error("Expected non-empty session ID (UUID), got empty string")
	}
	if len(sessionID) < 32 {
		t.Errorf("Expected UUID-like session ID (>= 32 chars), got '%s' (%d chars)", sessionID, len(sessionID))
	}
}
