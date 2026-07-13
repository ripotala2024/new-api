package logaggr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

type fakeUp struct {
	gotFilter     upstream.LogFilter
	gotPage       int
	gotPageSize   int
	rows          []upstream.LogRow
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
func (f *fakeUp) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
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
