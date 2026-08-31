package datasource

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
)

// newTestDB 创建内存 SQLite 测试数据库并应用 migrations。
func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, datasourcestore.ApplyMigrations(db))
	return db
}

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

// pollAt 构造注入假时钟与 gate 的 PollJob；clock/bal 指针值可改，模拟时间推进与余额变化。
func pollAt(t *testing.T, store *datasourcestore.Store, n notify.DingTalk, bal *float64, clock *int64) *PollJob {
	t.Helper()
	g := newAlertGate(store, nil)
	g.now = func() int64 { return *clock }
	return &PollJob{store: store, notify: n, gate: g,
		now:     func() int64 { return *clock },
		queryFn: func(context.Context, string, string, int64) (float64, error) { return *bal, nil }}
}

// TestPollTargetBalanceThrottle 验证 below 持续期只发 3 条（立即/+5m/+30m），恢复 ok 再跌破重新三报。
// 用隔离内存库：本测试创建 enabled+threshold 站点，入共享库会污染其它测试的 runOnce 遍历。
func TestPollTargetBalanceThrottle(t *testing.T) {
	store := newIsolatedDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
	require.NoError(t, err)
	require.NoError(t, store.UpsertMonitorConfig(ctx, datasourcestore.MonitorConfig{TargetID: id, Threshold: 10}))

	bal := -3.0 // 首采即欠费（负余额入库 + below）
	clock := int64(10000)
	n := &recordNotify{}
	poll := pollAt(t, store, n, &bal, &clock)

	// 模拟 5 分钟轮询 10 轮 = 50 分钟：t0 首报、t0+5m 第 2 报、t0+35m 第 3 报
	for i := 0; i < 10; i++ {
		require.NoError(t, poll.runOnce(ctx))
		clock += 300
	}
	assert.Equal(t, 3, n.sent, "below 持续 10 轮只发 3 条：t0 / t0+5m / t0+35m")

	// 恢复 ok 一轮（Resolve），再跌破 → 重新首报
	bal = 100
	require.NoError(t, poll.runOnce(ctx))
	clock += 300
	bal = -1
	require.NoError(t, poll.runOnce(ctx))
	assert.Equal(t, 4, n.sent, "恢复后再跌破重新首报")
}

// TestPollTargetQueryFailedThrottleAndResolve 验证失败告警收敛 + 采集恢复后 Resolve 重置。
func TestPollTargetQueryFailedThrottleAndResolve(t *testing.T) {
	store := newIsolatedDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
	require.NoError(t, err)
	// 先造一条成功记录（现状语义：从未成功过的新站点不发失败告警）
	require.NoError(t, store.InsertUpstreamHistory(ctx, datasourcestore.UpstreamHistory{TargetID: id, Balance: 50, OK: true, CheckedAt: 9000}))

	clock := int64(10000)
	n := &recordNotify{}
	failing := true
	g := newAlertGate(store, nil)
	g.now = func() int64 { return clock }
	poll := &PollJob{store: store, notify: n, gate: g,
		now: func() int64 { return clock },
		queryFn: func(context.Context, string, string, int64) (float64, error) {
			if failing {
				return 0, assert.AnError
			}
			return 50, nil
		}}

	for i := 0; i < 10; i++ { // 失败 10 轮
		require.NoError(t, poll.runOnce(ctx))
		clock += 300
	}
	assert.Equal(t, 3, n.sent, "失败告警从无限发变为最多 3 条")

	failing = false // 恢复成功 → Resolve
	require.NoError(t, poll.runOnce(ctx))
	clock += 300
	failing = true // 再失败 → 重新首报
	require.NoError(t, poll.runOnce(ctx))
	assert.Equal(t, 4, n.sent)
}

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

// TestStateOf 验证阈值二态判定（边沿告警去重已由 alertGate 的"无记录=首报"承担）。
func TestStateOf(t *testing.T) {
	assert.Equal(t, stateOK, StateOf(10, 0))    // 未配置阈值恒 ok
	assert.Equal(t, stateBelow, StateOf(1, 5))  // 低于阈值
	assert.Equal(t, stateOK, StateOf(5, 5))     // 等于阈值不算 below
	assert.Equal(t, stateBelow, StateOf(-3, 5)) // 负余额（欠费）必然 below
	assert.Equal(t, stateOK, StateOf(-3, 0))    // 阈值未配置时负余额也不告警（0=不告警语义）
}

func TestQueryBalanceWithRetry_RPAFailsAfter3Attempts(t *testing.T) {
	callCount := 0
	mockRPA := func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error) {
		callCount++
		return RPASnapshot{}, fmt.Errorf("network timeout")
	}

	job := &PollJob{
		rpaFn:     mockRPA,
		rpaCDPURL: "http://localhost:9222",
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	target := datasourcestore.UpstreamTarget{
		ID:       1,
		Name:     "test-rpa",
		SiteType: "rpa",
		BaseURL:  "https://example.com/balance",
		SK:       "adapter-a",
	}

	_, err := job.queryBalanceWithRetry(context.Background(), target, 3)

	require.Error(t, err)
	require.Contains(t, err.Error(), "network timeout")
	require.Equal(t, 3, callCount, "应该尝试 3 次（首次 + 2 次重试）")
}

func TestQueryBalanceWithRetry_RPASucceedsOnSecondAttempt(t *testing.T) {
	callCount := 0
	mockRPA := func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error) {
		callCount++
		if callCount < 2 {
			return RPASnapshot{}, fmt.Errorf("temporary network error")
		}
		return RPASnapshot{Balance: 123.45}, nil
	}

	job := &PollJob{
		rpaFn:     mockRPA,
		rpaCDPURL: "http://localhost:9222",
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	target := datasourcestore.UpstreamTarget{
		ID:       1,
		Name:     "test-rpa",
		SiteType: "rpa",
		BaseURL:  "https://example.com/balance",
		SK:       "adapter-a",
	}

	snap, err := job.queryBalanceWithRetry(context.Background(), target, 3)

	require.NoError(t, err)
	require.Equal(t, 123.45, snap.Balance)
	require.Equal(t, 2, callCount, "应该在第 2 次尝试成功")
}

func TestPollTarget_RPARetriesOnFailure(t *testing.T) {
	db := newTestDB(t)
	store, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)

	// 创建 RPA 类型 target
	id, err := store.CreateUpstream(context.Background(), datasourcestore.UpstreamTarget{
		Name:     "retry-test-rpa",
		BaseURL:  "https://example.com/balance",
		SK:       "adapter-a",
		SiteType: "rpa",
		Enabled:  true,
	})
	require.NoError(t, err)

	callCount := 0
	mockRPA := func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error) {
		callCount++
		if callCount < 3 {
			return RPASnapshot{}, fmt.Errorf("network flaky")
		}
		return RPASnapshot{Balance: 99.99}, nil
	}

	job := &PollJob{
		store:     store,
		rpaFn:     mockRPA,
		rpaCDPURL: "http://localhost:9222",
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:       func() int64 { return 1000000000 },
	}

	target, _ := store.GetUpstream(context.Background(), id)
	job.pollTarget(context.Background(), target)

	// 验证第 3 次成功，history 记录了成功余额
	hist, _ := store.UpstreamHistorySince(context.Background(), id, 0)
	require.Len(t, hist, 1)
	require.True(t, hist[0].OK)
	require.Equal(t, 99.99, hist[0].Balance)
	require.Equal(t, 3, callCount, "应该重试到第 3 次成功")
}

func TestQueryBalanceWithRetry_NonRPANoRetry(t *testing.T) {
	callCount := 0
	mockQuery := func(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
		callCount++
		return 0, fmt.Errorf("api error")
	}

	job := &PollJob{
		queryFn: mockQuery,
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	target := datasourcestore.UpstreamTarget{
		ID:       1,
		Name:     "test-http",
		SiteType: "http", // 非 RPA 类型
		BaseURL:  "https://api.example.com",
		SK:       "sk-123",
		UserID:   456,
	}

	_, err := job.queryBalanceWithRetry(context.Background(), target, 3)

	require.Error(t, err)
	require.Contains(t, err.Error(), "api error")
	require.Equal(t, 1, callCount, "非 RPA 类型首次失败即返回，不重试")
}

// TestQueryBalanceKimi_Success 验证 Kimi API 成功查询（返回 RMB 原值）。
func TestQueryBalanceKimi_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/users/me/balance", r.URL.Path)
		auth := r.Header.Get("Authorization")
		require.Equal(t, "Bearer test-kimi-key", auth)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"status":true,"data":{"available_balance":360.5,"voucher_balance":100.0,"cash_balance":260.5}}`))
	}))
	defer srv.Close()

	// 临时替换 kimiBalanceEndpoint 为测试服务器
	oldEndpoint := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL + "/v1/users/me/balance"
	defer func() { kimiBalanceEndpoint = oldEndpoint }()

	ctx := context.Background()
	balance, err := QueryBalanceKimi(ctx, "ignored-base-url", "test-kimi-key", 0)

	require.NoError(t, err)
	assert.InDelta(t, 360.5, balance, 0.01) // 返回 RMB 原值，不转换
}

// TestQueryBalanceKimi_AuthFailed 验证认证失败（401）正确报错。
func TestQueryBalanceKimi_AuthFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Invalid API key","type":"invalid_request_error"}}`))
	}))
	defer srv.Close()

	oldEndpoint := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL + "/v1/users/me/balance"
	defer func() { kimiBalanceEndpoint = oldEndpoint }()

	ctx := context.Background()
	_, err := QueryBalanceKimi(ctx, "", "invalid-key", 0)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "auth failed")
}

// TestQueryBalanceKimi_InvalidResponse 验证业务错误（code ≠ 0）正确报错。
func TestQueryBalanceKimi_InvalidResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":1001,"status":false,"data":{}}`))
	}))
	defer srv.Close()

	oldEndpoint := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL + "/v1/users/me/balance"
	defer func() { kimiBalanceEndpoint = oldEndpoint }()

	ctx := context.Background()
	_, err := QueryBalanceKimi(ctx, "", "test-key", 0)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "code=1001")
}

// TestQueryBalanceKimi_ExceedsMaxBalance 验证余额超限拒绝（防异常数据）。
func TestQueryBalanceKimi_ExceedsMaxBalance(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"status":true,"data":{"available_balance":20000000.0}}`))
	}))
	defer srv.Close()

	oldEndpoint := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL + "/v1/users/me/balance"
	defer func() { kimiBalanceEndpoint = oldEndpoint }()

	ctx := context.Background()
	_, err := QueryBalanceKimi(ctx, "", "test-key", 0)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds max")
}

// TestPollJob_QueryBalanceRoutesKimi 验证 queryBalance 按 site_type=kimi 路由到 QueryBalanceKimi，
// 不落到默认 queryFn（默认 queryFn 被打桩为报错，被调用即测试失败）。
func TestPollJob_QueryBalanceRoutesKimi(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer test-kimi-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"status":true,"data":{"available_balance":520.88}}`))
	}))
	defer srv.Close()

	oldEndpoint := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL + "/v1/users/me/balance"
	defer func() { kimiBalanceEndpoint = oldEndpoint }()

	job := &PollJob{
		queryFn: func(context.Context, string, string, int64) (float64, error) {
			return 0, fmt.Errorf("default queryFn must not be called for kimi")
		},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	target := datasourcestore.UpstreamTarget{
		ID:       1,
		Name:     "kimi-test",
		SiteType: "kimi",
		BaseURL:  "https://platform.kimi.com", // 被忽略，实际用官方 endpoint
		SK:       "test-kimi-key",
	}

	snap, err := job.queryBalance(context.Background(), target)

	require.NoError(t, err)
	assert.InDelta(t, 520.88, snap.Balance, 0.01)
}

// TestPollJob_KimiFailureWritesFailedHistory 验证 kimi 查询失败时 pollTarget 落 ok=false 历史，
// 与其他站点类型的故障隔离行为一致。
func TestPollJob_KimiFailureWritesFailedHistory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	oldEndpoint := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL + "/v1/users/me/balance"
	defer func() { kimiBalanceEndpoint = oldEndpoint }()

	db, err := sql.Open("sqlite", "file:kimi_fail_test?mode=memory&cache=shared")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, datasourcestore.ApplyMigrations(db))
	store, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)

	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "kimi-bad", SiteType: "kimi", BaseURL: "https://platform.kimi.com", SK: "bad-key", Enabled: true,
	})
	require.NoError(t, err)

	job := &PollJob{
		store:  store,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	require.NoError(t, job.runOnce(ctx))

	_, ok, err := store.UpstreamLastSuccess(ctx, id)
	require.NoError(t, err)
	assert.False(t, ok, "认证失败不应产生成功记录")

	// UpstreamHistorySince 只返回 ok=1 的点，失败记录直接查库断言。
	var okFlag int
	var errMsg string
	require.NoError(t, db.QueryRow(
		`SELECT ok, err_msg FROM ds_upstream_history WHERE target_id = ?`, id,
	).Scan(&okFlag, &errMsg))
	assert.Equal(t, 0, okFlag)
	assert.Contains(t, errMsg, "auth failed")
}

// TestQueryBalanceSub2API 覆盖 sub2api /v1/usage 的响应解析契约。
// 响应样例取自 onebool.com 实测（balance/remaining 同值、unit=USD、usage.* 为本 Key 维度）。
func TestQueryBalanceSub2API(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantBal float64
		wantErr string
	}{
		{
			name:   "钱包模式取 balance",
			status: http.StatusOK,
			// usage.total.actual_cost 是本 Key 维度的消耗，必须不影响余额取值。
			body: `{"balance":411.18284165,"remaining":411.18284165,"unit":"USD","mode":"unrestricted",
			        "isValid":true,"planName":"钱包余额","daily_usage":[],
			        "usage":{"today":{"actual_cost":0},"total":{"actual_cost":0.06,"requests":1}}}`,
			wantBal: 411.18284165,
		},
		{
			name:    "balance 缺失回退 remaining（订阅模式）",
			status:  http.StatusOK,
			body:    `{"remaining":88.5,"unit":"USD","mode":"unrestricted","isValid":true}`,
			wantBal: 88.5,
		},
		{
			name:    "余额为 0 是合法业务态，不可当缺失回退",
			status:  http.StatusOK,
			body:    `{"balance":0,"remaining":123.45,"isValid":true}`,
			wantBal: 0,
		},
		{
			name:    "负余额（欠费）照常返回",
			status:  http.StatusOK,
			body:    `{"balance":-12.5,"isValid":true}`,
			wantBal: -12.5,
		},
		{
			name:    "isValid=false 时余额不可信",
			status:  http.StatusOK,
			body:    `{"balance":411.18,"isValid":false}`,
			wantErr: "key invalid",
		},
		{
			name:    "两个余额字段都缺失",
			status:  http.StatusOK,
			body:    `{"unit":"USD","mode":"unrestricted"}`,
			wantErr: "no balance in response",
		},
		{
			name:    "余额超限幅拦截",
			status:  http.StatusOK,
			body:    `{"balance":1e12,"isValid":true}`,
			wantErr: "exceeds max",
		},
		{
			name:    "401 判定为鉴权失败",
			status:  http.StatusUnauthorized,
			body:    `{"code":"INVALID_TOKEN","message":"Invalid token"}`,
			wantErr: "auth failed: status 401",
		},
		{
			name:    "403 判定为鉴权失败",
			status:  http.StatusForbidden,
			body:    `{"code":"FORBIDDEN"}`,
			wantErr: "auth failed: status 403",
		},
		{
			name:    "5xx 归为上游故障",
			status:  http.StatusBadGateway,
			body:    `bad gateway`,
			wantErr: "upstream status 502",
		},
		{
			name:    "非 JSON 响应报解析错误",
			status:  http.StatusOK,
			body:    `<html>login</html>`,
			wantErr: "parse response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// 路径与鉴权头是与上游的接口契约，逐请求校验。
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/v1/usage", r.URL.Path)
				assert.Equal(t, "Bearer sk-test-key", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			// 带尾斜杠传入，同时验证 TrimRight 不会拼出 //v1/usage。
			bal, err := QueryBalanceSub2API(context.Background(), srv.URL+"/", "sk-test-key", 0)

			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				assert.Zero(t, bal, "报错时余额必须为零值，避免调用方误用")
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tc.wantBal, bal, 1e-9)
		})
	}
}

// TestPollJob_QueryBalanceRoutesSub2API 验证 site_type=sub2api 路由到官方 API，
// 且消耗字段一律留 nil——上游 usage.* 是本 Key 维度，填入会让账户级累计消耗断崖归零。
func TestPollJob_QueryBalanceRoutesSub2API(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/usage", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"balance":411.18284165,"remaining":411.18284165,"isValid":true,
		                        "usage":{"today":{"actual_cost":7.7},"total":{"actual_cost":0.06}}}`))
	}))
	defer srv.Close()

	job := &PollJob{
		queryFn: func(context.Context, string, string, int64) (float64, error) {
			return 0, fmt.Errorf("default queryFn must not be called for sub2api")
		},
		rpaFn: func(context.Context, string, string, string, string) (RPASnapshot, error) {
			return RPASnapshot{}, fmt.Errorf("rpaFn must not be called for sub2api")
		},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	target := datasourcestore.UpstreamTarget{
		ID: 1, Name: "onebool-test", SiteType: "sub2api",
		BaseURL: srv.URL, SK: "sk-test-key",
	}

	snap, err := job.queryBalance(context.Background(), target)

	require.NoError(t, err)
	assert.InDelta(t, 411.18284165, snap.Balance, 1e-9)
	assert.Nil(t, snap.Today, "本 Key 维度的 today 不得写入账户级历史")
	assert.Nil(t, snap.Week)
	assert.Nil(t, snap.Month)
	assert.Nil(t, snap.Total, "本 Key 维度的 total 不得写入账户级历史")
}

// TestBalanceHTTPClientDialsIPv4First 锁定 IPv4 优先契约：被监控站点同时有 A 与 AAAA 时，
// 必须落到 IPv4。回归 onebool.com 类场景——Cloudflare IPv6 边缘在 TLS 握手阶段回 RST，
// 而 TCP 握手成功，导致 Go 的双栈回退（只覆盖 TCP dial 层）不生效，采集间歇性失败。
func TestBalanceHTTPClientDialsIPv4First(t *testing.T) {
	// 双栈监听：分别在 127.0.0.1 与 [::1] 起服务，用响应体区分实际落到哪一栈。
	ln4, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln4.Close()
	port := ln4.Addr().(*net.TCPAddr).Port

	ln6, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", port))
	if err != nil {
		t.Skipf("无法在同端口起 IPv6 监听，跳过双栈断言: %v", err)
	}
	defer ln6.Close()

	srv4 := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ipv4"))
	})}
	srv6 := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ipv6"))
	})}
	go func() { _ = srv4.Serve(ln4) }()
	go func() { _ = srv6.Serve(ln6) }()
	defer srv4.Close()
	defer srv6.Close()

	// localhost 同时解析到 127.0.0.1 与 ::1，故可验证选栈优先级。
	client := &http.Client{Transport: newIPv4FirstTransport(), Timeout: 5 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://localhost:%d/", port))
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, "ipv4", string(body), "双栈可达时必须优先走 IPv4")
}

// TestBalanceHTTPClientFallsBackToIPv6 锁定回退契约：IPv4 不可达时仍须能经 IPv6 连通，
// 避免为修 Cloudflare 问题而牺牲纯 IPv6 站点。
func TestBalanceHTTPClientFallsBackToIPv6(t *testing.T) {
	ln6, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("本机无 IPv6 回环，跳过: %v", err)
	}
	defer ln6.Close()

	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ipv6-only"))
	})}
	go func() { _ = srv.Serve(ln6) }()
	defer srv.Close()

	// 只在 [::1] 有监听，该端口上 127.0.0.1 无服务 => tcp4 必失败，须回退 tcp6。
	port := ln6.Addr().(*net.TCPAddr).Port
	client := &http.Client{Transport: newIPv4FirstTransport(), Timeout: 5 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://localhost:%d/", port))
	require.NoError(t, err, "IPv4 不可达时必须回退到 IPv6")
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, "ipv6-only", string(body))
}

// TestQueryBalanceTeamo 覆盖 TeamoRouter /v1/billing/balance 的响应解析契约。
// 响应样例取自官方文档 https://teamorouter.cn/zh/docs/open-api。
// 与 sub2api 的两点结构差异是本函数不能复用 QueryBalanceSub2API 的原因，故逐项锁定：
//   - 余额嵌在 balance 对象里（balance.value），不是顶层标量；
//   - value 是字符串（"85.320000"）而非数字，必须 ParseFloat。
func TestQueryBalanceTeamo(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantBal float64
		wantErr string
	}{
		{
			name:    "文档标准响应",
			status:  http.StatusOK,
			body:    `{"balance":{"value":"85.320000","currency":"USD"}}`,
			wantBal: 85.32,
		},
		{
			name:    "余额为 0 是合法业务态",
			status:  http.StatusOK,
			body:    `{"balance":{"value":"0.000000","currency":"USD"}}`,
			wantBal: 0,
		},
		{
			name:    "负余额（欠费）照常返回",
			status:  http.StatusOK,
			body:    `{"balance":{"value":"-12.500000","currency":"USD"}}`,
			wantBal: -12.5,
		},
		{
			name:    "value 带空白也能解析",
			status:  http.StatusOK,
			body:    `{"balance":{"value":" 42.10 ","currency":"USD"}}`,
			wantBal: 42.10,
		},
		{
			name:    "balance 对象缺失",
			status:  http.StatusOK,
			body:    `{"currency":"USD"}`,
			wantErr: "no balance in response",
		},
		{
			name:    "balance.value 缺失",
			status:  http.StatusOK,
			body:    `{"balance":{"currency":"USD"}}`,
			wantErr: "no balance in response",
		},
		{
			name:    "value 非数字须报错，不可静默当 0",
			status:  http.StatusOK,
			body:    `{"balance":{"value":"N/A","currency":"USD"}}`,
			wantErr: "parse balance value",
		},
		{
			name:    "余额超限幅拦截",
			status:  http.StatusOK,
			body:    `{"balance":{"value":"1e12","currency":"USD"}}`,
			wantErr: "exceeds max",
		},
		{
			// 文档定义 401 有 missing_auth_credential / invalid_api_key 两种，均属 Key 不可用。
			name:    "401 invalid_api_key 判定为鉴权失败",
			status:  http.StatusUnauthorized,
			body:    `{"error":{"code":"invalid_api_key","message":"API Key 无效"}}`,
			wantErr: "auth failed: status 401",
		},
		{
			name:    "403 判定为鉴权失败",
			status:  http.StatusForbidden,
			body:    `{"error":{"code":"forbidden"}}`,
			wantErr: "auth failed: status 403",
		},
		{
			name:    "429 限流归为上游故障",
			status:  http.StatusTooManyRequests,
			body:    `{"error":{"code":"rate_limit_exceeded"}}`,
			wantErr: "upstream status 429",
		},
		{
			name:    "5xx 归为上游故障",
			status:  http.StatusBadGateway,
			body:    `bad gateway`,
			wantErr: "upstream status 502",
		},
		{
			name:    "非 JSON 响应报解析错误",
			status:  http.StatusOK,
			body:    `<html>login</html>`,
			wantErr: "parse response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// 路径与鉴权头是与上游的接口契约，逐请求校验。
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/v1/billing/balance", r.URL.Path)
				assert.Equal(t, "Bearer sk-teamo-test", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			// 带尾斜杠传入，同时验证 TrimRight 不会拼出 //v1/billing/balance。
			bal, err := QueryBalanceTeamo(context.Background(), srv.URL+"/", "sk-teamo-test", 0)

			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				assert.Zero(t, bal, "报错时余额必须为零值，避免调用方误用")
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tc.wantBal, bal, 1e-9)
		})
	}
}

// TestPollJob_QueryBalanceRoutesTeamo 验证 site_type=teamo 路由到 TeamoRouter 官方接口，
// 且消耗字段一律留 nil——该站 /v1/billing/costs 与 /v1/usage 都是「当前鉴权 API Key」
// 维度而非账户级，填入会让账户级累计消耗失真（与 sub2api 同一问题）。
func TestPollJob_QueryBalanceRoutesTeamo(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"balance":{"value":"85.320000","currency":"USD"}}`))
	}))
	defer srv.Close()

	// queryFn 注入哨兵：若被调用说明分发错了分支（teamo 被当成 new-api）。
	j := &PollJob{queryFn: func(context.Context, string, string, int64) (float64, error) {
		t.Fatal("teamo 不得回落到通用 queryFn（new-api 口径）")
		return 0, nil
	}}

	snap, err := j.queryBalance(context.Background(), datasourcestore.UpstreamTarget{
		SiteType: "teamo", BaseURL: srv.URL, SK: "sk-teamo-test",
	})
	require.NoError(t, err)
	assert.InDelta(t, 85.32, snap.Balance, 1e-9)
	assert.Equal(t, "/v1/billing/balance", gotPath)
	assert.Equal(t, "Bearer sk-teamo-test", gotAuth)
	assert.Nil(t, snap.Today, "Key 维度消耗不可信，须留 nil 交展示层推算")
	assert.Nil(t, snap.Week)
	assert.Nil(t, snap.Month)
	assert.Nil(t, snap.Total)
}
