package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 实现 upstream.Upstream，记录调用并返回预置数据。
type fakeUpstream struct {
	listRows   [][]any
	errRows    [][]any
	lastSQL    []string
	lastParams []map[string]any
	disableErr error
}

func (f *fakeUpstream) SQLExec(ctx context.Context, name string, params map[string]any) (upstream.SQLResult, error) {
	f.lastSQL = append(f.lastSQL, name)
	f.lastParams = append(f.lastParams, params)
	switch name {
	case "channels_list_all":
		return upstream.SQLResult{Columns: []string{"id", "name", "type", "status", "base_url", "models"}, Rows: f.listRows}, nil
	case "report.error_count_by_channel":
		return upstream.SQLResult{Columns: []string{"channel_id", "error_count"}, Rows: f.errRows}, nil
	}
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) DisableChannel(ctx context.Context, id int) error { return f.disableErr }
func (f *fakeUpstream) EnableChannel(ctx context.Context, id int) error  { return f.disableErr }
func (f *fakeUpstream) ChannelList(ctx context.Context) ([]upstream.ChannelRow, error) {
	return nil, nil
}

func TestListMergesErrorCount(t *testing.T) {
	fu := &fakeUpstream{
		listRows: [][]any{{1, "cn-gpt", 1, 1, "https://a", "gpt-5.5"}, {2, "cn-claude", 14, 2, "https://b", "claude"}},
		errRows:  [][]any{{1, int64(42)}},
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
