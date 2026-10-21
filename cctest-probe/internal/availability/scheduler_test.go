package availability

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// stubExecutor 按模型名返回预设结果，并记录调用。
type stubExecutor struct {
	mu       sync.Mutex
	byModel  map[string]Result
	errModel map[string]error
	calls    []string

	// inFlight / peak 用于验证并发闸门。
	inFlight atomic.Int32
	peak     atomic.Int32
	// hold 非 nil 时，每次探针都会等它，便于造出并发重叠。
	hold chan struct{}
}

func newStubExecutor() *stubExecutor {
	return &stubExecutor{
		byModel:  map[string]Result{},
		errModel: map[string]error{},
	}
}

func (s *stubExecutor) Probe(ctx context.Context, g config.Group, model string, timeout time.Duration) (Result, error) {
	cur := s.inFlight.Add(1)
	for {
		old := s.peak.Load()
		if cur <= old || s.peak.CompareAndSwap(old, cur) {
			break
		}
	}
	defer s.inFlight.Add(-1)

	s.mu.Lock()
	s.calls = append(s.calls, g.ID+"/"+model)
	res, hasRes := s.byModel[model]
	err, hasErr := s.errModel[model]
	hold := s.hold
	s.mu.Unlock()

	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	if hasErr {
		return Result{}, err
	}
	if !hasRes {
		res = Result{Outcome: OutcomeOK, HTTPStatus: 200, LatencyMs: 10}
	}
	return res, nil
}

func (s *stubExecutor) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// schedTestEnv 是调度器测试的完整环境。
type schedTestEnv struct {
	sched *Scheduler
	exec  *stubExecutor
	st    *store.Store
	snap  *settings.Snapshot
}

func newSchedEnv(t *testing.T, cfg *config.Config) *schedTestEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	exec := newStubExecutor()
	snap := settings.Static(cfg)
	sched := NewScheduler(exec, st, staticSource{snap}, discardLogger())
	return &schedTestEnv{sched: sched, exec: exec, st: st, snap: snap}
}

// staticSource 是固定快照的 SnapshotSource。
type staticSource struct{ snap *settings.Snapshot }

func (s staticSource) Current() *settings.Snapshot { return s.snap }

// availTestCfg 构造一份可用性已启用的配置。
//
// 收分组而非档位：档位由分组的 Tier 字段自动推导，省掉每个测试重复声明
// 一遍两边。target_url 与 availability.base_url 刻意给不同的值，让「探针
// 打错站点」这类错误在测试里也能露出来。
func availTestCfg(groups []config.Group, opts ...cfgOpt) *config.Config {
	fail, recover := 2, 2

	seen := map[string]bool{}
	var tiers []config.Tier
	for _, g := range groups {
		if seen[g.Tier] {
			continue
		}
		seen[g.Tier] = true
		tiers = append(tiers, config.Tier{ID: g.Tier, Name: g.Tier, SK: "sk-quality-" + g.Tier})
	}

	cfg := &config.Config{
		TargetURL: "https://quality.example.com",
		Availability: config.AvailabilityConfig{
			BaseURL:          "https://zyapi.example.com",
			Enabled:          true,
			Cron:             "*/5 * * * *",
			ProbeTimeout:     30 * time.Second,
			FailThreshold:    &fail,
			RecoverThreshold: &recover,
			Concurrency:      4,
			Groups:           groups,
		},
		Tiers: tiers,
	}
	for _, o := range opts {
		o(cfg)
	}
	return cfg
}

// cfgOpt 调整测试配置。只用于「档位节奏」这类少数测试需要的差异，
// 避免给 availTestCfg 加一串没人用的参数。
type cfgOpt func(*config.Config)

// withTierCron 给某个档位配独立的可用性节奏（走 availability.tier_cron，
// 分组自身不配节奏）。
func withTierCron(tierID, expr string) cfgOpt {
	return func(c *config.Config) {
		if c.Availability.TierCron == nil {
			c.Availability.TierCron = map[string]string{}
		}
		c.Availability.TierCron[tierID] = expr
	}
}

func TestRunRound_AllTransportErrorsMarkedProbeSide(t *testing.T) {
	// 同轮全部 transport_error：整轮判为探针侧异常，不计入任何组合的连败。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
		{ID: "tier2" + "-g1", Tier: "tier2", Name: "G1", SK: "sk-y", Models: []string{"claude-opus-5-5", "gpt-5.6-sol"}},
	}))
	for _, m := range []string{"gpt-6.1-sol", "gpt-6-astra", "claude-opus-5-5", "gpt-5.6-sol"} {
		env.exec.byModel[m] = Result{Outcome: OutcomeTransportError, ErrorMessage: "dial failed"}
	}

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	// 四条记录都落库了（真实观测要留痕）。
	probes, err := env.st.ProbesByCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	require.Len(t, probes, 1)
	assert.Equal(t, store.OutcomeTransportError, probes[0].Outcome)

	// 但没有任何组合被记连败。
	states, err := env.st.AllProbeStates(context.Background())
	require.NoError(t, err)
	require.Len(t, states, 4)
	for _, s := range states {
		assert.Zero(t, s.ConsecutiveFails, "%s/%s 不该有连败", s.TierID, s.Model)
		assert.Equal(t, store.StatusUnknown, s.Status)
	}
}

func TestRunRound_PartialTransportErrorsCountAsTargetFailure(t *testing.T) {
	// 混有任何其他结果 → 网络是通的，那些 transport_error 不算探针侧。
	// 但它们仍然不计连败（状态机层面的规则，见 ApplyProbe）。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeTransportError}
	env.exec.byModel["gpt-6-astra"] = Result{Outcome: OutcomeHTTPError, HTTPStatus: 503}

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	// http_error 的那个记了连败。
	st, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6-astra")
	require.NoError(t, err)
	assert.Equal(t, 1, st.ConsecutiveFails)
}

func TestRunRound_SingleComboTransportErrorIsNotProbeSide(t *testing.T) {
	// 单组合边界：只配了一个模型时无法区分"我们网络挂了"与"这个模型连不上"。
	// 缺这条会让单组合配置永远不标红。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	}))
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeTransportError}

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	probes, err := env.st.ProbesByCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	require.Len(t, probes, 1)
	assert.Equal(t, store.OutcomeTransportError, probes[0].Outcome)
}

func TestRunRound_SkipsGroupsWithoutModels(t *testing.T) {
	// 清单为空 = 该分组不做可用性检测。不该产生任何探针。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
		{ID: "tier2-g1", Tier: "tier2", Name: "G1", SK: "sk-y", Models: nil},
	}))

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	assert.Equal(t, 1, env.exec.callCount(), "只探 tier1-g1 的一个模型")
	states, err := env.st.AllProbeStates(context.Background())
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, "tier1", states[0].TierID)
}

func TestRunRound_PreProbeErrorIsNotPersisted(t *testing.T) {
	// provider 归类失败是配置错误，不该落库成一次"失败的探针"——
	// 否则配错一个模型名会让它永久显示 down，而真因是配置。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.exec.errModel["gpt-6-astra"] = errors.New("无法定出 provider")

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	bad, err := env.st.ProbesByCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6-astra", 10, 0)
	require.NoError(t, err)
	assert.Empty(t, bad, "前置错误不落库")

	badState, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6-astra")
	require.NoError(t, err)
	assert.Nil(t, badState, "也不建状态")

	// 同轮其他组合照常。
	ok, err := env.st.ProbesByCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	assert.Len(t, ok, 1)
}

func TestRunRound_PreProbeErrorExcludedFromRoundVerdict(t *testing.T) {
	// 前置错误不该参与"同轮是否全 transport_error"的判定：
	// 它既不是成功也不是传输失败，是根本没探。
	//
	// 两个组合，一个前置错误、一个 transport_error → 实际只有 1 个有效
	// 结果，不足 2 个，故不判探针侧。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.exec.errModel["gpt-6-astra"] = errors.New("无法定出 provider")
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeTransportError}

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	probes, err := env.st.ProbesByCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	require.Len(t, probes, 1)
}

func TestRunRound_RespectsConcurrencyGate(t *testing.T) {
	// 并发闸门：探针是真实 HTTP 请求，无闸门时一轮会把目标站打出一个尖峰。
	fail, recover := 2, 2
	cfg := &config.Config{
		TargetURL: "https://api.example.com",
		Availability: config.AvailabilityConfig{
			BaseURL: "https://zyapi.example.com",
			Enabled: true, Cron: "*/5 * * * *", ProbeTimeout: 30 * time.Second,
			FailThreshold: &fail, RecoverThreshold: &recover,
			Concurrency: 2,
			Groups: []config.Group{{
				ID: "tier1-g1", Tier: "tier1", Name: "G1", SK: "sk-x",
				Models: []string{"gpt-6.1-sol", "gpt-6-astra", "gpt-5.6-sol", "claude-opus-5-5"},
			}},
		},
		Tiers: []config.Tier{{ID: "tier1", SK: "sk-x"}},
	}
	env := newSchedEnv(t, cfg)
	env.exec.hold = make(chan struct{})

	done := make(chan struct{})
	go func() {
		_ = env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled)
		close(done)
	}()

	// 等到闸门被占满，再放行。
	require.Eventually(t, func() bool {
		return env.exec.inFlight.Load() >= 2
	}, 2*time.Second, 5*time.Millisecond)
	close(env.exec.hold)
	<-done

	assert.LessOrEqual(t, int(env.exec.peak.Load()), 2, "并发峰值不得超过闸门容量")
	assert.Equal(t, 4, env.exec.callCount(), "但四个组合都要探到")
}

func TestRunRound_StateAccumulatesAcrossRounds(t *testing.T) {
	// 连续两轮失败 → down。这验证状态在轮与轮之间正确持久化。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeHTTPError, HTTPStatus: 503}
	env.exec.byModel["gpt-6-astra"] = Result{Outcome: OutcomeOK, HTTPStatus: 200}

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))
	st, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol")
	require.NoError(t, err)
	require.Equal(t, 1, st.ConsecutiveFails)
	require.Equal(t, store.StatusUnknown, st.Status)

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 2000, store.ProbeSourceScheduled))
	st, err = env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol")
	require.NoError(t, err)
	assert.Equal(t, 2, st.ConsecutiveFails)
	assert.Equal(t, store.StatusDown, st.Status)
	assert.Equal(t, int64(2000), st.ChangedAt)

	// 成功的那个走向 up（两次成功达到 recover 阈值）。
	okState, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6-astra")
	require.NoError(t, err)
	assert.Equal(t, store.StatusUp, okState.Status)
}

func TestProbeCombo_ManualSourceRecorded(t *testing.T) {
	// 手工探针计入状态机（spec §7.1.1），但 source 要能区分。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	}))

	require.NoError(t, env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 1000))

	probes, err := env.st.ProbesByCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	require.Len(t, probes, 1)
	assert.Equal(t, store.ProbeSourceManual, probes[0].Source)

	// 且计入了状态机。
	st, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol")
	require.NoError(t, err)
	assert.Equal(t, 1, st.ConsecutiveOKs)
}

func TestProbeCombo_RejectsUnconfiguredCombo(t *testing.T) {
	// 不校验就等于把我们的 sk 变成一个任人调用的探测服务。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	}))

	err := env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-not-configured", 1000)
	require.Error(t, err)
	assert.Zero(t, env.exec.callCount(), "未配置的组合不该发出请求")

	err = env.sched.ProbeCombo(context.Background(), "tier1", "nonexistent-group", "gpt-6.1-sol", 1000)
	require.Error(t, err)
}

func TestProbeCombo_RejectsWhenGroupHasEmptyModelList(t *testing.T) {
	// 清单为空的分组不能被手工触发绕过——否则"该分组不做可用性检测"
	// 这个配置意图就形同虚设。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: nil},
	}))

	err := env.sched.ProbeCombo(context.Background(), "tier1", "tier1-g1", "gpt-6.1-sol", 1000)
	require.Error(t, err)
}

func TestRunRound_DisabledYieldsNoProbes(t *testing.T) {
	// 总开关关掉后一个探针都不该发。调度器仍然在跑（便于运行时打开开关），
	// 故这个判断必须在 RunRound 里。
	cfg := availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	})
	cfg.Availability.Enabled = false
	env := newSchedEnv(t, cfg)

	require.NoError(t, env.sched.RunRound(context.Background(), env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))
	assert.Zero(t, env.exec.callCount())
}

func TestRunRound_HonorsCancelledContext(t *testing.T) {
	// 关停时在途的一轮要能被打断。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := env.sched.RunRound(ctx, env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled)
	// 取消不算调度器错误，但不该落库。
	require.NoError(t, err)
	states, err := env.st.AllProbeStates(context.Background())
	require.NoError(t, err)
	assert.Empty(t, states)
}

func TestTick_OnlyProbesDueTiers(t *testing.T) {
	// 到点判定走的是定时路径，错了的表现是某档静默不探测——最难发现的
	// 那类 bug。故直接测 Tick 而非只测 dueTierIDs。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "every5-g1", Tier: "every5", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
		{ID: "every10-g1", Tier: "every10", Name: "G1", SK: "sk-y", Models: []string{"gpt-6-astra"}},
	}, withTierCron("every10", "*/10 * * * *")))

	// 00:05 只有 */5 到点。
	require.NoError(t, env.sched.Tick(context.Background(), time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)))
	states, err := env.st.AllProbeStates(context.Background())
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, "every5", states[0].TierID)

	// 00:10 两者都到点。
	require.NoError(t, env.sched.Tick(context.Background(), time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)))
	states, err = env.st.AllProbeStates(context.Background())
	require.NoError(t, err)
	require.Len(t, states, 2)
}

func TestTick_NotDueProbesNothing(t *testing.T) {
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "every5-g1", Tier: "every5", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	}))
	// 00:03 不是 */5 的触发点。
	require.NoError(t, env.sched.Tick(context.Background(), time.Date(2026, 1, 1, 0, 3, 0, 0, time.UTC)))
	assert.Zero(t, env.exec.callCount())
}

func TestTick_DisabledProbesNothing(t *testing.T) {
	cfg := availTestCfg([]config.Group{
		{ID: "every5-g1", Tier: "every5", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	})
	cfg.Availability.Enabled = false
	env := newSchedEnv(t, cfg)
	require.NoError(t, env.sched.Tick(context.Background(), time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)))
	assert.Zero(t, env.exec.callCount())
}

func TestDueTiers(t *testing.T) {
	// 到点判定：各档按自身节奏独立触发。
	cfg := availTestCfg([]config.Group{
		{ID: "every5-g1", Tier: "every5", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
		{ID: "every10-g1", Tier: "every10", Name: "G1", SK: "sk-y", Models: []string{"gpt-6-astra"}},
	}, withTierCron("every10", "*/10 * * * *"))
	snap := settings.Static(cfg)

	at5 := time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)
	due := dueTierIDs(snap, at5)
	assert.ElementsMatch(t, []string{"every5"}, due, "0:05 只有 */5 到点")

	at10 := time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)
	due = dueTierIDs(snap, at10)
	assert.ElementsMatch(t, []string{"every5", "every10"}, due, "0:10 两者都到点")
}
