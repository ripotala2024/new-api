package report

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 实现 upstream.Upstream，记录调用并返回预置结果。
type fakeUpstream struct {
	result      upstream.SQLResult
	err         error
	lastName    []string
	lastParams  []map[string]any
	logs        []upstream.LogRow
	lastLogArgs *logListArgs
}

type logListArgs struct {
	channelID int
	startSec  int64
	limit     int
}

func (f *fakeUpstream) SQLExec(_ context.Context, name string, params map[string]any) (upstream.SQLResult, error) {
	f.lastName = append(f.lastName, name)
	f.lastParams = append(f.lastParams, params)
	if f.err != nil {
		return upstream.SQLResult{}, f.err
	}
	return f.result, nil
}
func (f *fakeUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) DisableChannel(context.Context, int) error { return nil }
func (f *fakeUpstream) EnableChannel(context.Context, int) error  { return nil }
func (f *fakeUpstream) ChannelList(context.Context) ([]upstream.ChannelRow, error) {
	return nil, nil
}

func newHandler(fu *fakeUpstream) *Handler {
	return New(func(string) upstream.Upstream { return fu }, "cn")
}

// paramOf 返回第一次调用某模板时的参数。
func paramOf(fu *fakeUpstream, name string) map[string]any {
	for i, n := range fu.lastName {
		if n == name {
			return fu.lastParams[i]
		}
	}
	return nil
}

func TestConsumeTopN(t *testing.T) {
	fu := &fakeUpstream{result: upstream.SQLResult{
		Columns: []string{"user_id", "username", "total_quota", "request_count"},
		Rows:    [][]any{{int64(1), "alice", int64(1000000), int64(5)}},
	}}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.ConsumeTopN(rec, httptest.NewRequest(http.MethodGet, "/api/consume-top-n?station=cn&n=20", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	p := paramOf(fu, "report.consume_by_user_top_n")
	if p == nil {
		t.Fatal("template report.consume_by_user_top_n not called")
	}
	if p["n"] != 20 {
		t.Errorf("n=%v, want 20", p["n"])
	}
	// cutoff_ms 历史误名，实为秒级：应接近 now-24h，且远小于毫秒级
	cut, ok := p["cutoff_ms"].(int64)
	if !ok {
		t.Fatalf("cutoff_ms type=%T, want int64", p["cutoff_ms"])
	}
	wantSec := time.Now().Add(-24 * time.Hour).Unix()
	if cut < wantSec-120 || cut > wantSec+120 {
		t.Errorf("cutoff_ms=%d not within 24h-ago seconds (~%d)", cut, wantSec)
	}
	if cut > time.Now().Unix()*100 { // 毫秒级会大两个数量级以上
		t.Errorf("cutoff_ms=%d looks like millis, must be seconds", cut)
	}

	var out struct {
		Columns []string         `json:"columns"`
		Rows    []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 1 {
		t.Fatalf("want 1 row, got %d", len(out.Rows))
	}
	if cost, _ := out.Rows[0]["cost_usd"].(float64); cost != 2.0 {
		t.Errorf("cost_usd=%v, want 2.0 (1000000/500000)", out.Rows[0]["cost_usd"])
	}
}

func TestByModel(t *testing.T) {
	fu := &fakeUpstream{result: upstream.SQLResult{
		Columns: []string{"model", "total_quota"},
		Rows:    [][]any{{"gpt-5.5", int64(500000)}},
	}}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.ByModel(rec, httptest.NewRequest(http.MethodGet, "/api/by-model?station=cn&model=%25gpt%25", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	p := paramOf(fu, "report.consume_by_model_daily")
	if p == nil {
		t.Fatal("template report.consume_by_model_daily not called")
	}
	if p["model_filter"] != "%gpt%" {
		t.Errorf("model_filter=%v, want %%gpt%%", p["model_filter"])
	}
	var out struct {
		Rows []map[string]any `json:"rows"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if cost, _ := out.Rows[0]["cost_usd"].(float64); cost != 1.0 {
		t.Errorf("cost_usd=%v, want 1.0", out.Rows[0]["cost_usd"])
	}
}

func TestByDept(t *testing.T) {
	fu := &fakeUpstream{result: upstream.SQLResult{
		Columns: []string{"dept", "total_quota"},
		Rows:    [][]any{{"研发", int64(2500000)}},
	}}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.ByDept(rec, httptest.NewRequest(http.MethodGet, "/api/by-dept?station=cn", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if paramOf(fu, "report.consume_by_dept_daily") == nil {
		t.Fatal("template report.consume_by_dept_daily not called")
	}
	var out struct {
		Rows []map[string]any `json:"rows"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if cost, _ := out.Rows[0]["cost_usd"].(float64); cost != 5.0 {
		t.Errorf("cost_usd=%v, want 5.0", out.Rows[0]["cost_usd"])
	}
}

func TestTokenDist(t *testing.T) {
	fu := &fakeUpstream{result: upstream.SQLResult{
		Columns: []string{"bucket", "cnt"},
		Rows:    [][]any{{"0-1k", int64(10)}},
	}}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.TokenDist(rec, httptest.NewRequest(http.MethodGet, "/api/token-dist?station=cn", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if paramOf(fu, "report.token_usage_distribution") == nil {
		t.Fatal("template report.token_usage_distribution not called")
	}
}

func TestErrorLogs(t *testing.T) {
	fu := &fakeUpstream{logs: []upstream.LogRow{
		{ID: 1, CreatedAt: 1700000000, ChannelID: 7, ChannelName: "cn-gpt", Username: "alice", ModelName: "gpt-5.5", Content: "boom", Other: `{"status_code":429}`},
	}}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.ErrorLogs(rec, httptest.NewRequest(http.MethodGet, "/api/errors?station=cn&n=50", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	// 走官方 ErrorLogList：type=5、channelID=0（全部）、limit=50、秒级 startSec。
	if fu.lastLogArgs == nil {
		t.Fatal("ErrorLogList not called")
	}
	if fu.lastLogArgs.limit != 50 || fu.lastLogArgs.channelID != 0 {
		t.Errorf("args=%+v, want limit=50 channelID=0", fu.lastLogArgs)
	}
	wantSec := time.Now().Add(-24 * time.Hour).Unix()
	if fu.lastLogArgs.startSec < wantSec-120 || fu.lastLogArgs.startSec > wantSec+120 {
		t.Errorf("startSec=%d not within 24h-ago seconds (~%d)", fu.lastLogArgs.startSec, wantSec)
	}
	// 错误日志透传（含 channel_name 字段与内容）
	if body := rec.Body.String(); !contains(body, "channel_name") || !contains(body, "cn-gpt") {
		t.Errorf("error logs not passed through: %s", body)
	}
}

func TestUpstreamErrorMapsTo502(t *testing.T) {
	fu := &fakeUpstream{err: &upstream.UpstreamError{Station: "cn", Code: "unauthorized", Msg: "SK 失效"}}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.ConsumeTopN(rec, httptest.NewRequest(http.MethodGet, "/api/consume-top-n?station=cn", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code=%d, want 502", rec.Code)
	}
	if !contains(rec.Body.String(), "SK 失效") {
		t.Errorf("body should surface msg: %s", rec.Body.String())
	}
}

func TestMissingTemplateMapsTo404(t *testing.T) {
	fu := &fakeUpstream{err: &upstream.UpstreamError{Station: "cn", Code: "template_missing", Msg: "no template"}}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.ByDept(rec, httptest.NewRequest(http.MethodGet, "/api/by-dept?station=cn", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code=%d, want 404", rec.Code)
	}
}

func contains(s, sub string) bool { return len(sub) == 0 || idx(s, sub) >= 0 }
func idx(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func (f *fakeUpstream) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }

func (f *fakeUpstream) ErrorLogList(_ context.Context, channelID int, startSec int64, limit int) ([]upstream.LogRow, error) {
	f.lastLogArgs = &logListArgs{channelID: channelID, startSec: startSec, limit: limit}
	if f.err != nil {
		return nil, f.err
	}
	return f.logs, nil
}

func (f *fakeUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUpstream) SetSqlExecEnabled(context.Context, bool) error { return nil }
func (f *fakeUpstream) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (f *fakeUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
