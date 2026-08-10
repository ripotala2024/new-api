package controller

import (
	"bytes"
	"context"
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

	// The handler answers with the project's {success, message} envelope, not
	// an "error" key.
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

// Unconfigured OSS is not an error: the endpoint degrades to the Redis queue and
// still answers 200 with whatever it can see. Returning 503 here would make the
// console unusable on deployments that only buffer traces in Redis.
func TestTraceQuery_GetTraces_OSSNotConfiguredFallsBackInsteadOfFailing(t *testing.T) {
	setupTraceQueryTestDB(t)
	t.Setenv("TRACE_OSS_ENDPOINT", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_ID", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "")

	prevRDB, prevRedis := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = nil, false
	t.Cleanup(func() { common.RDB, common.RedisEnabled = prevRDB, prevRedis })

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	req := httptest.NewRequest("GET", "/api/traces/123/sess-abc?limit=10", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)

	var resp map[string]interface{}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, true, resp["success"])
	assert.Equal(t, float64(0), resp["count"])
}

// A non-numeric limit must fall back to the default instead of rejecting the
// request, so a stale console link never turns into a 400.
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

// TestScanProcessingLists_IncludesClaimedRecords is the regression test for
// the query-side blindness bug: after the uploader claims records from
// trace:queue into trace:processing:{instance}, listTracesFromRedis used to
// only read trace:queue. Records in-flight (claimed but not yet uploaded to
// OSS) were invisible — making the console show "no traces" for up to
// TRACE_SESSION_TIMEOUT seconds.
//
// This test verifies that scanProcessingLists correctly reads processing keys.
func TestScanProcessingLists_IncludesClaimedRecords(t *testing.T) {
	if !common.RedisEnabled || common.RDB == nil {
		t.Skip("Redis not available")
	}

	ctx := context.Background()
	procKey := "trace:processing:test-query-visibility"
	common.RDB.Del(ctx, procKey)
	defer common.RDB.Del(ctx, procKey)

	// Simulate uploader claiming a record into the processing list
	rec := `{"token_id":99,"session_id":"sess-inflight","flow_id":"flow-vis","timestamp":"2026-01-01T00:00:00Z"}`
	common.RDB.RPush(ctx, procKey, rec)

	// scanProcessingLists should find it
	vals := scanProcessingLists(ctx)
	found := false
	for _, v := range vals {
		if strings.Contains(v, "flow-vis") {
			found = true
			break
		}
	}
	require.True(t, found, "records in processing list must be visible to query side")
}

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

	// 传 false：这里构造的是完整单行记录，首行是真实数据。
	traces, err := scanTraceJSONL(bytes.NewReader(append(line, '\n')), 10, false)
	require.NoError(t, err)
	require.Len(t, traces, 1)
	assert.Equal(t, 471, toInt(traces[0]["token_id"]))
	assert.Equal(t, "sess-big", traces[0]["session_id"])
}

func TestScanTraceJSONL_SkipsTruncatedFirstLine(t *testing.T) {
	// 模拟尾部读取：首行是被 Range 切断的残缺 JSON。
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
