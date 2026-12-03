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
	mux.HandleFunc("GET /api/events/{id}/logs/{logID}", h.GetEventLog)
	mux.HandleFunc("GET /api/events/{id}/channels", h.ListEventChannels)
	mux.HandleFunc("GET /api/events", h.ListEvents)
	mux.HandleFunc("GET /api/events/{id}", h.GetEvent)
	mux.HandleFunc("GET /api/events/{id}/logs", h.ListEventLogs)
	mux.HandleFunc("GET /api/events/{id}/users", h.ListEventUsers)
	mux.HandleFunc("POST /api/events/{id}/handle", h.HandleEvent)
	mux.HandleFunc("POST /api/events/{id}/reopen", h.ReopenEvent)
	mux.HandleFunc("GET /api/config", h.GetConfig)
	mux.HandleFunc("PUT /api/config", h.SaveConfig)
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
	assert.Equal(t, StatusUnhandled, item["status"])
	assert.NotEmpty(t, item["first_request_id"], "响应须含首条请求 ID 供列表展示")
}

// TestListEventsRequestIDFilter 验证 request_id 查询参数透传到反查逻辑：
// 命中返回该事件，不命中返回空数组（而非 500 或全量）。两端都要测，
// 只测命中的话「参数被忽略」这种 bug 会伪装成通过。
func TestListEventsRequestIDFilter(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	seedEvent(t, s)

	code, body := doJSON(t, mux, http.MethodGet, "/api/events?request_id=req-1", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 1, body["total"], "命中的请求 ID 须返回所属事件")

	code, body = doJSON(t, mux, http.MethodGet, "/api/events?request_id=req-nope", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 0, body["total"], "不命中须返回空而非全量")

	// 前后空格来自复制粘贴，须被容错掉，否则客服粘贴带空格的 ID 永远查不到。
	code, body = doJSON(t, mux, http.MethodGet, "/api/events?request_id=%20req-1%20", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 1, body["total"], "请求 ID 首尾空格须被裁掉")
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

	code, body := doJSON(t, mux, http.MethodGet, "/api/overview", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 1, body["unhandled"])
	assert.EqualValues(t, 1, body["aff_users"])
	assert.EqualValues(t, 1, body["aff_calls"])
	// today_new 走真实 time.Now()，而 seed 的事件时间戳固定在 1970，
	// 故此处只断言字段存在；口径本身由 TestOverviewTodayNew 用注入时间覆盖。
	assert.Contains(t, body, "today_new")
}

// TestEventCallsEndpointReturnsAllUsers 验证 calls 接口返回事件内全部用户的调用。
// 取消 scope 参数后不再按触发用户切分，前端「影响范围」一张表看全受影响面；
// 每行须带 src_log_id，前端凭它从日志明细取回完整行打开详情弹窗。
func TestEventCallsEndpointReturnsAllUsers(t *testing.T) {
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
	code, body := doJSON(t, mux, http.MethodGet, base, "")
	require.Equal(t, http.StatusOK, code)

	items := body["items"].([]any)
	require.Len(t, items, 2, "两个用户的调用都要返回")
	users := map[string]bool{}
	for _, it := range items {
		m := it.(map[string]any)
		users[m["username"].(string)] = true
		assert.NotZero(t, m["src_log_id"], "须带 src_log_id 供前端打开详情弹窗")
	}
	assert.True(t, users["alice"])
	assert.True(t, users["bob"])

	// scope 参数已移除，带上它也不该改变结果（旧前端缓存或书签不至于查不到数据）。
	code, body = doJSON(t, mux, http.MethodGet, base+"?scope=other", "")
	require.Equal(t, http.StatusOK, code)
	assert.Len(t, body["items"].([]any), 2, "残留的 scope 参数须被忽略")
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

// TestGetEventLogEndpoint 验证详情弹窗的按需加载路径。
//
// 这是弹窗能否打开的唯一数据来源：事件下调用可达数百条而 /logs 单页上限 100，
// 前端不能靠翻页拉全量再本地查找，必须能按上游日志 ID 精确取单条。
func TestGetEventLogEndpoint(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	ctx := context.Background()

	// src_log_id 用大值，与本地主键（1、2）明显区分，防两套 ID 混用。
	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID = 7788991, "rq-real"
		l.Quota, l.UseTime, l.PromptTokens = 12345, 7, 100
	}))
	require.NoError(t, err)

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	base := "/api/events/" + strconv.FormatInt(events[0].ID, 10) + "/logs/"

	code, body := doJSON(t, mux, http.MethodGet, base+"7788991", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 7788991, body["src_log_id"])
	assert.Equal(t, "rq-real", body["request_id"])
	// 弹窗的计费/性能卡片依赖这几项，缺任一项卡片会静默显示 '-'。
	assert.EqualValues(t, 12345, body["quota"])
	assert.EqualValues(t, 7, body["use_time"])
	assert.EqualValues(t, 100, body["prompt_tokens"])

	code, _ = doJSON(t, mux, http.MethodGet, base+"999999", "")
	assert.Equal(t, http.StatusNotFound, code, "不存在的日志须 404 而非空对象")

	code, _ = doJSON(t, mux, http.MethodGet, base+"abc", "")
	assert.Equal(t, http.StatusBadRequest, code, "非法 ID 须 400")
}

// TestGetEventLogScopedToEvent 验证按事件限定：不能用 A 事件的 ID 取到 B 事件的日志。
// src_log_id 只在单个业务站内唯一，跨事件不加限定会取错行。
func TestGetEventLogScopedToEvent(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)
	ctx := context.Background()

	// 两条不同状态码的日志 → 两个独立事件。
	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID, l.StatusCode = 5001, 500 }))
	require.NoError(t, err)
	_, err = s.IngestLog(ctx, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.StatusCode, l.RequestID = 4001, 400, "rq-b"
	}))
	require.NoError(t, err)

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 2)

	byCode := map[int]int64{}
	for _, e := range events {
		byCode[e.StatusCode] = e.ID
	}
	// 拿 500 事件的 ID 去取属于 400 事件的日志，必须 404。
	path := "/api/events/" + strconv.FormatInt(byCode[500], 10) + "/logs/4001"
	code, _ := doJSON(t, mux, http.MethodGet, path, "")
	assert.Equal(t, http.StatusNotFound, code, "不得跨事件取到日志")
}
