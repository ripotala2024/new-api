package logdegrade

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 返回预置错误日志行，记录 DisableChannel 调用。
type fakeUpstream struct {
	cols       []string
	rows       [][]any
	sqlErr     error
	mu         sync.Mutex
	disabled   []int
	disableErr error
}

func (f *fakeUpstream) SQLExec(_ context.Context, _ string, _ map[string]any) (upstream.SQLResult, error) {
	if f.sqlErr != nil {
		return upstream.SQLResult{}, f.sqlErr
	}
	return upstream.SQLResult{Columns: f.cols, Rows: f.rows}, nil
}
func (f *fakeUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) DisableChannel(_ context.Context, id int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disabled = append(f.disabled, id)
	return f.disableErr
}
func (f *fakeUpstream) EnableChannel(_ context.Context, _ int) error { return nil }
func (f *fakeUpstream) ChannelList(_ context.Context) ([]upstream.ChannelRow, error) {
	return nil, nil
}

type spyNotify struct {
	mu    sync.Mutex
	count int
	last  string
}

func (s *spyNotify) Send(_ context.Context, md string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count++
	s.last = md
	return nil
}

// errLogRows 构造 error_logs_recent 风格的行（列名须与 fetch 解析一致）。
func errLogRows(rows [][]any) ([]string, [][]any) {
	return []string{"id", "created_at", "user_id", "username", "channel_id", "channel_name", "model_name", "content"}, rows
}

func TestDegradeJob_WindowFailDisablesAndAlerts(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	// 规则：渠道 42，10min 窗口内失败 >=3 → 禁用
	rid, _ := s.CreateRule(ctx, Rule{Name: "win", Type: TypeWindowFailCount, ChannelID: 42, WindowSec: 600, WindowCount: 3, Action: ActionDisable, Enabled: true})

	cols, rows := errLogRows([][]any{
		{int64(1), int64(9000), int64(0), "u", int64(42), "ch", "gpt-4", "err"},
		{int64(2), int64(9100), int64(0), "u", int64(42), "ch", "gpt-4", "err"},
		{int64(3), int64(9200), int64(0), "u", int64(42), "ch", "gpt-4", "err"},
	})
	up := &fakeUpstream{cols: cols, rows: rows}
	spy := &spyNotify{}
	job := &DegradeJob{store: s, up: up, notify: spy, now: func() int64 { return 9300 }, cooldownSec: 1800}

	if err := job.runOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(up.disabled) != 1 || up.disabled[0] != 42 {
		t.Fatalf("want channel 42 disabled, got %+v", up.disabled)
	}
	if spy.count != 1 {
		t.Fatalf("want 1 alert, got %d", spy.count)
	}
	events, _ := s.ListEvents(ctx, 10)
	if len(events) != 1 || events[0].ChannelID != 42 || events[0].Action != ActionDisable {
		t.Fatalf("want 1 disable event, got %+v", events)
	}

	// 第二轮：冷却期内不重复处置
	if err := job.runOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(up.disabled) != 1 {
		t.Fatalf("cooldown should prevent re-disable, got %+v", up.disabled)
	}
	_ = rid
}

func TestDegradeJob_BelowThresholdNoHit(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	_, _ = s.CreateRule(ctx, Rule{Name: "win", Type: TypeWindowFailCount, ChannelID: 42, WindowSec: 600, WindowCount: 5, Action: ActionDisable, Enabled: true})
	cols, rows := errLogRows([][]any{
		{int64(1), int64(9000), int64(0), "u", int64(42), "ch", "m", "e"},
		{int64(2), int64(9100), int64(0), "u", int64(42), "ch", "m", "e"},
	})
	up := &fakeUpstream{cols: cols, rows: rows}
	job := &DegradeJob{store: s, up: up, notify: &spyNotify{}, now: func() int64 { return 9300 }}
	if err := job.runOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(up.disabled) != 0 {
		t.Fatalf("want no disable, got %+v", up.disabled)
	}
}

func TestDegradeJob_AlertActionNoDisable(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	_, _ = s.CreateRule(ctx, Rule{Name: "alertonly", Type: TypeWindowFailCount, ChannelID: 0, WindowSec: 600, WindowCount: 2, Action: ActionAlert, Enabled: true})
	// channel_id=0 规则，日志含两个渠道
	cols, rows := errLogRows([][]any{
		{int64(1), int64(9000), int64(0), "u", int64(42), "ch", "m", "e"},
		{int64(2), int64(9100), int64(0), "u", int64(42), "ch", "m", "e"},
		{int64(3), int64(9150), int64(0), "u", int64(7), "ch", "m", "e"},
	})
	up := &fakeUpstream{cols: cols, rows: rows}
	spy := &spyNotify{}
	job := &DegradeJob{store: s, up: up, notify: spy, now: func() int64 { return 9300 }}
	if err := job.runOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// 渠道42 有2条失败命中告警；渠道7 仅1条不命中
	if len(up.disabled) != 0 {
		t.Fatalf("alert action must not disable, got %+v", up.disabled)
	}
	if spy.count != 1 {
		t.Fatalf("want 1 alert for channel 42, got %d", spy.count)
	}
}

func TestDegradeJob_FetchErrorIsolated(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	_, _ = s.CreateRule(ctx, Rule{Name: "win", Type: TypeWindowFailCount, ChannelID: 42, WindowSec: 600, WindowCount: 1, Action: ActionDisable, Enabled: true})
	up := &fakeUpstream{sqlErr: errors.New("upstream down")}
	job := &DegradeJob{store: s, up: up, notify: &spyNotify{}, now: func() int64 { return 9300 }}
	// 拉日志失败不应 panic / 不返回错误（故障隔离），仅跳过
	if err := job.runOnce(ctx); err != nil {
		t.Fatalf("fetch error should be isolated, got %v", err)
	}
}

func TestFetchErrorLogsParsesStatusCode(t *testing.T) {
	up := &fakeUpstream{
		cols: []string{"id", "created_at", "channel_id", "model_name", "content", "other"},
		rows: [][]any{
			{int64(1), int64(1000), int64(42), "gpt-4", "rate limit", `{"status_code":429}`},
		},
	}
	logs, err := FetchErrorLogs(context.Background(), up, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if logs[0].StatusCode != 429 || logs[0].Content != "rate limit" {
		t.Fatalf("解析错误: %+v", logs[0])
	}
}

func TestRunOnceCodeRegexWindowDisables(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	_, _ = s.CreateRule(ctx, Rule{Name: "429", Type: TypeCodeRegexWindow,
		StatusCodes: "429", WindowSec: 300, WindowCount: 2, Action: ActionDisableNotify, Enabled: true})
	up := &fakeUpstream{
		cols: []string{"id", "created_at", "channel_id", "model_name", "content", "other"},
		rows: [][]any{
			{int64(1), int64(900), int64(42), "m", "rate", `{"status_code":429}`},
			{int64(2), int64(950), int64(42), "m", "rate", `{"status_code":429}`},
			{int64(3), int64(960), int64(42), "m", "x", `{"status_code":503}`}, // 不匹配码
		},
	}
	spy := &spyNotify{}
	job := &DegradeJob{store: s, up: up, notify: spy, now: func() int64 { return 1000 }}
	if err := job.runOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(up.disabled) != 1 || up.disabled[0] != 42 {
		t.Fatalf("应禁用渠道 42, 得 %+v", up.disabled)
	}
	if spy.count != 1 {
		t.Fatalf("disable_notify 应发通知 1 次, 得 %d", spy.count)
	}
	events, _ := s.ListEvents(ctx, 10)
	if len(events) != 1 || events[0].ActualValue != 2 {
		t.Fatalf("应写 1 条命中事件(累计2): %+v", events)
	}
}
