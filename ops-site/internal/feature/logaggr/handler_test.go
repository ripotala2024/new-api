package logaggr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

type fakeUp struct {
	gotFilter   upstream.LogFilter
	gotPage     int
	gotPageSize int
	rows        []upstream.LogRow
	total       int64
	err         error
}

func (f *fakeUp) LogList(_ context.Context, flt upstream.LogFilter, page, pageSize int) ([]upstream.LogRow, int64, error) {
	f.gotFilter, f.gotPage, f.gotPageSize = flt, page, pageSize
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.rows, f.total, nil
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
