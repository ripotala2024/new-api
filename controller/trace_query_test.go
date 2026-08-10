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

// resetTraceOSSClientCache 清掉包级 OSS 客户端缓存，否则同包内先建过客户端的
// 测试会让「未配置」分支走不到。
func resetTraceOSSClientCache(t *testing.T) {
	t.Helper()
	ossClientMutex.Lock()
	ossClientCache = nil
	ossBucketCache = nil
	ossClientMutex.Unlock()
}

func TestTraceQuery_GetTraces_OSSNotConfiguredReturnsEmptyListNotError(t *testing.T) {
	setupTraceQueryTestDB(t)
	resetTraceOSSClientCache(t)
	t.Setenv("TRACE_OSS_ENDPOINT", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_ID", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_SECRET", "")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	req := httptest.NewRequest("GET", "/api/traces/123/sess-abc?limit=10", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// 未配置对象存储是有效部署状态，不能让轨迹页面崩成 500。
	require.Equal(t, http.StatusOK, w.Code)

	var resp map[string]interface{}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, true, resp["success"])
	assert.Equal(t, float64(0), resp["count"])
	assert.Equal(t, "unconfigured", resp["source"])
	// 响应结构必须与正常路径一致，前端解析不能因分支不同而失败。
	assert.Equal(t, []interface{}{}, resp["traces"])
	assert.NotEmpty(t, resp["message"])
}

func TestTraceQuery_ResponseCarriesPendingArchiveHint(t *testing.T) {
	setupTraceQueryTestDB(t)
	resetTraceOSSClientCache(t)
	t.Setenv("TRACE_OSS_ENDPOINT", "")
	t.Setenv("TRACE_OSS_ACCESS_KEY_ID", "")

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/traces/:token_id/:session_id", GetTraces)

	req := httptest.NewRequest("GET", "/api/traces/123/sess-abc", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	var resp map[string]interface{}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	// 纯 OSS 查询存在归档延迟，调用方必须能知道「查不到不等于没有」。
	assert.NotEmpty(t, resp["pending_hint"], "响应需携带未归档记录提示")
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

// TestBuildOSSPrefixMatchesUploaderKey 锁住写入侧对象键与查询侧 ListObjects
// 前缀的跨侧契约。两侧都调真实生产代码：写入侧的键格式由
// common.TraceSessionObjectKey 提供（cmd/trace-uploader 的 buildSessionObjectKey
// 直接委托给它），查询侧的前缀由 buildTraceListPrefixes 构造。
// 任一侧改格式而另一侧没跟上，本测试即失败。
func TestBuildOSSPrefixMatchesUploaderKey(t *testing.T) {
	cases := []struct {
		name      string
		tokenID   int
		sessionID string
	}{
		{"普通会话", 123, "abc456"},
		{"UUID 会话", 7, "866083c0-5036-4967-bf09-ddde403d2713"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uploaderKey := common.TraceSessionObjectKey(tc.tokenID, tc.sessionID)

			prefixes := buildTraceListPrefixes(traceFilter{TokenID: tc.tokenID, SessionID: tc.sessionID})
			require.Len(t, prefixes, 1, "token+session 全给定时应收敛到单一前缀")

			assert.True(t, strings.HasPrefix(uploaderKey, prefixes[0]),
				"uploader key %q 未被查询前缀 %q 命中", uploaderKey, prefixes[0])
		})
	}
}

// TestBuildTracePrefixMatchesTokenScopedKeys 锁住只给 token_id 时的前缀
// 仍能命中该 token 下由写入侧产出的任意会话对象。
func TestBuildTracePrefixMatchesTokenScopedKeys(t *testing.T) {
	prefixes := buildTraceListPrefixes(traceFilter{TokenID: 123})
	require.Len(t, prefixes, 1)

	for _, sessionID := range []string{"abc456", "", "sess-with-dash"} {
		key := common.TraceSessionObjectKey(123, sessionID)
		assert.True(t, strings.HasPrefix(key, prefixes[0]),
			"uploader key %q 未被 token 级前缀 %q 命中", key, prefixes[0])
	}
}
