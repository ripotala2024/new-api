package logaggr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

type fakeUp struct {
	gotFilter     upstream.LogFilter
	gotPage       int
	gotPageSize   int
	rows          []upstream.LogRow
	byReqID       map[string][]upstream.LogRow // 按 RequestID 返回不同结果（链路追踪用）
	total         int64
	err           error
	stat          upstream.LogStatData
	statErr       error
	gotStatFilter upstream.LogFilter
	currency      upstream.CurrencyConfig
	currencyErr   error
}

func (f *fakeUp) LogList(_ context.Context, flt upstream.LogFilter, page, pageSize int) ([]upstream.LogRow, int64, error) {
	f.gotFilter, f.gotPage, f.gotPageSize = flt, page, pageSize
	if f.err != nil {
		return nil, 0, f.err
	}
	if f.byReqID != nil {
		return f.byReqID[flt.RequestID], int64(len(f.byReqID[flt.RequestID])), nil
	}
	return f.rows, f.total, nil
}
func (f *fakeUp) LogStat(_ context.Context, flt upstream.LogFilter) (upstream.LogStatData, error) {
	f.gotStatFilter = flt
	if f.statErr != nil {
		return upstream.LogStatData{}, f.statErr
	}
	return f.stat, nil
}
func (f *fakeUp) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	if f.currencyErr != nil {
		return upstream.CurrencyConfig{}, f.currencyErr
	}
	return f.currency, nil
}
func (f *fakeUp) ChannelList(context.Context) ([]upstream.ChannelRow, error) { return nil, nil }
func (f *fakeUp) DisableChannel(context.Context, int) error                  { return nil }
func (f *fakeUp) EnableChannel(context.Context, int) error                   { return nil }
func (f *fakeUp) DeleteLogs(context.Context, int64) (int64, error)           { return 0, nil }
func (f *fakeUp) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}
func (f *fakeUp) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUp) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeUp) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (f *fakeUp) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUp) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUp) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}
func (f *fakeUp) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) TokenGetByID(context.Context, int64) (upstream.TokenRow, error) {
	return upstream.TokenRow{}, nil
}
func (f *fakeUp) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error {
	return nil
}
func (f *fakeUp) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}

func TestQueryParsesFiltersAndPaging(t *testing.T) {
	fu := &fakeUp{rows: []upstream.LogRow{{ID: 1, Type: 2, ChannelID: 42, Username: "a"}}, total: 88}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet,
		"/f/logaggr/api/query?station=cn&type=2&username=a&model_name=gpt&p=3&page_size=50", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	var res QueryResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Total != 88 || len(res.Items) != 1 || res.Items[0].ChannelID != 42 {
		t.Fatalf("res 异常: %+v", res)
	}
	if res.Items[0].Type != 2 || res.Items[0].TypeName != "消费" {
		t.Fatalf("type 字段未透传: %+v", res.Items[0])
	}
	if fu.gotFilter.Type != 2 || fu.gotFilter.Username != "a" || fu.gotFilter.ModelName != "gpt" {
		t.Errorf("filter 解析错: %+v", fu.gotFilter)
	}
	if fu.gotPage != 3 || fu.gotPageSize != 50 {
		t.Errorf("page/size 解析错: %d/%d", fu.gotPage, fu.gotPageSize)
	}
}

func TestQueryClampsPageSize(t *testing.T) {
	fu := &fakeUp{}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/query?station=cn&page_size=9999", nil)
	h.Query(httptest.NewRecorder(), req)
	if fu.gotPageSize != maxPageSize {
		t.Errorf("pageSize 未被夹到上限: got %d want %d", fu.gotPageSize, maxPageSize)
	}
}

func TestQueryUpstreamErrorReturns502(t *testing.T) {
	fu := &fakeUp{err: &upstream.UpstreamError{Station: "cn", Code: "401", Msg: "SK 失效"}}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/query?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("code=%d want 502", rec.Code)
	}
}

// TestQueryTransfersFullFields 锁定后端把令牌/耗时/tokens/额度等全量字段透传到 LogView，
// 并把 Other JSON 解析成 parsed_other 供前端结构化渲染。此前这些字段被三层链路丢弃。
func TestQueryTransfersFullFields(t *testing.T) {
	fu := &fakeUp{rows: []upstream.LogRow{{
		ID: 7, Type: 2, TokenName: "sk-live", TokenID: 33, ModelName: "gpt-4o",
		Quota: 12345, PromptTokens: 100, CompletionTokens: 200, UseTime: 3, IsStream: true,
		Group: "vip", IP: "1.2.3.4", RequestID: "req-1", UpstreamRequestID: "up-1",
		Other: `{"model_ratio":2.5,"group_ratio":1,"frt":880}`,
	}}, total: 1}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/query?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	var res QueryResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	it := res.Items[0]
	if it.TokenName != "sk-live" || it.TokenID != 33 {
		t.Errorf("令牌字段未透传: name=%q id=%d", it.TokenName, it.TokenID)
	}
	if it.Quota != 12345 || it.PromptTokens != 100 || it.CompletionTokens != 200 {
		t.Errorf("计费字段未透传: quota=%d p=%d c=%d", it.Quota, it.PromptTokens, it.CompletionTokens)
	}
	if it.UseTime != 3 || !it.IsStream {
		t.Errorf("耗时/流式未透传: use_time=%d stream=%v", it.UseTime, it.IsStream)
	}
	if it.Group != "vip" || it.IP != "1.2.3.4" || it.RequestID != "req-1" || it.UpstreamRequestID != "up-1" {
		t.Errorf("元信息未透传: %+v", it)
	}
	if it.ParsedOther == nil || it.ParsedOther["model_ratio"] != 2.5 || it.ParsedOther["frt"] != float64(880) {
		t.Errorf("parsed_other 解析错: %+v", it.ParsedOther)
	}
}

// TestParseOtherInvalidReturnsNil 锁定非法/空 Other 不下发 parsed_other（前端按无数据兜底）。
func TestParseOtherInvalidReturnsNil(t *testing.T) {
	if parseOther("") != nil {
		t.Error("空串应返回 nil")
	}
	if parseOther("not-json") != nil {
		t.Error("非法 JSON 应返回 nil")
	}
	if m := parseOther(`{"a":1}`); m == nil || m["a"] != float64(1) {
		t.Errorf("合法 JSON 解析错: %+v", m)
	}
}

// TestStatProxiesFilterAndData 锁定 /api/stat 端点存在、透传过滤条件、原样下发聚合数据。
// 此前 feature.go 未注册该端点，前端统计卡片必然全空。
func TestStatProxiesFilterAndData(t *testing.T) {
	fu := &fakeUp{stat: upstream.LogStatData{
		Total: 500, SuccessCount: 480, Quota: 99999, UseTimeAvg: 1.5,
		ErrorCodes: []upstream.LogStatErrCode{{Code: 429, Count: 12}},
	}}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet,
		"/f/logaggr/api/stat?station=cn&type=2&model_name=gpt&token_name=sk", nil)
	rec := httptest.NewRecorder()
	h.Stat(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if fu.gotStatFilter.Type != 2 || fu.gotStatFilter.ModelName != "gpt" || fu.gotStatFilter.TokenName != "sk" {
		t.Errorf("stat filter 未透传: %+v", fu.gotStatFilter)
	}
	var st upstream.LogStatData
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Total != 500 || st.SuccessCount != 480 || st.Quota != 99999 {
		t.Errorf("stat 聚合下发错: %+v", st)
	}
	if len(st.ErrorCodes) != 1 || st.ErrorCodes[0].Code != 429 || st.ErrorCodes[0].Count != 12 {
		t.Errorf("错误码分布下发错: %+v", st.ErrorCodes)
	}
}

// TestStatUpstreamErrorReturns502 锁定 stat 上游错误映射为 502。
func TestStatUpstreamErrorReturns502(t *testing.T) {
	fu := &fakeUp{statErr: &upstream.UpstreamError{Station: "cn", Code: "401", Msg: "SK 失效"}}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/stat?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Stat(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("code=%d want 502", rec.Code)
	}
}

// TestCurrencyReturnsConfig 锁定 currency 端点透传主站计费展示配置。
func TestCurrencyReturnsConfig(t *testing.T) {
	fu := &fakeUp{currency: upstream.CurrencyConfig{QuotaPerUnit: 500000, USDExchangeRate: 6.9}}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/currency?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Currency(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	var cfg upstream.CurrencyConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.QuotaPerUnit != 500000 || cfg.USDExchangeRate != 6.9 {
		t.Errorf("currency 下发错: %+v", cfg)
	}
}

// TestInvalidStationReturns502NotPanic 锁定：station 工厂返回 nil 时，
// query/stat/currency 均返回 502 invalid_station，而不是对 nil 上游解引用 panic。
// 这是本次修复的核心回归——此前无效 station 会 panic 打崩连接。
func TestInvalidStationReturns502NotPanic(t *testing.T) {
	h := New(func(string) upstream.Upstream { return nil }) // 工厂对未知 station 返回 nil
	cases := []struct {
		name string
		path string
		call func(http.ResponseWriter, *http.Request)
	}{
		{"query", "/f/logaggr/api/query?station=bad", h.Query},
		{"stat", "/f/logaggr/api/stat?station=bad", h.Stat},
		{"currency", "/f/logaggr/api/currency?station=bad", h.Currency},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			rec := httptest.NewRecorder()
			c.call(rec, req) // 不得 panic
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("code=%d want 502", rec.Code)
			}
			if !strings.Contains(rec.Body.String(), "invalid_station") {
				t.Errorf("body 未含 invalid_station: %s", rec.Body.String())
			}
		})
	}
}

func TestTrace(t *testing.T) {
	// 刁钻场景：业务站同一 request_id 重试 2 次，每次打到主站是不同的 upstream_request_id(M1/M2)，
	// 主站每次内部对渠道 1→2→3 降级。验证以本站重试为骨架、主站降级组缩进挂其下的嵌套流向。
	localUp := &fakeUp{rows: []upstream.LogRow{
		{ID: 10, Type: 5, CreatedAt: 100, RequestID: "A", UpstreamRequestID: "M1", Content: "重试1"},
		{ID: 20, Type: 5, CreatedAt: 100, RequestID: "A", UpstreamRequestID: "M2", Content: "重试2"},
	}}
	// 主站按 RequestID 返回不同降级组：M1 三条、M2 三条。
	mainUp := &fakeUp{byReqID: map[string][]upstream.LogRow{
		"M1": {
			{ID: 1, Type: 5, CreatedAt: 100, ChannelID: 1, Content: "M1渠道1"},
			{ID: 2, Type: 5, CreatedAt: 100, ChannelID: 2, Content: "M1渠道2"},
			{ID: 3, Type: 5, CreatedAt: 100, ChannelID: 3, Content: "M1渠道3"},
		},
		"M2": {
			{ID: 1, Type: 5, CreatedAt: 100, ChannelID: 1, Content: "M2渠道1"},
			{ID: 2, Type: 5, CreatedAt: 100, ChannelID: 2, Content: "M2渠道2"},
			{ID: 3, Type: 5, CreatedAt: 100, ChannelID: 3, Content: "M2渠道3"},
		},
	}}
	upMap := map[string]upstream.Upstream{"local": localUp, "m1": mainUp}
	h := New(func(id string) upstream.Upstream { return upMap[id] })
	h.WithMainStations(func() []StationInfo { return []StationInfo{{ID: "m1", Name: "主1"}} })

	// 点开的是重试2(id=20)。
	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/trace?station=local&request_id=A&upstream_request_id=M2&id=20", nil)
	rec := httptest.NewRecorder()
	h.Trace(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d want 200, body=%s", rec.Code, rec.Body.String())
	}
	var resp TraceResult
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("json decode: %v", err)
	}
	// 期望流向(8 条)：重试1 → M1渠道1/2/3 → 重试2 → M2渠道1/2/3。
	if len(resp.Nodes) != 8 {
		t.Fatalf("nodes=%d want 8", len(resp.Nodes))
	}
	type want struct {
		kind  string
		depth int
		body  string
	}
	wants := []want{
		{TraceKindLocal, 0, "重试1"},
		{TraceKindMain, 1, "M1渠道1"},
		{TraceKindMain, 1, "M1渠道2"},
		{TraceKindMain, 1, "M1渠道3"},
		{TraceKindLocal, 0, "重试2"},
		{TraceKindMain, 1, "M2渠道1"},
		{TraceKindMain, 1, "M2渠道2"},
		{TraceKindMain, 1, "M2渠道3"},
	}
	for i, wv := range wants {
		n := resp.Nodes[i]
		if n.Kind != wv.kind || n.Depth != wv.depth || n.Content != wv.body {
			t.Errorf("nodes[%d]=(kind=%s,depth=%d,body=%q) want (%s,%d,%q)",
				i, n.Kind, n.Depth, n.Content, wv.kind, wv.depth, wv.body)
		}
	}
	// 骨架发起节点应关联各自的 upstream_request_id。
	if resp.Nodes[0].UpstreamRequestID != "M1" || resp.Nodes[4].UpstreamRequestID != "M2" {
		t.Errorf("发起节点上游 id 关联错误: %q / %q", resp.Nodes[0].UpstreamRequestID, resp.Nodes[4].UpstreamRequestID)
	}
	// 主站组应挂在正确分组下。
	if resp.Nodes[1].GroupUpstreamID != "M1" || resp.Nodes[5].GroupUpstreamID != "M2" {
		t.Errorf("主站组分组键错误: %q / %q", resp.Nodes[1].GroupUpstreamID, resp.Nodes[5].GroupUpstreamID)
	}
	// 点开的重试2(id=20)标当前，其余不标。
	if !resp.Nodes[4].IsCurrent {
		t.Errorf("nodes[4](重试2) 应标 is_current")
	}
	if resp.Nodes[0].IsCurrent {
		t.Errorf("nodes[0](重试1) 不应标 is_current")
	}
}

func TestTrace_MissingUpstreamPlaceholder(t *testing.T) {
	// 上游日志取不到时应友好占位（Kind=missing），而非报错或丢失该次重试的流向。
	localUp := &fakeUp{rows: []upstream.LogRow{
		{ID: 10, Type: 5, CreatedAt: 100, RequestID: "A", UpstreamRequestID: "M1", Content: "重试1"},
	}}
	// 主站查 M1 返回空（已清理/未命中）。
	mainUp := &fakeUp{byReqID: map[string][]upstream.LogRow{}}
	upMap := map[string]upstream.Upstream{"local": localUp, "m1": mainUp}
	h := New(func(id string) upstream.Upstream { return upMap[id] })
	h.WithMainStations(func() []StationInfo { return []StationInfo{{ID: "m1", Name: "主1"}} })

	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/trace?station=local&request_id=A&upstream_request_id=M1&id=10", nil)
	rec := httptest.NewRecorder()
	h.Trace(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d want 200", rec.Code)
	}
	var resp TraceResult
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("json decode: %v", err)
	}
	// 期望：重试1(local) + 占位(missing)。
	if len(resp.Nodes) != 2 {
		t.Fatalf("nodes=%d want 2", len(resp.Nodes))
	}
	if resp.Nodes[0].Kind != TraceKindLocal {
		t.Errorf("nodes[0].kind=%s want local", resp.Nodes[0].Kind)
	}
	if resp.Nodes[1].Kind != TraceKindMissing || resp.Nodes[1].Note == "" {
		t.Errorf("nodes[1] 应为带提示的 missing 占位, got kind=%s note=%q", resp.Nodes[1].Kind, resp.Nodes[1].Note)
	}
	// 查询成功但空结果不应记入 errors。
	if len(resp.Errors) != 0 {
		t.Errorf("空结果不应报错, errors=%v", resp.Errors)
	}
}

func TestTrace_MainQueryErrorRecorded(t *testing.T) {
	// 主站查询真失败（接口报错）时记入 errors 且带站点名，不影响本站骨架展示。
	localUp := &fakeUp{rows: []upstream.LogRow{
		{ID: 10, Type: 5, CreatedAt: 100, RequestID: "A", UpstreamRequestID: "M1", Content: "重试1"},
	}}
	mainUp := &fakeUp{err: errors.New("401 unauthorized")}
	upMap := map[string]upstream.Upstream{"local": localUp, "m1": mainUp}
	h := New(func(id string) upstream.Upstream { return upMap[id] })
	h.WithMainStations(func() []StationInfo { return []StationInfo{{ID: "m1", Name: "国内主站"}} })

	req := httptest.NewRequest(http.MethodGet, "/f/logaggr/api/trace?station=local&request_id=A&upstream_request_id=M1&id=10", nil)
	rec := httptest.NewRecorder()
	h.Trace(rec, req)
	var resp TraceResult
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("json decode: %v", err)
	}
	if len(resp.Errors) != 1 || resp.Errors[0].StationName != "国内主站" {
		t.Fatalf("应记 1 条带站点名的错误, got %+v", resp.Errors)
	}
	// 本站骨架仍在，上游用占位兜底。
	if len(resp.Nodes) != 2 || resp.Nodes[0].Kind != TraceKindLocal || resp.Nodes[1].Kind != TraceKindMissing {
		t.Errorf("骨架/占位结构错误: %+v", resp.Nodes)
	}
}

func TestTraceAnalyticsRoutingAndNoFallback(t *testing.T) {
	var sourceCalls, analyticsCalls, redirectCalls int
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectCalls++
		w.WriteHeader(http.StatusOK)
	}))
	defer redirect.Close()
	analytics := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		analyticsCalls++
		if r.URL.Path != "/api/log/" || r.Method != http.MethodGet ||
			r.Header.Get("Authorization") != "Bearer admin-test" || r.Header.Get("New-Api-User") != "7" {
			t.Error("unexpected analytics request or credentials")
		}
		switch r.URL.Query().Get("request_id") {
		case "req":
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[{"id":11,"request_id":"req","upstream_request_id":"up"}],"total":1}}`))
		case "up":
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[{"id":22,"request_id":"up"}],"total":1}}`))
		default:
			http.Redirect(w, r, redirect.URL, http.StatusTemporaryRedirect)
		}
	}))
	defer analytics.Close()
	reg := station.New([]station.Station{
		{ID: "business", AnalyticsURL: analytics.URL, AnalyticsSK: strings.Repeat("s", 32), SK: "admin-test", UID: 7},
		{ID: "main", AnalyticsURL: analytics.URL, AnalyticsSK: strings.Repeat("s", 32), SK: "admin-test", UID: 7, IsMain: true},
		{ID: "legacy"},
	}, "business")
	source := func(id string) upstream.Upstream {
		sourceCalls++
		return &fakeUp{rows: []upstream.LogRow{{ID: 33, RequestID: "legacy"}}}
	}
	h := New(source).WithTraceUpstream(upstream.NewTraceFactory(reg, source, analytics.Client())).
		WithMainStations(func() []StationInfo { return []StationInfo{{ID: "main", Name: "main"}} })
	trace := func(stationID, requestID string) TraceResult {
		rec := httptest.NewRecorder()
		h.Trace(rec, httptest.NewRequest(http.MethodGet, "/api/trace?station="+stationID+"&request_id="+requestID, nil))
		var res TraceResult
		if rec.Code != http.StatusOK {
			t.Fatalf("trace status %d", rec.Code)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := trace("business", "req")
	if len(res.Nodes) != 2 || len(res.Errors) != 0 || analyticsCalls != 2 || sourceCalls != 0 {
		t.Fatalf("expected business and main analytics logs: %+v", res)
	}
	res = trace("business", "redirect")
	if len(res.Errors) != 1 || sourceCalls != 0 || redirectCalls != 0 {
		t.Fatalf("expected trace error without redirect/fallback: %+v", res)
	}
	res = trace("legacy", "legacy")
	if len(res.Nodes) != 1 || sourceCalls != 1 {
		t.Fatalf("legacy station did not use source: %+v", res)
	}
}

func TestTraceNarrowsTimeWindow(t *testing.T) {
	var localQuery, mainQuery string
	analytics := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("request_id") {
		case "req-1":
			localQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[{"id":11,"created_at":1787000000,"request_id":"req-1","upstream_request_id":"up-1"}],"total":1}}`))
		case "up-1":
			mainQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"success":true,"data":{"items":[{"id":22,"created_at":1787000002,"request_id":"up-1"}],"total":1}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer analytics.Close()
	reg := station.New([]station.Station{
		{ID: "biz", AnalyticsURL: analytics.URL, SK: "admin-test", UID: 7},
		{ID: "main", AnalyticsURL: analytics.URL, SK: "admin-test", UID: 7, IsMain: true},
	}, "biz")
	h := New(nil).WithTraceUpstream(upstream.NewTraceFactory(reg, nil, analytics.Client())).
		WithMainStations(func() []StationInfo { return []StationInfo{{ID: "main", Name: "main"}} })

	// 1. 传入 created_at：本站与主站均带 ±1800s 窄窗。
	rec := httptest.NewRecorder()
	h.Trace(rec, httptest.NewRequest(http.MethodGet, "/api/trace?station=biz&request_id=req-1&created_at=1787000000", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if !strings.Contains(localQuery, "start_timestamp=1786998200") || !strings.Contains(localQuery, "end_timestamp=1787001800") {
		t.Fatalf("local query missing narrow window: %s", localQuery)
	}
	if !strings.Contains(mainQuery, "start_timestamp=1786998200") || !strings.Contains(mainQuery, "end_timestamp=1787001800") {
		t.Fatalf("main query missing narrow window: %s", mainQuery)
	}

	// 2. 未传 created_at 时：本站先查，再依据本站命中日志的 created_at 自动收窄主站查询窗口。
	localQuery, mainQuery = "", ""
	rec = httptest.NewRecorder()
	h.Trace(rec, httptest.NewRequest(http.MethodGet, "/api/trace?station=biz&request_id=req-1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if strings.Contains(localQuery, "start_timestamp=") {
		t.Fatalf("unexpected start_timestamp on local query without created_at: %s", localQuery)
	}
	if !strings.Contains(mainQuery, "start_timestamp=1786998200") || !strings.Contains(mainQuery, "end_timestamp=1787001800") {
		t.Fatalf("main query did not derive narrow window from local rows: %s", mainQuery)
	}

	// 3. 显式传入 start_timestamp/end_timestamp 优先覆盖 created_at。
	localQuery, mainQuery = "", ""
	rec = httptest.NewRecorder()
	h.Trace(rec, httptest.NewRequest(http.MethodGet, "/api/trace?station=biz&request_id=req-1&created_at=1787000000&start_timestamp=100&end_timestamp=200", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if !strings.Contains(localQuery, "start_timestamp=100") || !strings.Contains(localQuery, "end_timestamp=200") {
		t.Fatalf("explicit window did not override: %s", localQuery)
	}
}
