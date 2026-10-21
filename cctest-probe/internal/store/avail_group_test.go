package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newGroupProbe 构造一条带分组的探针记录。
func newGroupProbe(tier, group, model, outcome string, at int64) *Probe {
	return &Probe{
		TierID:    tier,
		GroupID:   group,
		Model:     model,
		Provider:  "claude",
		Outcome:   outcome,
		ProbedAt:  at,
		LatencyMs: 120,
		Source:    ProbeSourceScheduled,
	}
}

func TestProbes_SameModelDifferentGroupsAreIndependent(t *testing.T) {
	// 这是加 group_id 的全部理由：同一个 claude-opus-4-6 在 8 个分组里
	// 绑不同上游渠道，可用性彼此独立。二元主键会让这 8 份结果互相覆盖，
	// 看板显示的是最后写入的那个分组的状态——即一个随机分组的状态。
	s := openTestStore(t)
	ctx := context.Background()

	for _, g := range []string{"tier1-g2", "tier1-g3"} {
		_, err := s.InsertProbe(ctx, newGroupProbe("tier1", g, "claude-opus-4-6", OutcomeOK, 1000))
		require.NoError(t, err)
	}

	latest, err := s.LatestProbePerCombo(ctx)
	require.NoError(t, err)
	assert.Len(t, latest, 2, "两个分组的同名模型必须是两条独立记录")

	groups := []string{latest[0].GroupID, latest[1].GroupID}
	assert.ElementsMatch(t, []string{"tier1-g2", "tier1-g3"}, groups)
}

func TestInsertProbe_GroupIDRoundTrip(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	id, err := s.InsertProbe(ctx, newGroupProbe("tier2", "tier2-g1", "claude-haiku-4-5", OutcomeOK, 1000))
	require.NoError(t, err)

	got, err := s.ProbeByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "tier2-g1", got.GroupID)
}

func TestProbeState_ThreePartPrimaryKey(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	a := &ProbeState{TierID: "tier1", GroupID: "tier1-g1", Model: "m",
		Status: StatusUp, ChangedAt: 1000, UpdatedAt: 1000}
	b := &ProbeState{TierID: "tier1", GroupID: "tier1-g2", Model: "m",
		Status: StatusDown, ChangedAt: 1000, UpdatedAt: 1000}
	require.NoError(t, s.UpsertProbeState(ctx, a))
	require.NoError(t, s.UpsertProbeState(ctx, b))

	got1, err := s.ProbeState(ctx, "tier1", "tier1-g1", "m")
	require.NoError(t, err)
	require.NotNil(t, got1)
	got2, err := s.ProbeState(ctx, "tier1", "tier1-g2", "m")
	require.NoError(t, err)
	require.NotNil(t, got2)

	assert.Equal(t, StatusUp, got1.Status)
	assert.Equal(t, StatusDown, got2.Status, "g2 的状态不能被 g1 覆盖")

	all, err := s.AllProbeStates(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 2)
}

func TestComboKey_IncludesGroup(t *testing.T) {
	// key 拼接的唯一出口。三处用到同一拼法（UptimeStatsPerCombo 的 key、
	// 看板查找、调度器去重），各写一遍必然漂移。
	assert.Equal(t, "tier1|tier1-g1|m", ComboKey("tier1", "tier1-g1", "m"))
	// 不同分组必须产出不同 key——否则看板会把两个分组的样本混在一起
	assert.NotEqual(t, ComboKey("tier1", "g1", "m"), ComboKey("tier1", "g2", "m"))
}

func TestUptimeStatsPerCombo_KeyIncludesGroup(t *testing.T) {
	// 漏掉 group 会让看板把两个分组的样本混在一起算可用率：一个全好
	// 一个全挂会显示成 50%，而真相是一条线路可用、另一条不可用。
	s := openTestStore(t)
	ctx := context.Background()

	for i := int64(0); i < 2; i++ {
		_, err := s.InsertProbe(ctx, newGroupProbe("tier1", "g1", "m", OutcomeOK, 1000+i))
		require.NoError(t, err)
		_, err = s.InsertProbe(ctx, newGroupProbe("tier1", "g2", "m", OutcomeHTTPError, 1000+i))
		require.NoError(t, err)
	}

	stats, err := s.UptimeStatsPerCombo(ctx, 0)
	require.NoError(t, err)
	require.Len(t, stats, 2)

	g1 := stats[ComboKey("tier1", "g1", "m")]
	g2 := stats[ComboKey("tier1", "g2", "m")]
	assert.Equal(t, 2, g1.Total)
	assert.InDelta(t, 100.0, g1.UptimePercent, 0.01)
	assert.Equal(t, 2, g2.Total)
	assert.InDelta(t, 0.0, g2.UptimePercent, 0.01)
}

func TestUptimeStats_PerGroup(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	_, err := s.InsertProbe(ctx, newGroupProbe("tier1", "g1", "m", OutcomeOK, 1000))
	require.NoError(t, err)
	_, err = s.InsertProbe(ctx, newGroupProbe("tier1", "g2", "m", OutcomeHTTPError, 1000))
	require.NoError(t, err)

	g1, err := s.UptimeStats(ctx, "tier1", "g1", "m", 0)
	require.NoError(t, err)
	assert.Equal(t, 1, g1.Total)
	assert.Equal(t, 1, g1.OKCount)

	g2, err := s.UptimeStats(ctx, "tier1", "g2", "m", 0)
	require.NoError(t, err)
	assert.Equal(t, 1, g2.Total)
	assert.Zero(t, g2.OKCount)
}

func TestUptimeStats_ZeroRowsNoNullScan(t *testing.T) {
	// 回归：窗口内零行时 SUM 返回 NULL，扫进 int 会报
	// "converting NULL to int"。而"没数据"恰恰是最常走到的分支——
	// 新加的模型、刚清理完的库、刚重启的服务都会落在这里。
	s := openTestStore(t)
	st, err := s.UptimeStats(context.Background(), "tier1", "g1", "never-probed", 0)
	require.NoError(t, err)
	assert.Zero(t, st.Total)
	assert.Zero(t, st.UptimePercent)
}

func TestProbesByCombo_FiltersByGroup(t *testing.T) {
	// 详情气泡按三元键取序列。漏掉 group 会让两个分组的同名模型
	// 共用一份探针序列。
	s := openTestStore(t)
	ctx := context.Background()

	_, err := s.InsertProbe(ctx, newGroupProbe("tier1", "g1", "m", OutcomeOK, 1000))
	require.NoError(t, err)
	_, err = s.InsertProbe(ctx, newGroupProbe("tier1", "g2", "m", OutcomeHTTPError, 1001))
	require.NoError(t, err)

	got, err := s.ProbesByCombo(ctx, "tier1", "g1", "m", 20, 0)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "g1", got[0].GroupID)
	assert.Equal(t, OutcomeOK, got[0].Outcome)
}

func TestMigration_ResetRunsOnlyOnce(t *testing.T) {
	// Review Focus 2：每次重启都清空 → 看板在每次部署后变空，而"空"与
	// "冷启动"在 UI 上同形（都是灰色「从未探测」），没人会立刻发现。
	//
	// 这条测试守的是 schema_meta 标记行，不是清空本身。
	path := filepath.Join(t.TempDir(), "probe.db")
	ctx := context.Background()

	s1, err := Open(path)
	require.NoError(t, err)
	_, err = s1.InsertProbe(ctx, newGroupProbe("tier1", "g1", "m", OutcomeOK, 1000))
	require.NoError(t, err)
	require.NoError(t, s1.UpsertProbeState(ctx, &ProbeState{
		TierID: "tier1", GroupID: "g1", Model: "m",
		Status: StatusUp, ChangedAt: 1000, UpdatedAt: 1000}))
	require.NoError(t, s1.Close())

	// 第二次 Open 会重跑 applyMigrations
	s2, err := Open(path)
	require.NoError(t, err)
	defer func() { _ = s2.Close() }()

	latest, err := s2.LatestProbePerCombo(ctx)
	require.NoError(t, err)
	assert.Len(t, latest, 1, "重启不得清空已有探针数据")

	states, err := s2.AllProbeStates(ctx)
	require.NoError(t, err)
	assert.Len(t, states, 1, "重启不得清空已有状态")
}

func TestMigration_FreshDBHasThreePartStateKey(t *testing.T) {
	// 新库直接建三元主键。这条测试的价值在于：如果有人把 DROP/CREATE
	// 写成了只在旧库执行，新库会留着二元主键而所有测试仍然过。
	s := openTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertProbeState(ctx, &ProbeState{
		TierID: "t", GroupID: "a", Model: "m", Status: StatusUp, ChangedAt: 1, UpdatedAt: 1}))
	require.NoError(t, s.UpsertProbeState(ctx, &ProbeState{
		TierID: "t", GroupID: "b", Model: "m", Status: StatusUp, ChangedAt: 1, UpdatedAt: 1}))
	all, err := s.AllProbeStates(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 2, "(t,a,m) 与 (t,b,m) 必须是两行")
}

func TestDeleteProbesBefore_StillOnlyTouchesProbes(t *testing.T) {
	// 沿用：清理只碰 availability_probes。probe_runs 一行不删——那是付费
	// 产生的质量检测历史，删掉不可恢复。
	s := openTestStore(t)
	ctx := context.Background()

	_, err := s.InsertProbe(ctx, newGroupProbe("tier1", "g1", "m", OutcomeOK, 1000))
	require.NoError(t, err)
	_, err = s.InsertProbe(ctx, newGroupProbe("tier1", "g1", "m", OutcomeOK, 5000))
	require.NoError(t, err)
	runID := seedRun(t, s, "tier1", "m", DepthDeep, 1000, 95)

	n, err := s.DeleteProbesBefore(ctx, 3000)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	run, err := s.RunByID(ctx, runID)
	require.NoError(t, err)
	assert.NotNil(t, run, "质量检测记录不得被探针清理波及")
}
