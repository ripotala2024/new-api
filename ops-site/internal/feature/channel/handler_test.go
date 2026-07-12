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
	channels   []upstream.ChannelRow
	errLogs    []upstream.LogRow // ErrorLogList 返回的错误日志（后端按 channel_id 计数）
	disableErr error
	errLogErr  error // 非 nil 时 ErrorLogList 返回该错误（模拟 sql-exec 禁用/上游失败）
	// 记录 ErrorLogList 最近一次入参，供断言窗口/上限。
	logChannelID int
	logStartSec  int64
	logLimit     int
}

func (f *fakeUpstream) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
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
func (f *fakeUpstream) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }
func (f *fakeUpstream) ErrorLogList(_ context.Context, channelID int, startSec int64, limit int) ([]upstream.LogRow, error) {
	f.logChannelID, f.logStartSec, f.logLimit = channelID, startSec, limit
	if f.errLogErr != nil {
		return nil, f.errLogErr
	}
	return f.errLogs, nil
}

// TestListAggregatesErrorCountFromLogs 验证错误数走官方 GET /api/log/?type=5
// （ErrorLogList），后端按 channel_id 计数：channel 1 有 3 条错误、channel 2 有 1 条。
func TestListAggregatesErrorCountFromLogs(t *testing.T) {
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{
			{ID: 1, Name: "cn-gpt", Type: 1, Status: 1, BaseURL: "https://a", Models: "gpt-5.5"},
			{ID: 2, Name: "cn-claude", Type: 14, Status: 2, BaseURL: "https://b", Models: "claude"},
		},
		errLogs: []upstream.LogRow{
			{ID: 1, ChannelID: 1}, {ID: 2, ChannelID: 1}, {ID: 3, ChannelID: 1},
			{ID: 4, ChannelID: 2},
		},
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
	if views[0].ErrorCount != 3 {
		t.Errorf("channel 1 error_count = %d, want 3", views[0].ErrorCount)
	}
	if views[1].ErrorCount != 1 {
		t.Errorf("channel 2 error_count = %d, want 1", views[1].ErrorCount)
	}
	if views[1].Status != "manually_disabled" {
		t.Errorf("channel 2 status = %q, want manually_disabled", views[1].Status)
	}
	// 错误日志拉取应 channelID=0（全站）、秒级 startSec>0、limit=errLogLimit。
	if fu.logChannelID != 0 {
		t.Errorf("ErrorLogList channelID = %d, want 0（全站）", fu.logChannelID)
	}
	if fu.logStartSec <= 0 {
		t.Errorf("ErrorLogList startSec = %d, want 秒级正值", fu.logStartSec)
	}
	if fu.logLimit != errLogLimit {
		t.Errorf("ErrorLogList limit = %d, want %d", fu.logLimit, errLogLimit)
	}
}

// TestListDegradesWhenErrorLogFails 验证：错误日志拉取失败（如 SK 失效/上游超时）时，
// 渠道列表仍正常返回（ErrorCount 归零），并通过 X-Ops-Degraded 头标记降级。
func TestListDegradesWhenErrorLogFails(t *testing.T) {
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{
			{ID: 1, Name: "cn-gpt", Type: 1, Status: 1, BaseURL: "https://a", Models: "gpt-5.5"},
			{ID: 2, Name: "cn-claude", Type: 14, Status: 2, BaseURL: "https://b", Models: "claude"},
		},
		errLogErr: &upstream.UpstreamError{
			Station: "local", Code: "401", Msg: "SK 失效",
		},
	}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=local&window=3h", nil)
	rec := httptest.NewRecorder()
	h.List(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("辅助错误数拉取失败不该让整页失败：code = %d, body = %s", rec.Code, rec.Body.String())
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

func (f *fakeUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUpstream) SetSqlExecEnabled(context.Context, bool) error { return nil }
func (f *fakeUpstream) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (f *fakeUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
