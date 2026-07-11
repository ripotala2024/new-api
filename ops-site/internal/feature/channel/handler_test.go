package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 实现 upstream.Upstream，记录调用并返回预置数据。
type fakeUpstream struct {
	channels    []upstream.ChannelRow
	errRows     [][]any
	lastSQL     []string
	lastParams  []map[string]any
	disableErr  error
	errCountErr error // 非 nil 时 report.error_count_by_channel 返回该错误（模拟模板缺失）
}

func (f *fakeUpstream) SQLExec(ctx context.Context, name string, params map[string]any) (upstream.SQLResult, error) {
	f.lastSQL = append(f.lastSQL, name)
	f.lastParams = append(f.lastParams, params)
	switch name {
	case "report.error_count_by_channel":
		if f.errCountErr != nil {
			return upstream.SQLResult{}, f.errCountErr
		}
		return upstream.SQLResult{Columns: []string{"channel_id", "error_count"}, Rows: f.errRows}, nil
	}
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) DisableChannel(ctx context.Context, id int) error { return f.disableErr }
func (f *fakeUpstream) EnableChannel(ctx context.Context, id int) error  { return f.disableErr }
func (f *fakeUpstream) ChannelList(ctx context.Context) ([]upstream.ChannelRow, error) {
	return f.channels, nil
}

func TestListMergesErrorCount(t *testing.T) {
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{
			{ID: 1, Name: "cn-gpt", Type: 1, Status: 1, BaseURL: "https://a", Models: "gpt-5.5"},
			{ID: 2, Name: "cn-claude", Type: 14, Status: 2, BaseURL: "https://b", Models: "claude"},
		},
		errRows: [][]any{{1, int64(42)}},
	}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=cn&window=3h", nil)
	rec := httptest.NewRecorder()
	h.List(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body.String())
	}
	var views []ChannelView
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("want 2 views, got %d", len(views))
	}
	if views[0].ErrorCount != 42 {
		t.Errorf("channel 1 error_count = %d, want 42", views[0].ErrorCount)
	}
	if views[1].Status != "manually_disabled" {
		t.Errorf("channel 2 status = %q, want manually_disabled", views[1].Status)
	}
	// 验证错误数模板入参用秒级 from_sec
	var p map[string]any
	for i, n := range fu.lastSQL {
		if n == "report.error_count_by_channel" {
			p = fu.lastParams[i]
		}
	}
	if p == nil {
		t.Fatal("error_count_by_channel not called")
	}
	if _, ok := p["from_sec"]; !ok {
		t.Errorf("expected from_sec param, got %v", p)
	}
}

// TestListDegradesWhenErrorCountFails 验证：错误数模板缺失/失败时，
// 渠道列表仍正常返回（ErrorCount 归零），并通过 X-Ops-Degraded 头标记降级。
func TestListDegradesWhenErrorCountFails(t *testing.T) {
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{
			{ID: 1, Name: "cn-gpt", Type: 1, Status: 1, BaseURL: "https://a", Models: "gpt-5.5"},
			{ID: 2, Name: "cn-claude", Type: 14, Status: 2, BaseURL: "https://b", Models: "claude"},
		},
		errCountErr: &upstream.UpstreamError{
			Station: "local", Code: "template_missing", Msg: "template not found: report.error_count_by_channel",
		},
	}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=local&window=3h", nil)
	rec := httptest.NewRecorder()
	h.List(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("辅助模板缺失不该让整页失败：code = %d, body = %s", rec.Code, rec.Body.String())
	}
	var views []ChannelView
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("want 2 views（列表应正常返回）, got %d", len(views))
	}
	if views[0].ErrorCount != 0 || views[1].ErrorCount != 0 {
		t.Errorf("降级时 ErrorCount 应为 0, got %d/%d", views[0].ErrorCount, views[1].ErrorCount)
	}
	if got := rec.Header().Get("X-Ops-Degraded"); got != "error_count" {
		t.Errorf("X-Ops-Degraded = %q, want error_count", got)
	}
}

func TestDisableEnableChannel(t *testing.T) {
	fu := &fakeUpstream{}
	h := New(func(string) upstream.Upstream { return fu })

	// 禁用
	req := httptest.NewRequest(http.MethodPost, "/f/channel/api/disable?station=cn", strings.NewReader(`{"id":7}`))
	rec := httptest.NewRecorder()
	h.Disable(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable code = %d, body=%s", rec.Code, rec.Body.String())
	}

	// 恢复（= 人工降级恢复入口）
	req2 := httptest.NewRequest(http.MethodPost, "/f/channel/api/enable?station=cn", strings.NewReader(`{"id":7}`))
	rec2 := httptest.NewRecorder()
	h.Enable(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("enable code = %d", rec2.Code)
	}
}

func TestDisableUpstreamErrorPropagates(t *testing.T) {
	fu := &fakeUpstream{disableErr: &upstream.UpstreamError{Station: "cn", Code: "401", Msg: "SK 失效"}}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodPost, "/f/channel/api/disable?station=cn", strings.NewReader(`{"id":7}`))
	rec := httptest.NewRecorder()
	h.Disable(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("code = %d, want 502", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "SK 失效") {
		t.Errorf("body should surface upstream msg, got %s", rec.Body.String())
	}
}

func (f *fakeUpstream) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }

func (f *fakeUpstream) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}
