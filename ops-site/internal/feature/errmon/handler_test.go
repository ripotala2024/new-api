package errmon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestServer 起一个挂好 errmon 路由的 mux，路径与 Feature.Mount 保持一致
// （含 {id} 路径变量，测 pathID 解析）。
func newTestServer(t *testing.T, s *Store) *http.ServeMux {
	t.Helper()
	h := NewHandler(s, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/stations", h.Stations)
	mux.HandleFunc("GET /api/overview", h.Overview)
	mux.HandleFunc("GET /api/events/{id}/calls", h.ListEventCalls)
	mux.HandleFunc("GET /api/events/{id}/channels", h.ListEventChannels)
	mux.HandleFunc("GET /api/events", h.ListEvents)
	mux.HandleFunc("GET /api/events/{id}", h.GetEvent)
	mux.HandleFunc("GET /api/events/{id}/logs", h.ListEventLogs)
	mux.HandleFunc("GET /api/events/{id}/users", h.ListEventUsers)
	mux.HandleFunc("POST /api/events/{id}/handle", h.HandleEvent)
	mux.HandleFunc("POST /api/events/{id}/reopen", h.ReopenEvent)
	return mux
}

func doJSON(t *testing.T, mux *http.ServeMux, method, path, body string) (int, map[string]any) {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var out map[string]any
	if w.Body.Len() > 0 {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), "响应非合法 JSON: %s", w.Body.String())
	}
	return w.Code, out
}

// seedEvent 入一条日志并返回生成的事件 ID。
func seedEvent(t *testing.T, s *Store) int64 {
	t.Helper()
	_, err := s.IngestLog(context.Background(), logOf(nil))
	require.NoError(t, err)
	events, _, err := s.ListEvents(context.Background(), EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	return events[0].ID
}

// TestListEventsResponseShape 验证列表响应结构与去重统计随响应返回。
func TestListEventsResponseShape(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	seedEvent(t, s)

	code, body := doJSON(t, mux, http.MethodGet, "/api/events", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 1, body["total"])
	assert.EqualValues(t, 1, body["page"])
	assert.EqualValues(t, defaultPageSize, body["page_size"])

	items, ok := body["items"].([]any)
	require.True(t, ok, "items 须为数组")
	require.Len(t, items, 1)
	item := items[0].(map[string]any)
	assert.EqualValues(t, 1, item["user_count"], "响应须含实时聚合的影响用户数")
	assert.EqualValues(t, 1, item["call_count"])
	assert.Equal(t, KindPublic, item["merge_kind"])
	assert.Equal(t, StatusUnhandled, item["status"])
}

// TestListEventsPageSizeClamp 验证分页参数护栏：超上限被夹到 maxPageSize，
// 非法值回落默认，防止一次拉爆整库。
func TestListEventsPageSizeClamp(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)

	cases := []struct {
		query string
		want  int
	}{
		{"page_size=9999", maxPageSize},
		{"page_size=abc", defaultPageSize},
		{"page_size=0", defaultPageSize},
		{"page_size=-5", defaultPageSize},
		{"page_size=50", 50},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			code, body := doJSON(t, mux, http.MethodGet, "/api/events?"+tc.query, "")
			require.Equal(t, http.StatusOK, code)
			assert.EqualValues(t, tc.want, body["page_size"])
		})
	}
}

// TestGetEventNotFoundReturns404 验证事件不存在时返回 404 而非 500。
func TestGetEventNotFoundReturns404(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)

	code, body := doJSON(t, mux, http.MethodGet, "/api/events/9999", "")
	assert.Equal(t, http.StatusNotFound, code)
	assert.NotEmpty(t, body["error"])
}

// TestInvalidEventIDReturns400 验证非法路径 ID 被拒。
func TestInvalidEventIDReturns400(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)

	for _, path := range []string{"/api/events/abc", "/api/events/0", "/api/events/-1"} {
		t.Run(path, func(t *testing.T) {
			code, body := doJSON(t, mux, http.MethodGet, path, "")
			assert.Equal(t, http.StatusBadRequest, code)
			assert.NotEmpty(t, body["error"])
		})
	}
}

// TestHandleEventEndpoint 验证处置接口的必填校验与成功路径。
func TestHandleEventEndpoint(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	id := seedEvent(t, s)
	base := "/api/events/" + strconv.FormatInt(id, 10)

	t.Run("处理方案为空被拒", func(t *testing.T) {
		code, body := doJSON(t, mux, http.MethodPost, base+"/handle",
			`{"status":"handled","resolution":"  "}`)
		assert.Equal(t, http.StatusBadRequest, code)
		assert.NotEmpty(t, body["error"])
	})

	t.Run("非法状态被拒", func(t *testing.T) {
		code, _ := doJSON(t, mux, http.MethodPost, base+"/handle",
			`{"status":"deleted","resolution":"理由"}`)
		assert.Equal(t, http.StatusBadRequest, code)
	})

	t.Run("请求体非法 JSON 被拒", func(t *testing.T) {
		code, _ := doJSON(t, mux, http.MethodPost, base+"/handle", `{oops`)
		assert.Equal(t, http.StatusBadRequest, code)
	})

	t.Run("正常处置", func(t *testing.T) {
		code, body := doJSON(t, mux, http.MethodPost, base+"/handle",
			`{"status":"handled","resolution":"已切换到备用渠道","operator":"admin"}`)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, true, body["ok"])

		ev, err := s.GetEvent(context.Background(), id)
		require.NoError(t, err)
		assert.Equal(t, StatusHandled, ev.Status)
		assert.Equal(t, "已切换到备用渠道", ev.Resolution)
		assert.Equal(t, "admin", ev.HandledBy)
		assert.NotZero(t, ev.HandledAt)
	})
}

// TestReopenEndpointConflictReturns409 验证改回未处理遇同键冲突时返回 409，
// 让前端能提示「先处置那一个」而非当成服务器错误。
func TestReopenEndpointConflictReturns409(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	ctx := context.Background()

	first := seedEvent(t, s)
	require.NoError(t, s.HandleEvent(ctx, first, StatusHandled, "处理完毕", "admin", 2000))
	// 同键新日志建第二个未处理事件。
	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.CreatedAt = 3000 }))
	require.NoError(t, err)

	code, body := doJSON(t, mux, http.MethodPost,
		"/api/events/"+strconv.FormatInt(first, 10)+"/reopen", "")
	assert.Equal(t, http.StatusConflict, code)
	assert.NotEmpty(t, body["error"])
}

// TestReopenEndpointSuccess 验证正常改回路径。
func TestReopenEndpointSuccess(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	ctx := context.Background()

	id := seedEvent(t, s)
	require.NoError(t, s.HandleEvent(ctx, id, StatusHandled, "处理完毕", "admin", 2000))

	code, body := doJSON(t, mux, http.MethodPost,
		"/api/events/"+strconv.FormatInt(id, 10)+"/reopen", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, true, body["ok"])

	ev, err := s.GetEvent(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, StatusUnhandled, ev.Status)
}

// TestEventLogsEndpointCarriesTraceKeys 验证日志明细返回链路追溯所需的三个键：
// 前端拿 station_id + request_id + src_log_id 去调 logaggr 的 /api/trace。
func TestEventLogsEndpointCarriesTraceKeys(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	id := seedEvent(t, s)

	code, body := doJSON(t, mux, http.MethodGet,
		"/api/events/"+strconv.FormatInt(id, 10)+"/logs", "")
	require.Equal(t, http.StatusOK, code)

	items := body["items"].([]any)
	require.Len(t, items, 1)
	lg := items[0].(map[string]any)
	assert.Equal(t, "biz1", lg["station_id"])
	assert.Equal(t, "req-1", lg["request_id"])
	assert.EqualValues(t, 1, lg["src_log_id"])
	assert.Equal(t, "up-1", lg["upstream_request_id"])
}

// TestOverviewEndpoint 验证统计接口返回 KPI、趋势与分布三部分。
func TestOverviewEndpoint(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	seedEvent(t, s)

	code, body := doJSON(t, mux, http.MethodGet, "/api/overview?range=3600&bucket=300", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 1, body["unhandled"])
	assert.EqualValues(t, 1, body["public"], "502 应计入公共故障档")
	assert.EqualValues(t, 1, body["aff_users"])
	assert.NotNil(t, body["trend"], "须返回趋势数组")
	assert.NotNil(t, body["code_dist"], "须返回状态码分布")
}

// TestOverviewBucketClamp 验证桶数护栏：bucket=0 或区间/桶宽超上限时自动放大桶宽，
// 防超长区间产出巨量数据点。
func TestOverviewBucketClamp(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)

	for _, q := range []string{
		"range=259200&bucket=0", // 前端默认传 0 让后端自选
		"range=259200&bucket=1", // 3 天 / 1 秒 = 25.9 万点
	} {
		t.Run(q, func(t *testing.T) {
			code, body := doJSON(t, mux, http.MethodGet, "/api/overview?"+q, "")
			require.Equal(t, http.StatusOK, code)
			trend, ok := body["trend"].([]any)
			require.True(t, ok)
			assert.LessOrEqual(t, len(trend), maxTrendBuckets+1,
				"数据点数须被 maxTrendBuckets 限制")
		})
	}
}

// TestEventCallsEndpointScopes 验证 calls 接口按 scope 划分触发用户与其他用户，
// 并回显 trigger_user 供前端标注 Tab② 的主体。
func TestEventCallsEndpointScopes(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	ctx := context.Background()

	id := seedEvent(t, s) // alice, req-1
	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID, l.CreatedAt = 2, "req-2", 1010
		l.Username, l.TokenID = "bob", 22
	}))
	require.NoError(t, err)

	base := "/api/events/" + strconv.FormatInt(id, 10) + "/calls"

	code, body := doJSON(t, mux, http.MethodGet, base+"?scope=same", "")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "alice", body["trigger_user"])
	require.Len(t, body["items"].([]any), 1)

	code, body = doJSON(t, mux, http.MethodGet, base+"?scope=other", "")
	require.Equal(t, http.StatusOK, code)
	items := body["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "bob", items[0].(map[string]any)["username"])
}

// TestEventChannelsEndpoint 验证渠道视角接口返回聚合项。
func TestEventChannelsEndpoint(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	id := seedEvent(t, s)

	code, body := doJSON(t, mux, http.MethodGet,
		"/api/events/"+strconv.FormatInt(id, 10)+"/channels", "")
	require.Equal(t, http.StatusOK, code)
	items := body["items"].([]any)
	require.Len(t, items, 1)
	assert.EqualValues(t, 7, items[0].(map[string]any)["channel_id"])
}

// TestStationsEndpointExcludesMain 验证站点筛选只给业务站：
// 报错只从业务站采集，把主站列进筛选器会得到永远为空的结果。
func TestStationsEndpointExcludesMain(t *testing.T) {
	s := newTestStore(t)
	h := NewHandler(s, station.New([]station.Station{
		{ID: "biz1", Name: "业务站1", IsMain: false},
		{ID: "main1", Name: "主站1", IsMain: true},
		{ID: "biz2", Name: "业务站2", IsMain: false},
	}, ""))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/stations", h.Stations)

	code, body := doJSON(t, mux, http.MethodGet, "/api/stations", "")
	require.Equal(t, http.StatusOK, code)

	got := map[string]bool{}
	for _, raw := range body["stations"].([]any) {
		got[raw.(map[string]any)["id"].(string)] = true
	}
	assert.True(t, got["biz1"])
	assert.True(t, got["biz2"])
	assert.False(t, got["main1"], "主站不应出现在报错监控的站点筛选中")
	assert.Len(t, got, 2)
}

// TestStationsEndpointWithoutRegistry 验证无站点注册表时返回空数组而非 null，
// 前端 `j.stations || []` 之外再多一层保障，避免 map 出 undefined。
func TestStationsEndpointWithoutRegistry(t *testing.T) {
	h := NewHandler(newTestStore(t), nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/stations", h.Stations)

	code, body := doJSON(t, mux, http.MethodGet, "/api/stations", "")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, body["stations"])
	assert.NotNil(t, body["stations"], "应为空数组而非 null")
}

// TestEventUsersEndpoint 验证受影响用户接口返回聚合项。
func TestEventUsersEndpoint(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	ctx := context.Background()

	id := seedEvent(t, s)
	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) {
		l.SrcLogID = 2
		l.Username, l.TokenID = "bob", 22
		l.RequestID, l.CreatedAt = "req-2", 1010
	}))
	require.NoError(t, err)

	code, body := doJSON(t, mux, http.MethodGet,
		"/api/events/"+strconv.FormatInt(id, 10)+"/users", "")
	require.Equal(t, http.StatusOK, code)

	items := body["items"].([]any)
	require.Len(t, items, 2, "两个用户受影响")
}
