package logdegrade

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 返回预置错误日志行，记录 DisableChannel 调用。
type fakeUpstream struct {
	logs       []upstream.LogRow
	sqlErr     error
	mu         sync.Mutex
	disabled   []int
	disableErr error
}

func (f *fakeUpstream) SQLExec(_ context.Context, _ string, _ map[string]any) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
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
func (f *fakeUpstream) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }
func (f *fakeUpstream) ErrorLogList(_ context.Context, _ int, _ int64, _ int) ([]upstream.LogRow, error) {
	if f.sqlErr != nil {
		return nil, f.sqlErr
	}
	return f.logs, nil
}
func (f *fakeUpstream) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return upstream.CurrencyConfig{}, nil
}
func (f *fakeUpstream) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) TokenGetByID(context.Context, int64) (upstream.TokenRow, error) {
	return upstream.TokenRow{}, nil
}
func (f *fakeUpstream) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error {
	return nil
}
func (f *fakeUpstream) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (f *fakeUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUpstream) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeUpstream) SetSqlExecWhitelist(context.Context, string) error { return nil }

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

// logRow 构造一行 upstream.LogRow（字段名与 FetchErrorLogs 解析一致）。
func logRow(id, createdAt, channelID int64, model, content, other string) upstream.LogRow {
	return upstream.LogRow{
		ID: id, CreatedAt: createdAt, ChannelID: channelID,
		ModelName: model, Content: content, Other: other,
	}
}

func TestDegradeJob_WindowFailDisablesAndAlerts(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	// 规则：渠道 42，10min 窗口内失败 >=3 → 禁用
	rid, _ := s.CreateRule(ctx, Rule{Name: "win", Type: TypeWindowFailCount, ChannelID: 42, WindowSec: 600, WindowCount: 3, Action: ActionDisable, Enabled: true})

	up := &fakeUpstream{logs: []upstream.LogRow{
		logRow(1, 9000, 42, "gpt-4", "err", ""),
		logRow(2, 9100, 42, "gpt-4", "err", ""),
		logRow(3, 9200, 42, "gpt-4", "err", ""),
	}}
	spy := &spyNotify{}
	job := &DegradeJob{store: s, upFactory: func(string) upstream.Upstream { return up },
		notify: spy, now: func() int64 { return 9300 }, cooldownSec: 1800}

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
	up := &fakeUpstream{logs: []upstream.LogRow{
		logRow(1, 9000, 42, "m", "e", ""),
		logRow(2, 9100, 42, "m", "e", ""),
	}}
	job := &DegradeJob{store: s, upFactory: func(string) upstream.Upstream { return up },
		notify: &spyNotify{}, now: func() int64 { return 9300 }}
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
	up := &fakeUpstream{logs: []upstream.LogRow{
		logRow(1, 9000, 42, "m", "e", ""),
		logRow(2, 9100, 42, "m", "e", ""),
		logRow(3, 9150, 7, "m", "e", ""),
	}}
	spy := &spyNotify{}
	job := &DegradeJob{store: s, upFactory: func(string) upstream.Upstream { return up },
		notify: spy, now: func() int64 { return 9300 }}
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
	job := &DegradeJob{store: s, upFactory: func(string) upstream.Upstream { return up },
		notify: &spyNotify{}, now: func() int64 { return 9300 }}
	// 拉日志失败不应 panic / 不返回错误（故障隔离），仅跳过
	if err := job.runOnce(ctx); err != nil {
		t.Fatalf("fetch error should be isolated, got %v", err)
	}
}

func TestFetchErrorLogsParsesStatusCode(t *testing.T) {
	up := &fakeUpstream{
		logs: []upstream.LogRow{
			logRow(1, 1000, 42, "gpt-4", "rate limit", `{"status_code":429}`),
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
		logs: []upstream.LogRow{
			logRow(1, 900, 42, "m", "rate", `{"status_code":429}`),
			logRow(2, 950, 42, "m", "rate", `{"status_code":429}`),
			logRow(3, 960, 42, "m", "x", `{"status_code":503}`), // 不匹配码
		},
	}
	spy := &spyNotify{}
	job := &DegradeJob{store: s, upFactory: func(string) upstream.Upstream { return up },
		notify: spy, now: func() int64 { return 1000 }}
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

// fakeUp 是 failure_rate / recover 集成测试用的最小上游 fake：
// 只实现 LogStat/ChannelList/DisableChannel/EnableChannel 的真实行为，其余方法返回零值。
type fakeUp struct {
	stat     upstream.LogStatData
	channels []upstream.ChannelRow
	disabled []int
	enabled  []int
	statByCh map[int]upstream.LogStatData // 按渠道返回不同 stat（恢复测试用）
}

func (f *fakeUp) LogStat(_ context.Context, flt upstream.LogFilter) (upstream.LogStatData, error) {
	if f.statByCh != nil && flt.ChannelID > 0 {
		if st, ok := f.statByCh[flt.ChannelID]; ok {
			return st, nil
		}
	}
	return f.stat, nil
}
func (f *fakeUp) ChannelList(context.Context) ([]upstream.ChannelRow, error) { return f.channels, nil }
func (f *fakeUp) DisableChannel(_ context.Context, id int) error {
	f.disabled = append(f.disabled, id)
	return nil
}
func (f *fakeUp) EnableChannel(_ context.Context, id int) error {
	f.enabled = append(f.enabled, id)
	return nil
}
func (f *fakeUp) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }
func (f *fakeUp) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}
func (f *fakeUp) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return upstream.CurrencyConfig{}, nil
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
func (f *fakeUp) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error { return nil }
func (f *fakeUp) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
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

// testRegistry 构造单站点注册表，供 failure_rate/recover 集成测试用。
func testRegistry(id string) *station.Registry {
	return station.New([]station.Station{{ID: id, Name: id}}, id)
}

func TestRunOnce_FailureRate_DisablesWhitelistedChannel(t *testing.T) {
	db := newLogdegradeTestDB(t)
	s := NewStore(db)
	ctx := context.Background()
	_, err := s.CreateRule(ctx, Rule{Name: "FR", Type: TypeFailureRate, WindowSec: 300,
		MinSamples: 20, FailRateBp: 3000, ChannelIDs: "12", StationID: "cn",
		Action: ActionDisable, Enabled: true})
	require.NoError(t, err)

	up := &fakeUp{stat: upstream.LogStatData{Total: 100, FailedCount: 40}}
	j := &DegradeJob{store: s, stations: testRegistry("cn"),
		upFactory: func(string) upstream.Upstream { return up },
		now:       func() int64 { return 1000 }}

	require.NoError(t, j.runOnce(ctx))
	assert.Equal(t, []int{12}, up.disabled) // 只禁白名单渠道 12

	// 写了 degrade_state
	states, _ := s.ListStates(ctx)
	require.Len(t, states, 1)
	assert.Equal(t, int64(12), states[0].ChannelID)
}

func TestRunOnce_Recover_AfterHealthyWindows(t *testing.T) {
	db := newLogdegradeTestDB(t)
	s := NewStore(db)
	ctx := context.Background()
	id, err := s.CreateRule(ctx, Rule{Name: "FR", Type: TypeFailureRate, WindowSec: 300,
		MinSamples: 20, FailRateBp: 3000, ChannelIDs: "12", StationID: "cn",
		Action: ActionDisable, Enabled: true, RecoverEnabled: true, RecoverWindows: 2})
	require.NoError(t, err)
	// 预置一条降级状态
	require.NoError(t, s.UpsertState(ctx, DegradeState{RuleID: id, StationID: "cn", ChannelID: 12,
		State: "degraded", HealthyWindows: 0, DegradedAt: 500, UpdatedAt: 500}))

	// 健康 stat（失败率 5% < 30%）
	up := &fakeUp{stat: upstream.LogStatData{Total: 100, FailedCount: 5}}
	j := &DegradeJob{store: s, stations: testRegistry("cn"),
		upFactory: func(string) upstream.Upstream { return up }, now: func() int64 { return 1000 }}

	// 第 1 轮：healthy_windows 1，未达 2，不恢复
	require.NoError(t, j.runOnce(ctx))
	assert.Empty(t, up.enabled)
	states, _ := s.ListStates(ctx)
	require.Len(t, states, 1)
	assert.Equal(t, 1, states[0].HealthyWindows)

	// 第 2 轮：达到 2，恢复
	require.NoError(t, j.runOnce(ctx))
	assert.Equal(t, []int{12}, up.enabled)
	states, _ = s.ListStates(ctx)
	assert.Empty(t, states) // 状态行已删
}
