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
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// fakeProbe 记录被派发的任务，替代真实 Runner。
type fakeProbe struct {
	mu    sync.Mutex
	calls []probeCall

	// block 非 nil 时每次调用都等它，用于观测并发峰值。
	block   chan struct{}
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

func newTestScheduler(t *testing.T, cfg *config.Config, probe *fakeProbe) *Scheduler {
	t.Helper()
	s, err := NewScheduler(probe, cfg, slog.New(slog.DiscardHandler))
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
	_, err := NewScheduler(&fakeProbe{}, cfg, slog.New(slog.DiscardHandler))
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
