package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// TestScanTraceJSONL_RecordLargerThanOldCap covers the regression where the
// query side read only the first 100 KiB of a trace object. A single record
// carries the full request and response bodies and routinely exceeds that, so
// the line arrived truncated, failed to unmarshal, and the console showed no
// traces even though the objects were in OSS.
func TestScanTraceJSONL_RecordLargerThanOldCap(t *testing.T) {
	original := common.GetTraceReadMaxBytes()
	defer common.SetTraceReadMaxBytes(original)
	common.SetTraceReadMaxBytes(8 << 20)

	big := strings.Repeat("x", 300*1024) // one record well past the old 100 KiB
	line, err := common.Marshal(map[string]interface{}{
		"token_id":   471,
		"session_id": "sess-big",
		"request":    map[string]interface{}{"prompt": big},
	})
	require.NoError(t, err)

	traces, err := scanTraceJSONL(bytes.NewReader(append(line, '\n')), 10)
	require.NoError(t, err)
	require.Len(t, traces, 1)
	assert.Equal(t, 471, toInt(traces[0]["token_id"]))
	assert.Equal(t, "sess-big", traces[0]["session_id"])
}
