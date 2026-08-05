package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestTraceQuery_GetTraces_MissingParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	// Missing session_id
	req := httptest.NewRequest("GET", "/api/traces/123", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestTraceQuery_GetTraces_InvalidTokenID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	req := httptest.NewRequest("GET", "/api/traces/invalid/sess-abc", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Contains(t, resp["error"], "Invalid token_id")
}

func TestTraceQuery_GetTraces_OSSNotConfigured(t *testing.T) {
	// Clear OSS env vars
	os.Unsetenv("TRACE_OSS_ENDPOINT")
	os.Unsetenv("TRACE_OSS_ACCESS_KEY_ID")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	req := httptest.NewRequest("GET", "/api/traces/123/sess-abc?limit=10", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Contains(t, resp["error"], "OSS not configured")
}

func TestTraceQuery_GetTraces_InvalidLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	// Set dummy OSS config to pass config check
	os.Setenv("TRACE_OSS_ENDPOINT", "oss-test.com")
	os.Setenv("TRACE_OSS_ACCESS_KEY_ID", "test")
	os.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "test")
	defer os.Unsetenv("TRACE_OSS_ENDPOINT")
	defer os.Unsetenv("TRACE_OSS_ACCESS_KEY_ID")
	defer os.Unsetenv("TRACE_OSS_ACCESS_KEY_SECRET")

	// Invalid limit should default to 100
	req := httptest.NewRequest("GET", "/api/traces/123/sess-abc?limit=invalid", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Should proceed past validation (will fail at OSS read, but limit is accepted)
	assert.NotEqual(t, http.StatusBadRequest, w.Code)
}
