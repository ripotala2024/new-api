package availability

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// cleanerEnv 组装清理器测试环境。retentionDays 为 nil 表示配置里没写这一项。
func cleanerEnv(t *testing.T, retentionDays *int) (*Cleaner, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		TargetURL: "https://api.example.com",
		Availability: config.AvailabilityConfig{
			Enabled:       true,
			Cron:          "*/5 * * * *",
			ProbeTimeout:  30 * time.Second,
			RetentionDays: retentionDays,
		},
	}
	c := NewCleaner(st, staticSource{settings.Static(cfg)}, discardLogger())
	return c, st
}

func intPtr(v int) *int { return &v }

// daysAgo 返回 now 之前 d 天的 Unix 秒。
func daysAgo(now time.Time, d int) int64 {
	return now.AddDate(0, 0, -d).Unix()
}

func TestCleanup_DeletesOnlyExpired(t *testing.T) {
	c, st := cleanerEnv(t, intPtr(30))
	ctx := context.Background()
	now := time.Now()

	// 31 天前（过期）与 29 天前（未过期）各一条。
	for _, d := range []int{31, 29} {
		_, err := st.InsertProbe(ctx, &store.Probe{
			TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol", Outcome: store.OutcomeOK,
			Source: store.ProbeSourceScheduled, ProbedAt: daysAgo(now, d),
		})
		require.NoError(t, err)
	}

	n, err := c.RunOnce(ctx, now)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	left, err := st.ProbesByCombo(ctx, "tier1", testGroupID, "gpt-6.1-sol", 100, 0)
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, daysAgo(now, 29), left[0].ProbedAt, "留下的是未过期那条")
}

func TestCleanup_NeverTouchesProbeRuns(t *testing.T) {
	// 这条是不可逆操作的防线：质量检测历史是付费产生的，删掉没法恢复；
	// 探针数据删了下一分钟就重新攒上。清理任务写错表名的代价完全不对称。
	//
	// 与 store 层同名测试重复是故意的：一个护查询层，一个护调用层。
	c, st := cleanerEnv(t, intPtr(30))
	ctx := context.Background()
	now := time.Now()

	// 一条很老的质量检测记录（远超保留期）。
	runID, err := st.CreateRun(ctx, &store.Run{
		TierID: "tier1", Model: "gpt-6.1-sol", Depth: store.DepthDeep,
		Provider: "codex", Status: store.StatusPending,
		StartedAt: daysAgo(now, 365),
	})
	require.NoError(t, err)
	// 一条同样老的探针记录。
	_, err = st.InsertProbe(ctx, &store.Probe{
		TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol", Outcome: store.OutcomeOK,
		Source: store.ProbeSourceScheduled, ProbedAt: daysAgo(now, 365),
	})
	require.NoError(t, err)

	n, err := c.RunOnce(ctx, now)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "只删探针那条")

	run, err := st.RunByID(ctx, runID)
	require.NoError(t, err)
	require.NotNil(t, run, "probe_runs 一行不少")
	assert.Equal(t, "gpt-6.1-sol", run.Model)
}

func TestCleanup_ZeroRetentionDeletesNothing(t *testing.T) {
	// 显式写 0 = 不清理。这是用户的明确意图，不是配置缺失。
	c, st := cleanerEnv(t, intPtr(0))
	ctx := context.Background()
	now := time.Now()

	_, err := st.InsertProbe(ctx, &store.Probe{
		TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol", Outcome: store.OutcomeOK,
		Source: store.ProbeSourceScheduled, ProbedAt: daysAgo(now, 999),
	})
	require.NoError(t, err)

	n, err := c.RunOnce(ctx, now)
	require.NoError(t, err)
	assert.Zero(t, n)

	left, err := st.ProbesByCombo(ctx, "tier1", testGroupID, "gpt-6.1-sol", 100, 0)
	require.NoError(t, err)
	assert.Len(t, left, 1, "一条都不该删")
}

func TestCleanup_UsesDefaultWhenUnset(t *testing.T) {
	// 配置里没写 retention_days 时取默认 30 天，不是"不清理"。
	// 这两者的区分靠指针（见 config.AvailabilityConfig 的注释）。
	c, st := cleanerEnv(t, nil)
	ctx := context.Background()
	now := time.Now()

	_, err := st.InsertProbe(ctx, &store.Probe{
		TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol", Outcome: store.OutcomeOK,
		Source: store.ProbeSourceScheduled, ProbedAt: daysAgo(now, 40),
	})
	require.NoError(t, err)

	n, err := c.RunOnce(ctx, now)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "默认 30 天，40 天前的该删")
}

func TestCleanup_NoDataIsNotAnError(t *testing.T) {
	// 空库上跑清理是常态（刚部署、刚清理过），不该报错。
	c, _ := cleanerEnv(t, intPtr(30))
	n, err := c.RunOnce(context.Background(), time.Now())
	require.NoError(t, err)
	assert.Zero(t, n)
}

func TestCleanup_StartRunsImmediately(t *testing.T) {
	// 启动时立刻跑一次，不等第一个小时——否则重启频繁的环境里
	// 清理永远不发生，而库会一直长。
	c, st := cleanerEnv(t, intPtr(30))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	now := time.Now()

	_, err := st.InsertProbe(ctx, &store.Probe{
		TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol", Outcome: store.OutcomeOK,
		Source: store.ProbeSourceScheduled, ProbedAt: daysAgo(now, 60),
	})
	require.NoError(t, err)

	c.Start(ctx)
	require.Eventually(t, func() bool {
		left, err := st.ProbesByCombo(ctx, "tier1", testGroupID, "gpt-6.1-sol", 100, 0)
		return err == nil && len(left) == 0
	}, 2*time.Second, 10*time.Millisecond, "Start 应立刻清理一次")

	cancel()
	c.Wait()
}

func TestCleanup_StopsOnContextCancel(t *testing.T) {
	c, _ := cleanerEnv(t, intPtr(30))
	ctx, cancel := context.WithCancel(context.Background())
	c.Start(ctx)
	cancel()
	// Wait 不该卡住。
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Wait 在 ctx 取消后应当返回")
	}
}
