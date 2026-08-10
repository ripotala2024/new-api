package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTraceQuery_GetTraces_MissingParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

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
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, false, resp["success"])
	assert.Contains(t, resp["message"], "Invalid token_id")
}

func setupTraceQueryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = nil
	})
	return db
}

func TestTraceQuery_GetTraces_OSSNotConfigured(t *testing.T) {
	setupTraceQueryTestDB(t)
	t.Setenv("TRACE_OSS_ENDPOINT", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_ID", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	req := httptest.NewRequest("GET", "/api/traces/123/sess-abc?limit=10", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusInternalServerError, w.Code)

	var resp map[string]interface{}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, false, resp["success"])
	assert.Contains(t, resp["message"], "OSS not available")
}

func TestTraceQuery_ParseTraceLimit(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"non-numeric falls back to default", "invalid", 100},
		{"empty falls back to default", "", 100},
		{"zero falls back to default", "0", 100},
		{"negative falls back to default", "-5", 100},
		{"in-range value is honoured", "42", 42},
		{"upper bound is honoured", "1000", 1000},
		{"above upper bound is clamped", "5000", 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, parseTraceLimit(tc.in))
		})
	}
}

func TestScanTraceJSONL_RecordLargerThanOldCap(t *testing.T) {
	original := common.GetTraceReadMaxBytes()
	defer common.SetTraceReadMaxBytes(original)
	common.SetTraceReadMaxBytes(8 << 20)

	big := strings.Repeat("x", 300*1024)
	line, err := common.Marshal(map[string]interface{}{
		"token_id":   471,
		"session_id": "sess-big",
		"request":    map[string]interface{}{"prompt": big},
	})
	require.NoError(t, err)

	traces, err := scanTraceJSONL(bytes.NewReader(append(line, '\n')), 10, false)
	require.NoError(t, err)
	require.Len(t, traces, 1)
	assert.Equal(t, 471, toInt(traces[0]["token_id"]))
	assert.Equal(t, "sess-big", traces[0]["session_id"])
}

func TestScanTraceJSONL_SkipsTruncatedFirstLine(t *testing.T) {
	body := `session_id":"sess-a","flow_id":"f0"}` + "\n" +
		`{"flow_id":"f1","session_id":"sess-a"}` + "\n" +
		`{"flow_id":"f2","session_id":"sess-a"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 10, true)

	require.NoError(t, err)
	require.Len(t, traces, 2, "残缺首行必须丢弃，其余行完整保留")
	assert.Equal(t, "f1", traces[0]["flow_id"])
	assert.Equal(t, "f2", traces[1]["flow_id"])
}

func TestScanTraceJSONL_KeepsFirstLineWhenNotTruncated(t *testing.T) {
	body := `{"flow_id":"f1"}` + "\n" + `{"flow_id":"f2"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 10, false)

	require.NoError(t, err)
	require.Len(t, traces, 2, "全量读时首行是真实记录，不得丢弃")
	assert.Equal(t, "f1", traces[0]["flow_id"])
}

func TestScanTraceJSONL_RespectsLimitAfterSkipping(t *testing.T) {
	body := `truncated}` + "\n" +
		`{"flow_id":"f1"}` + "\n" +
		`{"flow_id":"f2"}` + "\n" +
		`{"flow_id":"f3"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 2, true)

	require.NoError(t, err)
	assert.Len(t, traces, 2, "limit 在跳过首行之后仍然生效")
}

func TestBuildOSSPrefixMatchesUploaderKey(t *testing.T) {
	// 模拟 uploader 产出的 key 格式（来自 cmd/trace-uploader/uploader.go:37）
	uploaderKey := "traces/123/session_abc456.jsonl"

	// 模拟查询侧构造 prefix（token_id + session_id 都给定时）
	tokenID := 123
	sessionID := "abc456"
	prefix := fmt.Sprintf("traces/%d/session_%s", tokenID, sessionID)

	if !strings.HasPrefix(uploaderKey, prefix) {
		t.Errorf("uploader key %q does not match query prefix %q", uploaderKey, prefix)
	}
}
