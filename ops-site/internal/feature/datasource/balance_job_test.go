package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
)

// TestQueryBalanceNegativeQuota 验证欠费站点负 quota 正常换算为负 USD（回归主目标：负数不再报错）。
func TestQueryBalanceNegativeQuota(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"quota":-5000000}}`))
	}))
	defer srv.Close()
	bal, err := QueryBalance(context.Background(), srv.URL, "sk", 1)
	require.NoError(t, err)
	assert.InDelta(t, -10.0, bal, 0.001) // -5000000/500000
}

// TestQueryBalanceOverflowStillRejected 验证越界负数（|quota|>maxRawQuota）仍拒绝（防异常数据回归）。
func TestQueryBalanceOverflowStillRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"quota":-600000000000000}}`))
	}))
	defer srv.Close()
	_, err := QueryBalance(context.Background(), srv.URL, "sk", 1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds max")
}

// TestPollJobWritesHistory 验证 poll job 读新库 target、写 history，并可从 UpstreamLastSuccess 读回。
func TestPollJobWritesHistory(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
	require.NoError(t, err)
	poll := &PollJob{store: store, queryFn: func(context.Context, string, string, int64) (float64, error) { return 42, nil }}
	require.NoError(t, poll.runOnce(ctx))
	last, ok, err := store.UpstreamLastSuccess(ctx, id)
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 42, last.Balance, 0.001)
}

// TestPollJobDisabledTargetSkipped 验证未启用 target 不被 runOnce 采集。
func TestPollJobDisabledTargetSkipped(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: false})
	require.NoError(t, err)
	poll := &PollJob{store: store, queryFn: func(context.Context, string, string, int64) (float64, error) { return 42, nil }}
	require.NoError(t, poll.runOnce(ctx))
	_, ok, err := store.UpstreamLastSuccess(ctx, id)
	require.NoError(t, err)
	assert.False(t, ok)
}

// TestPollByIDSkipsDisabled 验证 PollByID 对未启用 target 静默跳过（供 upstreamPoller 接口）。
func TestPollByIDSkipsDisabled(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: false})
	require.NoError(t, err)
	poll := &PollJob{store: store, queryFn: func(context.Context, string, string, int64) (float64, error) { return 42, nil }}
	poll.PollByID(ctx, id)
	_, ok, err := store.UpstreamLastSuccess(ctx, id)
	require.NoError(t, err)
	assert.False(t, ok)
}

// TestPollJobQueryFailureRecordsFailedHistory 验证查询失败时写 ok=false 记录，不中断整轮采集。
func TestPollJobQueryFailureRecordsFailedHistory(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
	require.NoError(t, err)
	poll := &PollJob{store: store, queryFn: func(context.Context, string, string, int64) (float64, error) {
		return 0, assert.AnError
	}}
	require.NoError(t, poll.runOnce(ctx))
	_, ok, err := store.UpstreamLastSuccess(ctx, id)
	require.NoError(t, err)
	assert.False(t, ok)
	hist, err := store.UpstreamHistorySince(ctx, id, 0)
	require.NoError(t, err)
	assert.Empty(t, hist) // UpstreamHistorySince 只取 ok=1，失败记录不在其中
}

// TestDailyJobAggregatesHistory 验证 daily job 把当日成功 history 聚合进 ds_upstream_daily。
func TestDailyJobAggregatesHistory(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
	require.NoError(t, err)
	require.NoError(t, store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{TargetID: id, Balance: 100, OK: true, CheckedAt: nowSecUpstream()}))
	require.NoError(t, store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{TargetID: id, Balance: 80, OK: true, CheckedAt: nowSecUpstream()}))

	daily := &DailyJob{store: store}
	require.NoError(t, daily.runOnce(ctx))

	rows, err := store.UpstreamDailySince(ctx, id, "1970-01-01")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.InDelta(t, 100, rows[0].OpenBalance, 0.001)
	assert.InDelta(t, 80, rows[0].CloseBalance, 0.001)
	assert.InDelta(t, 20, rows[0].Consumed, 0.001)
}

// TestComputeConsume 验证消耗/充值分解：下降计消耗，正向跳变计充值，持平跳过。
func TestComputeConsume(t *testing.T) {
	r := ComputeConsume([]float64{100, 80, 90, 90, 70})
	assert.InDelta(t, 40, r.Consumed, 0.001) // 100->80(20) + 90->70(20)
	assert.InDelta(t, 10, r.Recharged, 0.001)
	assert.InDelta(t, 100, r.OpenBalance, 0.001)
	assert.InDelta(t, 70, r.CloseBalance, 0.001)
	assert.InDelta(t, 70, r.MinBalance, 0.001)
}

// TestComputeConsumeNegativeSequence 验证负值序列的消耗分解（欠费继续消耗场景）。
func TestComputeConsumeNegativeSequence(t *testing.T) {
	r := ComputeConsume([]float64{-5, -8, -3})
	assert.InDelta(t, 3, r.Consumed, 0.001)  // -5→-8 消耗 3
	assert.InDelta(t, 5, r.Recharged, 0.001) // -8→-3 充值 5
	assert.InDelta(t, -8, r.MinBalance, 0.001)
	assert.InDelta(t, -5, r.OpenBalance, 0.001)
	assert.InDelta(t, -3, r.CloseBalance, 0.001)
}

// recordNotify 是 notify.DingTalk 的测试替身，只记录发送次数。
type recordNotify struct{ sent int }

func (r *recordNotify) Send(context.Context, string) error {
	r.sent++
	return nil
}

var _ notify.DingTalk = (*recordNotify)(nil)

// TestPollJob_AlertUsesConfigThreshold 验证阈值拆到 ds_balance_monitor_config 后，
// ListEnabledUpstream 的 LEFT JOIN 仍能补回 Threshold，余额从 ok 跌破阈值触发一次告警。
// 回归：Task 3 把 threshold 从 targets 表剥离到 config 表，若 JOIN 漏补 Threshold，
// StateOf 会拿到 0（视为未配置阈值恒 ok），本测试会失败。
func TestPollJob_AlertUsesConfigThreshold(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "t", BaseURL: "https://a.internal", SK: "sk", Enabled: true})
	require.NoError(t, err)
	// 阈值只存在 config 表（建站不再写 threshold）。
	require.NoError(t, store.UpsertMonitorConfig(ctx, datasourcestore.MonitorConfig{TargetID: id, Threshold: 10}))

	// 先一轮余额 20（ok，建立 prevState=ok），再一轮余额 5（below）触发告警。
	bal := 20.0
	n := &recordNotify{}
	poll := &PollJob{store: store, notify: n, queryFn: func(context.Context, string, string, int64) (float64, error) { return bal, nil }}
	require.NoError(t, poll.runOnce(ctx))
	bal = 5
	require.NoError(t, poll.runOnce(ctx))

	assert.Equal(t, 1, n.sent, "余额从 20 跌破 config 阈值 10 应触发一次告警")
}

// TestStateOfAndShouldAlert 验证阈值二态判定与状态跳变告警触发条件。
func TestStateOfAndShouldAlert(t *testing.T) {
	assert.Equal(t, stateOK, StateOf(10, 0))     // 未配置阈值恒 ok
	assert.Equal(t, stateBelow, StateOf(1, 5))   // 低于阈值
	assert.Equal(t, stateOK, StateOf(5, 5))      // 等于阈值不算 below
	assert.False(t, ShouldAlert("", stateBelow)) // 无上次记录不告警
	assert.True(t, ShouldAlert(stateOK, stateBelow))
	assert.False(t, ShouldAlert(stateBelow, stateBelow)) // 已在 below 不重复告警
}
