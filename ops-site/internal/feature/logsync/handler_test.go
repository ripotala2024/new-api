package logsync

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestHandler 装配一个 handler，两端站点均已注册。runner 可为 nil。
func newTestHandler(t *testing.T, runner *SyncJob) (*Handler, *Store) {
	t.Helper()
	store := newTestStore(t)
	reg := station.New([]station.Station{
		{ID: "biz1", Name: "业务站1"},
		{ID: "main1", Name: "主站1", IsMain: true},
	}, "biz1")
	return NewHandler(store, reg, runner), store
}

// doReq 发一个请求并解出 JSON 响应体。pathValues 用于填充 {id} 路径参数。
func doReq(t *testing.T, h http.HandlerFunc, method, target, body string,
	pathValues map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var rdr *strings.Reader
	if body == "" {
		rdr = strings.NewReader("")
	} else {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	for k, v := range pathValues {
		req.SetPathValue(k, v)
	}
	w := httptest.NewRecorder()
	h(w, req)

	var resp map[string]any
	if w.Body.Len() > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
	}
	return w, resp
}

func TestHandler_Stations_ReturnsAllWithMainFlag(t *testing.T) {
	h, _ := newTestHandler(t, nil)

	w, resp := doReq(t, h.Stations, http.MethodGet, "/api/stations", "", nil)
	require.Equal(t, http.StatusOK, w.Code)

	list, ok := resp["stations"].([]any)
	require.True(t, ok)
	require.Len(t, list, 2, "源站与目标站都可任选，故返回全部站点")

	main := list[1].(map[string]any)
	assert.Equal(t, "main1", main["id"])
	assert.Equal(t, true, main["is_main"])
}

func TestHandler_CreateAndListRule(t *testing.T) {
	h, _ := newTestHandler(t, nil)

	w, resp := doReq(t, h.CreateRule, http.MethodPost, "/api/rules",
		`{"name":"归档","src_station":"biz1","dst_station":"main1","log_type":2,"enabled":true}`, nil)
	require.Equal(t, http.StatusOK, w.Code, resp)
	require.Equal(t, true, resp["ok"])

	w, resp = doReq(t, h.ListRules, http.MethodGet, "/api/rules", "", nil)
	require.Equal(t, http.StatusOK, w.Code)
	list := resp["rules"].([]any)
	require.Len(t, list, 1)

	got := list[0].(map[string]any)
	assert.Equal(t, "归档", got["name"])
	// 站点展示名需由 handler 补全，免得前端再拉一次站点列表自行 join。
	assert.Equal(t, "业务站1", got["src_station_name"])
	assert.Equal(t, "主站1", got["dst_station_name"])
	assert.Equal(t, "消费", got["log_type_name"])
}

// 站点被删后列表仍要能打开，且明确标出失效，而不是显示空白让人以为配置丢了。
func TestHandler_ListRules_MarksStaleStation(t *testing.T) {
	store := newTestStore(t)
	reg := station.New([]station.Station{{ID: "biz1", Name: "业务站1"}}, "biz1")
	h := NewHandler(store, reg, nil)

	_, err := store.CreateRule(context.Background(), ruleOf(nil)) // dst=main1 未注册
	require.NoError(t, err)

	w, resp := doReq(t, h.ListRules, http.MethodGet, "/api/rules", "", nil)
	require.Equal(t, http.StatusOK, w.Code)
	got := resp["rules"].([]any)[0].(map[string]any)
	assert.Contains(t, got["dst_station_name"], "已失效")
}

func TestHandler_CreateRule_RejectsSameStation(t *testing.T) {
	h, _ := newTestHandler(t, nil)

	w, resp := doReq(t, h.CreateRule, http.MethodPost, "/api/rules",
		`{"src_station":"biz1","dst_station":"biz1","log_type":2}`, nil)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotEmpty(t, resp["error"])
}

// 站点不存在时在保存阶段就要拦下，而不是等同步失败才发现。
func TestHandler_CreateRule_RejectsUnknownStation(t *testing.T) {
	h, _ := newTestHandler(t, nil)

	w, resp := doReq(t, h.CreateRule, http.MethodPost, "/api/rules",
		`{"src_station":"ghost","dst_station":"main1","log_type":2}`, nil)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, resp["error"], "源站不存在")

	w, resp = doReq(t, h.CreateRule, http.MethodPost, "/api/rules",
		`{"src_station":"biz1","dst_station":"ghost","log_type":2}`, nil)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, resp["error"], "目标站不存在")
}

func TestHandler_CreateRule_RejectsInvalidLogType(t *testing.T) {
	h, _ := newTestHandler(t, nil)

	w, _ := doReq(t, h.CreateRule, http.MethodPost, "/api/rules",
		`{"src_station":"biz1","dst_station":"main1","log_type":99}`, nil)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHandler_CreateRule_RejectsDuplicateRoute(t *testing.T) {
	h, _ := newTestHandler(t, nil)
	const body = `{"src_station":"biz1","dst_station":"main1","log_type":2}`

	w, _ := doReq(t, h.CreateRule, http.MethodPost, "/api/rules", body, nil)
	require.Equal(t, http.StatusOK, w.Code)

	w, resp := doReq(t, h.CreateRule, http.MethodPost, "/api/rules", body, nil)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotEmpty(t, resp["error"])
}

func TestHandler_UpdateRule(t *testing.T) {
	h, store := newTestHandler(t, nil)
	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)

	w, resp := doReq(t, h.UpdateRule, http.MethodPut, "/api/rules/1",
		`{"name":"改名","src_station":"biz1","dst_station":"main1","log_type":5,"enabled":false}`,
		map[string]string{"id": "1"})
	require.Equal(t, http.StatusOK, w.Code, resp)

	got, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, "改名", got.Name)
	assert.Equal(t, 5, got.LogType)
	assert.False(t, got.Enabled)
}

func TestHandler_ToggleRule(t *testing.T) {
	h, store := newTestHandler(t, nil)
	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)

	w, _ := doReq(t, h.ToggleRule, http.MethodPost, "/api/rules/1/toggle",
		`{"enabled":false}`, map[string]string{"id": "1"})
	require.Equal(t, http.StatusOK, w.Code)

	got, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	assert.False(t, got.Enabled)
}

func TestHandler_ResetCursor(t *testing.T) {
	h, store := newTestHandler(t, nil)
	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, store.AdvanceCursor(context.Background(), id, 9000, 5))

	w, _ := doReq(t, h.ResetCursor, http.MethodPost, "/api/rules/1/reset",
		`{"cursor_sec":4000}`, map[string]string{"id": "1"})
	require.Equal(t, http.StatusOK, w.Code)

	got, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	assert.EqualValues(t, 4000, got.CursorSec)
}

func TestHandler_DeleteRule(t *testing.T) {
	h, store := newTestHandler(t, nil)
	id, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)

	w, _ := doReq(t, h.DeleteRule, http.MethodDelete, "/api/rules/1", "",
		map[string]string{"id": "1"})
	require.Equal(t, http.StatusOK, w.Code)

	_, err = store.GetRule(context.Background(), id)
	assert.ErrorIs(t, err, ErrRuleNotFound)
}

// 规则不存在须回 404 而非 500 或假装成功。
func TestHandler_MissingRuleReturns404(t *testing.T) {
	h, _ := newTestHandler(t, nil)
	pv := map[string]string{"id": "4242"}

	w, _ := doReq(t, h.DeleteRule, http.MethodDelete, "/api/rules/4242", "", pv)
	assert.Equal(t, http.StatusNotFound, w.Code)

	w, _ = doReq(t, h.ToggleRule, http.MethodPost, "/api/rules/4242/toggle",
		`{"enabled":true}`, pv)
	assert.Equal(t, http.StatusNotFound, w.Code)

	w, _ = doReq(t, h.ResetCursor, http.MethodPost, "/api/rules/4242/reset",
		`{"cursor_sec":0}`, pv)
	assert.Equal(t, http.StatusNotFound, w.Code)

	w, _ = doReq(t, h.UpdateRule, http.MethodPut, "/api/rules/4242",
		`{"src_station":"biz1","dst_station":"main1","log_type":2}`, pv)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestHandler_RejectsBadPathID(t *testing.T) {
	h, _ := newTestHandler(t, nil)

	w, _ := doReq(t, h.DeleteRule, http.MethodDelete, "/api/rules/abc", "",
		map[string]string{"id": "abc"})
	assert.Equal(t, http.StatusBadRequest, w.Code)

	w, _ = doReq(t, h.DeleteRule, http.MethodDelete, "/api/rules/0", "",
		map[string]string{"id": "0"})
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHandler_RejectsMalformedBody(t *testing.T) {
	h, _ := newTestHandler(t, nil)

	w, _ := doReq(t, h.CreateRule, http.MethodPost, "/api/rules", `{"src_station":`, nil)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// 站点配置缺失导致 job 未装配时，「立即同步」须回 503 说明原因，
// 而不是 panic 或静默返回成功。
func TestHandler_RunRule_WithoutRunnerReturns503(t *testing.T) {
	h, store := newTestHandler(t, nil)
	_, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)

	w, resp := doReq(t, h.RunRule, http.MethodPost, "/api/rules/1/run", "",
		map[string]string{"id": "1"})
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.NotEmpty(t, resp["error"])
}

func TestHandler_RunRule_ReturnsStat(t *testing.T) {
	src := &fakeSrc{logs: []upstream.LogRow{
		logRow(1, testNow-100, "req-1"),
		logRow(2, testNow-99, "req-2"),
	}}
	dst := newFakeDst()
	job, store := newTestJob(t, src, dst)
	reg := station.New([]station.Station{
		{ID: "biz1", Name: "业务站1"},
		{ID: "main1", Name: "主站1", IsMain: true},
	}, "biz1")
	h := NewHandler(store, reg, job)

	_, err := store.CreateRule(context.Background(), ruleOf(nil))
	require.NoError(t, err)

	w, resp := doReq(t, h.RunRule, http.MethodPost, "/api/rules/1/run", "",
		map[string]string{"id": "1"})
	require.Equal(t, http.StatusOK, w.Code, resp)

	stat := resp["stat"].(map[string]any)
	assert.EqualValues(t, 2, stat["fetched"])
	assert.EqualValues(t, 2, stat["inserted"])
}

// 手动触发失败时，失败原因也要落库，让列表页状态与本次操作结果一致。
func TestHandler_RunRule_FailurePersistsError(t *testing.T) {
	src := &fakeSrc{}
	dst := newFakeDst()
	job, store := newTestJob(t, src, dst)
	// 规则指向未注册站点，SyncRule 必然报错。
	reg := station.New([]station.Station{
		{ID: "biz1", Name: "业务站1"},
		{ID: "main1", Name: "主站1"},
	}, "biz1")
	h := NewHandler(store, reg, job)

	id, err := store.CreateRule(context.Background(), Rule{
		Name: "bad", SrcStation: "biz1", DstStation: "main1", LogType: 2, Enabled: true,
	})
	require.NoError(t, err)
	// 把 job 的注册表换成缺目标站的，制造失败。
	job.stations = station.New([]station.Station{{ID: "biz1", Name: "业务站1"}}, "biz1")

	w, _ := doReq(t, h.RunRule, http.MethodPost, "/api/rules/1/run", "",
		map[string]string{"id": "1"})
	assert.Equal(t, http.StatusBadGateway, w.Code)

	got, err := store.GetRule(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, StatusFailed, got.LastStatus)
	assert.NotEmpty(t, got.LastError)
}
