package scheduler

import (
	"context"
	"log/slog"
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

// fakeProbe 记录被派发的任务，替代真实 Runner。
type fakeProbe struct {
	mu    sync.Mutex
	calls []probeCall

	// block 非 nil 时每次调用都等它，用于观测并发峰值。
	block    chan struct{}
	inFlight atomic.Int32
	peak     atomic.Int32

	resumed atomic.Int32
	err     error
}

type probeCall struct {
	tier, model, depth string
}

func (f *fakeProbe) RunOnce(ctx context.Context, tier, model, depth string) error {
	cur := f.inFlight.Add(1)
	for {
		peak := f.peak.Load()
		if cur <= peak || f.peak.CompareAndSwap(peak, cur) {
			break
		}
	}
	defer f.inFlight.Add(-1)

	f.mu.Lock()
	f.calls = append(f.calls, probeCall{tier, model, depth})
	f.mu.Unlock()

	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return f.err
}

func (f *fakeProbe) Resume(context.Context) error {
	f.resumed.Add(1)
	return nil
}

func (f *fakeProbe) snapshot() []probeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]probeCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func twoTierFourModelConfig() *config.Config {
	return &config.Config{
		TargetURL: "https://api.example.com",
		CCTest:    config.CCTestConfig{APIKey: "cct-test", MaxRetries: 1},
		DefaultModels: []string{
			"claude-opus-5-5", "claude-sonnet-5-5", "gpt-6.1-sol", "gpt-6-astra",
		},
		Tiers: []config.Tier{
			{ID: "tier1", Name: "1 档", SK: "sk-1"},
			{ID: "tier2", Name: "2 档", SK: "sk-2"},
		},
		Schedule: config.ScheduleConfig{
			Shallow:     config.RhythmConfig{Cron: "0 */4 * * *", AttributionOnly: true, Enabled: true},
			Deep:        config.RhythmConfig{Cron: "0 3 * * *", CheckTokenUsage: true, Enabled: true},
			Concurrency: 1,
		},
	}
}

// staticLive 把一份固定配置当成"当前快照"，用于不需要热更新的测试。
type staticLive struct{ snap *settings.Snapshot }

func (s staticLive) Current() *settings.Snapshot { return s.snap }

func liveOf(cfg *config.Config) staticLive {
	return staticLive{snap: settings.Static(cfg)}
}

func newTestScheduler(t *testing.T, cfg *config.Config, probe *fakeProbe) *Scheduler {
	t.Helper()
	s, err := NewScheduler(probe, liveOf(cfg), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return s
}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	require.NoError(t, err)
	return ts
}

func TestTick_FansOutAllTierModelCombos(t *testing.T) {
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)

	// 04:00 命中浅测 cron（0 */4 * * *），不命中深测（0 3 * * *）
	s.tick(context.Background(), at(t, "2026-10-19 04:00"))

	calls := probe.snapshot()
	require.Len(t, calls, 8, "2 档 × 4 模型 = 8 个组合")

	seen := make(map[probeCall]bool, len(calls))
	for _, c := range calls {
		assert.Equal(t, store.DepthShallow, c.depth)
		assert.False(t, seen[c], "组合 %v 重复派发", c)
		seen[c] = true
	}
	for _, tier := range []string{"tier1", "tier2"} {
		for _, model := range []string{"claude-opus-5-5", "claude-sonnet-5-5", "gpt-6.1-sol", "gpt-6-astra"} {
			assert.True(t, seen[probeCall{tier, model, store.DepthShallow}],
				"缺少组合 %s/%s", tier, model)
		}
	}
}

func TestTick_SkipsWhenNotDue(t *testing.T) {
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)

	s.tick(context.Background(), at(t, "2026-10-19 05:17"))
	assert.Empty(t, probe.snapshot(), "两档 cron 都未到点")
}

func TestTick_DeepRhythmAtItsOwnTime(t *testing.T) {
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)

	// 03:00 只命中深测
	s.tick(context.Background(), at(t, "2026-10-19 03:00"))

	calls := probe.snapshot()
	require.Len(t, calls, 8)
	for _, c := range calls {
		assert.Equal(t, store.DepthDeep, c.depth)
	}
}

func TestTick_BothRhythmsSameMinute(t *testing.T) {
	// 00:00 同时命中 "0 */4 * * *" 与改成 "0 0 * * *" 的深测：
	// 两档都该派发，各自 8 个组合。
	cfg := twoTierFourModelConfig()
	cfg.Schedule.Deep.Cron = "0 0 * * *"
	probe := &fakeProbe{}
	s := newTestScheduler(t, cfg, probe)

	s.tick(context.Background(), at(t, "2026-10-19 00:00"))

	calls := probe.snapshot()
	require.Len(t, calls, 16)
	var shallow, deep int
	for _, c := range calls {
		if c.depth == store.DepthShallow {
			shallow++
		} else {
			deep++
		}
	}
	assert.Equal(t, 8, shallow)
	assert.Equal(t, 8, deep)
}

func TestTick_RespectsDisabledRhythm(t *testing.T) {
	cfg := twoTierFourModelConfig()
	cfg.Schedule.Shallow.Enabled = false
	cfg.Schedule.Deep.Cron = "0 */4 * * *" // 让深测也在 04:00 到点
	probe := &fakeProbe{}
	s := newTestScheduler(t, cfg, probe)

	s.tick(context.Background(), at(t, "2026-10-19 04:00"))

	calls := probe.snapshot()
	require.Len(t, calls, 8, "只有深测该跑")
	for _, c := range calls {
		assert.Equal(t, store.DepthDeep, c.depth)
	}
}

func TestTick_PerTierCronDispatchesOnlyDueTiers(t *testing.T) {
	// 各档位节奏不同：1 档每天 03:00，2 档每 4 小时，3 档每 2 小时。
	// 到点的档位才派发，没到点的一个组合都不该发——这是档位独立节奏的核心。
	cfg := twoTierFourModelConfig()
	cfg.Schedule.Shallow.Enabled = false
	cfg.Tiers = []config.Tier{
		{ID: "tier1", SK: "sk-1", Cron: "0 3 * * *", Models: []string{"gpt-6.1-sol"}},
		{ID: "tier2", SK: "sk-2", Cron: "0 */4 * * *", Models: []string{"gpt-6.1-sol"}},
		{ID: "tier3", SK: "sk-3", Cron: "0 */2 * * *", Models: []string{"gpt-6.1-sol"}},
	}

	cases := []struct {
		at        string
		wantTiers []string
		why       string
	}{
		{"2026-10-19 03:00", []string{"tier1"}, "03:00 只有 1 档的每日节奏命中（2/3 档要偶数小时）"},
		{"2026-10-19 04:00", []string{"tier2", "tier3"}, "04:00 同时命中每 4 小时与每 2 小时"},
		{"2026-10-19 02:00", []string{"tier3"}, "02:00 只有每 2 小时命中"},
		{"2026-10-19 05:00", nil, "奇数小时且非 03:00，无档位命中"},
	}

	for _, tc := range cases {
		t.Run(tc.at, func(t *testing.T) {
			probe := &fakeProbe{}
			s := newTestScheduler(t, cfg, probe)
			s.tick(context.Background(), at(t, tc.at))

			var got []string
			for _, c := range probe.snapshot() {
				assert.Equal(t, store.DepthDeep, c.depth)
				got = append(got, c.tier)
			}
			assert.ElementsMatch(t, tc.wantTiers, got, tc.why)
		})
	}
}

func TestTick_TierWithoutCronFallsBackToGlobal(t *testing.T) {
	// 档位没写 cron 就跟全局走，否则新增档位必须记得配 cron 才会被检测，
	// 漏配的后果是静默不检测。
	cfg := twoTierFourModelConfig()
	cfg.Schedule.Shallow.Enabled = false
	cfg.Schedule.Deep.Cron = "0 */4 * * *"
	cfg.Tiers = []config.Tier{
		{ID: "tier1", SK: "sk-1", Cron: "0 3 * * *", Models: []string{"gpt-6.1-sol"}},
		{ID: "tier2", SK: "sk-2", Models: []string{"gpt-6.1-sol"}}, // 未配，回落
	}

	probe := &fakeProbe{}
	s := newTestScheduler(t, cfg, probe)
	s.tick(context.Background(), at(t, "2026-10-19 04:00"))

	calls := probe.snapshot()
	require.Len(t, calls, 1)
	assert.Equal(t, "tier2", calls[0].tier, "04:00 命中全局节奏，1 档的每日节奏未到")
}

// 坏表达式的档位不该被派发。表达式本身的拒绝在 config 层（启动校验）与
// ApplyOverride（保存校验）完成，调度器只负责"没有节奏就不触发"——
// 两者都放行的话该档会按错误节奏跑，而那比不跑更难察觉。
func TestTick_SkipsTierWithUnparsableCron(t *testing.T) {
	cfg := twoTierFourModelConfig()
	cfg.Tiers[0].Cron = "77 * * * *"
	cfg.Tiers[1].Cron = "0 3 * * *"
	cfg.Schedule.Shallow.Enabled = false

	probe := &fakeProbe{}
	s := newTestScheduler(t, cfg, probe)
	s.tick(context.Background(), at(t, "2026-10-19 03:00"))

	for _, c := range probe.snapshot() {
		assert.NotEqual(t, "tier1", c.tier, "cron 无法解析的档位不得被派发")
	}
}

func TestTick_UsesTierSpecificModels(t *testing.T) {
	// 某档用 models 覆盖 default_models。
	cfg := twoTierFourModelConfig()
	cfg.Tiers[1].Models = []string{"gpt-6-astra"}
	probe := &fakeProbe{}
	s := newTestScheduler(t, cfg, probe)

	s.tick(context.Background(), at(t, "2026-10-19 04:00"))

	var tier2Models []string
	for _, c := range probe.snapshot() {
		if c.tier == "tier2" {
			tier2Models = append(tier2Models, c.model)
		}
	}
	assert.Equal(t, []string{"gpt-6-astra"}, tier2Models)
}

func TestTick_ConcurrencyGate(t *testing.T) {
	// concurrency=1 时并发峰值必须是 1。
	// 手工触发与定时触发共用同一个闸门，否则运维连点能绕过它把站打满。
	probe := &fakeProbe{block: make(chan struct{})}
	cfg := twoTierFourModelConfig()
	cfg.Schedule.Concurrency = 1
	s := newTestScheduler(t, cfg, probe)

	done := make(chan struct{})
	go func() {
		s.tick(context.Background(), at(t, "2026-10-19 04:00"))
		close(done)
	}()

	// 放行全部任务
	time.Sleep(20 * time.Millisecond)
	close(probe.block)
	<-done

	assert.Equal(t, int32(1), probe.peak.Load(), "并发峰值应当受闸门限制")
	assert.Len(t, probe.snapshot(), 8)
}

func TestTick_ConcurrencyGateAllowsConfiguredParallelism(t *testing.T) {
	probe := &fakeProbe{block: make(chan struct{})}
	cfg := twoTierFourModelConfig()
	cfg.Schedule.Concurrency = 3
	s := newTestScheduler(t, cfg, probe)

	done := make(chan struct{})
	go func() {
		s.tick(context.Background(), at(t, "2026-10-19 04:00"))
		close(done)
	}()
	time.Sleep(20 * time.Millisecond)
	peak := probe.peak.Load()
	close(probe.block)
	<-done

	assert.LessOrEqual(t, peak, int32(3), "不得超过配置的并发度")
	assert.Positive(t, peak)
}

func TestTriggerManual_DedupesWithinWindow(t *testing.T) {
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)
	ctx := context.Background()

	require.NoError(t, s.TriggerManual(ctx, "tier1", "claude-opus-5-5", store.DepthShallow))
	err := s.TriggerManual(ctx, "tier1", "claude-opus-5-5", store.DepthShallow)
	require.Error(t, err, "窗口内重复触发应被拒绝，防手抖连点烧 credit")

	assert.Len(t, probe.snapshot(), 1)
}

func TestTriggerManual_DifferentCombosNotAffected(t *testing.T) {
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)
	ctx := context.Background()

	require.NoError(t, s.TriggerManual(ctx, "tier1", "claude-opus-5-5", store.DepthShallow))
	require.NoError(t, s.TriggerManual(ctx, "tier1", "gpt-6.1-sol", store.DepthShallow))
	require.NoError(t, s.TriggerManual(ctx, "tier2", "claude-opus-5-5", store.DepthShallow))
	// 同组合不同深度算不同任务
	require.NoError(t, s.TriggerManual(ctx, "tier1", "claude-opus-5-5", store.DepthDeep))

	assert.Len(t, probe.snapshot(), 4)
}

// 第二轮必须被拒而不是排队：前端按钮禁用只在当前页面有效，刷新页面
// 或另开标签就能再发一次，而一整轮是 8 次真实付费深测。
func TestTriggerAll_RejectsSecondRoundWhileRunning(t *testing.T) {
	probe := &fakeProbe{block: make(chan struct{})}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)
	ctx := context.Background()

	firstDone := make(chan error, 1)
	go func() {
		_, err := s.TriggerAll(ctx, store.DepthDeep, "")
		firstDone <- err
	}()

	// 等第一轮真正占住闸门再发第二轮，否则测的是调度竞争而非拒绝逻辑
	require.Eventually(t, func() bool { return len(probe.snapshot()) > 0 },
		2*time.Second, 5*time.Millisecond)

	_, err := s.TriggerAll(ctx, store.DepthDeep, "")
	require.ErrorIs(t, err, ErrBatchRunning,
		"上一轮未完成时第二轮应被拒绝，避免重复烧一整轮 credit")

	close(probe.block)
	require.NoError(t, <-firstDone)

	// 闸门必须释放：否则一轮跑完后再也发不起第二轮
	probe.block = nil
	_, err = s.TriggerAll(ctx, store.DepthDeep, "")
	require.NoError(t, err, "上一轮结束后闸门应已释放")
}

func TestTriggerManual_RejectsUnknownTierOrModel(t *testing.T) {
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)
	ctx := context.Background()

	require.Error(t, s.TriggerManual(ctx, "nope", "claude-opus-5-5", store.DepthShallow))
	require.Error(t, s.TriggerManual(ctx, "tier1", "not-configured", store.DepthShallow))
	require.Error(t, s.TriggerManual(ctx, "tier1", "claude-opus-5-5", "weird-depth"))

	assert.Empty(t, probe.snapshot(),
		"未配置的组合不该花 credit——否则端点等于公开的检测服务")
}

func TestTriggerManual_DedupeExpiresAfterWindow(t *testing.T) {
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)
	clock := &atomic.Int64{}
	clock.Store(1000)
	s.now = func() int64 { return clock.Load() }
	ctx := context.Background()

	require.NoError(t, s.TriggerManual(ctx, "tier1", "claude-opus-5-5", store.DepthShallow))
	clock.Store(1000 + int64(dedupeWindow.Seconds()) + 1)
	require.NoError(t, s.TriggerManual(ctx, "tier1", "claude-opus-5-5", store.DepthShallow),
		"超出窗口后应当允许再次触发")

	assert.Len(t, probe.snapshot(), 2)
}

func TestStart_ResumesBeforeFirstTick(t *testing.T) {
	// 恢复必须早于任何 cron 派发：否则重启后可能先发新任务再恢复旧任务，
	// 同时加剧并发与花费。
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)

	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	time.Sleep(20 * time.Millisecond)
	cancel()
	s.Wait()

	assert.Equal(t, int32(1), probe.resumed.Load(), "Start 应当恰好恢复一次")
}

func TestNewScheduler_RejectsInvalidCron(t *testing.T) {
	cfg := twoTierFourModelConfig()
	cfg.Schedule.Shallow.Cron = "bad"
	_, err := NewScheduler(&fakeProbe{}, liveOf(cfg), slog.New(slog.DiscardHandler))
	require.Error(t, err)
}

func TestStart_StopsOnContextCancel(t *testing.T) {
	probe := &fakeProbe{}
	s := newTestScheduler(t, twoTierFourModelConfig(), probe)

	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	cancel()

	finished := make(chan struct{})
	go func() {
		s.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("取消 context 后调度器未退出")
	}
}
