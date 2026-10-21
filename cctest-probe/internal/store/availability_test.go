package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testGroupID 是既有测试统一使用的分组。
//
// 这些测试测的是探针记录与状态的读写语义，不是分组隔离——后者由
// avail_group_test.go 专门覆盖。统一一个分组让它们的断言保持原样。
const testGroupID = "g1"

// newProbe 构造一条待写入的探针记录。
func newProbe(tier, model string, outcome string, at int64) *Probe {
	return &Probe{
		TierID:    tier,
		GroupID:   testGroupID,
		Model:     model,
		Provider:  "codex",
		Outcome:   outcome,
		ProbedAt:  at,
		LatencyMs: 120,
		Source:    ProbeSourceScheduled,
	}
}

func TestInsertProbe_RoundTrip(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	p := newProbe("tier1", "gpt-6.1-sol", OutcomeOK, 1000)
	p.HTTPStatus = 200
	id, err := s.InsertProbe(ctx, p)
	require.NoError(t, err)
	require.Positive(t, id)

	got, err := s.ProbeByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "tier1", got.TierID)
	assert.Equal(t, "gpt-6.1-sol", got.Model)
	assert.Equal(t, "codex", got.Provider)
	assert.Equal(t, OutcomeOK, got.Outcome)
	assert.Equal(t, 200, got.HTTPStatus)
	assert.Equal(t, int64(120), got.LatencyMs)
	assert.Equal(t, int64(1000), got.ProbedAt)
	assert.Equal(t, ProbeSourceScheduled, got.Source)
}

func TestInsertProbe_AcceptsUnknownOutcome(t *testing.T) {
	// outcome 不加 CHECK 约束：加了约束意味着将来新增一种判定时写入失败，
	// 等于丢掉一次已发生的探测结果。与 probe_runs.verdict_key 同理。
	s := openTestStore(t)
	p := newProbe("tier1", "gpt-6.1-sol", "some_future_outcome", 1000)
	id, err := s.InsertProbe(context.Background(), p)
	require.NoError(t, err)
	got, err := s.ProbeByID(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, "some_future_outcome", got.Outcome)
}

func TestLatestProbePerCombo(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// 同一组合三条，取最新那条。
	_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, 1000))
	require.NoError(t, err)
	_, err = s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeHTTPError, 3000))
	require.NoError(t, err)
	_, err = s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, 2000))
	require.NoError(t, err)
	// 另一组合一条。
	_, err = s.InsertProbe(ctx, newProbe("tier2", "claude-opus-5-5", OutcomeOK, 1500))
	require.NoError(t, err)

	got, err := s.LatestProbePerCombo(ctx)
	require.NoError(t, err)
	require.Len(t, got, 2)

	byCombo := map[string]Probe{}
	for _, p := range got {
		byCombo[p.TierID+"/"+p.Model] = p
	}
	assert.Equal(t, int64(3000), byCombo["tier1/gpt-6.1-sol"].ProbedAt)
	assert.Equal(t, OutcomeHTTPError, byCombo["tier1/gpt-6.1-sol"].Outcome)
	assert.Equal(t, int64(1500), byCombo["tier2/claude-opus-5-5"].ProbedAt)
}

func TestProbesByCombo_OrderAndLimit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, at := range []int64{1000, 2000, 3000, 4000} {
		_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, at))
		require.NoError(t, err)
	}
	// 干扰项：另一组合不该出现在结果里。
	_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-5.6-sol", OutcomeOK, 5000))
	require.NoError(t, err)

	got, err := s.ProbesByCombo(ctx, "tier1", testGroupID, "gpt-6.1-sol", 2, 0)
	require.NoError(t, err)
	require.Len(t, got, 2)
	// 倒序：最新的在前。
	assert.Equal(t, int64(4000), got[0].ProbedAt)
	assert.Equal(t, int64(3000), got[1].ProbedAt)
}

func TestProbesByCombo_NotBeforeFilter(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, at := range []int64{1000, 2000, 3000} {
		_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, at))
		require.NoError(t, err)
	}
	got, err := s.ProbesByCombo(ctx, "tier1", testGroupID, "gpt-6.1-sol", 100, 2000)
	require.NoError(t, err)
	require.Len(t, got, 2, "notBefore 应为闭区间下界")
	assert.Equal(t, int64(3000), got[0].ProbedAt)
	assert.Equal(t, int64(2000), got[1].ProbedAt)
}

func TestUptimeStats(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// 4 次成功 + 1 次目标站失败 → 80%。
	for _, at := range []int64{1000, 2000, 3000, 4000} {
		_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, at))
		require.NoError(t, err)
	}
	_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeHTTPError, 5000))
	require.NoError(t, err)

	st, err := s.UptimeStats(ctx, "tier1", testGroupID, "gpt-6.1-sol", 0)
	require.NoError(t, err)
	assert.Equal(t, 5, st.Total)
	assert.Equal(t, 4, st.OKCount)
	assert.InDelta(t, 80.0, st.UptimePercent, 0.001)
}

func TestUptimeStats_ExcludesProbeSideRounds(t *testing.T) {
	// 探针侧异常轮不计入客户看到的可用率：那是我们自己的网络问题，
	// 算成"不可用"会凭空抹黑自己的服务质量。
	//
	// 排除判据是 round_verdict 而非 outcome——见下一条测试。
	s := openTestStore(t)
	ctx := context.Background()

	_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, 1000))
	require.NoError(t, err)
	ps := newProbe("tier1", "gpt-6.1-sol", OutcomeTransportError, 2000)
	ps.RoundVerdict = RoundProbeSide
	_, err = s.InsertProbe(ctx, ps)
	require.NoError(t, err)

	st, err := s.UptimeStats(ctx, "tier1", testGroupID, "gpt-6.1-sol", 0)
	require.NoError(t, err)
	assert.Equal(t, 1, st.Total, "探针侧异常轮不计入分母")
	assert.Equal(t, 1, st.OKCount)
	assert.InDelta(t, 100.0, st.UptimePercent, 0.001)
	assert.Equal(t, 1, st.ProbeSideCount, "但要单独计数，让运维看见探针自身的健康")
}

func TestUptimeStats_CountsTransportErrorInNormalRound(t *testing.T) {
	// 正常轮里的 transport_error **要**进分母：客户此刻确实连不上，
	// 这正是可用率要反映的东西。
	//
	// 这条与上一条配对，守的是整条修复的核心区分：排除的是「轮」，
	// 不是「结果类型」。按 outcome 排除会让目标站连不上这一整类故障
	// 永久不进分母，可用率显示 100% 而服务其实是挂的。
	s := openTestStore(t)
	ctx := context.Background()

	_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, 1000))
	require.NoError(t, err)
	// round_verdict 为空 = 正常轮。
	_, err = s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeTransportError, 2000))
	require.NoError(t, err)

	st, err := s.UptimeStats(ctx, "tier1", testGroupID, "gpt-6.1-sol", 0)
	require.NoError(t, err)
	assert.Equal(t, 2, st.Total, "正常轮的连不上要进分母")
	assert.Equal(t, 1, st.OKCount)
	assert.InDelta(t, 50.0, st.UptimePercent, 0.001)
	assert.Zero(t, st.ProbeSideCount)
}

func TestUptimeStats_NoDataIsNotZeroPercent(t *testing.T) {
	// 没有任何探针记录时，可用率不该是 0%——那会在页面上显示成"全挂"。
	// 用 Total=0 让调用方区分"没数据"与"真的 0%"。
	s := openTestStore(t)
	st, err := s.UptimeStats(context.Background(), "tier1", testGroupID, "nonexistent", 0)
	require.NoError(t, err)
	assert.Zero(t, st.Total)
	assert.Zero(t, st.OKCount)
}

func TestDeleteProbesBefore(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, at := range []int64{1000, 2000, 3000} {
		_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, at))
		require.NoError(t, err)
	}

	n, err := s.DeleteProbesBefore(ctx, 2500)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)

	left, err := s.ProbesByCombo(ctx, "tier1", testGroupID, "gpt-6.1-sol", 100, 0)
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, int64(3000), left[0].ProbedAt)
}

func TestDeleteProbesBefore_LeavesProbeRunsUntouched(t *testing.T) {
	// 这条必须有：清理任务写错表名的代价不可逆——质量检测历史是付费产生的，
	// 删掉就没了，而探针数据删了下一分钟就重新攒上。
	s := openTestStore(t)
	ctx := context.Background()

	runID, err := s.CreateRun(ctx, newRun("tier1", "gpt-6.1-sol", DepthDeep))
	require.NoError(t, err)
	_, err = s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, 1000))
	require.NoError(t, err)

	_, err = s.DeleteProbesBefore(ctx, 9999)
	require.NoError(t, err)

	run, err := s.RunByID(ctx, runID)
	require.NoError(t, err)
	require.NotNil(t, run, "probe_runs 一行不少")
	assert.Equal(t, "tier1", run.TierID)
}

func TestDeleteProbesBefore_ZeroCutoffDeletesNothing(t *testing.T) {
	// retention_days <= 0 时调用方会传 cutoff 0，此时不该删任何东西。
	s := openTestStore(t)
	ctx := context.Background()
	_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, 1000))
	require.NoError(t, err)

	n, err := s.DeleteProbesBefore(ctx, 0)
	require.NoError(t, err)
	assert.Zero(t, n)

	left, err := s.ProbesByCombo(ctx, "tier1", testGroupID, "gpt-6.1-sol", 100, 0)
	require.NoError(t, err)
	assert.Len(t, left, 1)
}

func TestProbeStateRoundTrip(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// 初始无状态。
	st, err := s.ProbeState(ctx, "tier1", testGroupID, "gpt-6.1-sol")
	require.NoError(t, err)
	assert.Nil(t, st, "没探测过的组合没有状态")

	require.NoError(t, s.UpsertProbeState(ctx, &ProbeState{TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol",
		Status: StatusUp, ConsecutiveFails: 0, ConsecutiveOKs: 3,
		ChangedAt: 1000, UpdatedAt: 1000,
	}))

	st, err = s.ProbeState(ctx, "tier1", testGroupID, "gpt-6.1-sol")
	require.NoError(t, err)
	require.NotNil(t, st)
	assert.Equal(t, StatusUp, st.Status)
	assert.Equal(t, 3, st.ConsecutiveOKs)
	assert.Equal(t, int64(1000), st.ChangedAt)
}

func TestUpsertProbeState_OverwritesSameCombo(t *testing.T) {
	// 状态是"当前值"，一个组合只该有一行。写成追加会让读取时拿到旧状态。
	s := openTestStore(t)
	ctx := context.Background()

	require.NoError(t, s.UpsertProbeState(ctx, &ProbeState{TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol", Status: StatusUp,
		ConsecutiveOKs: 1, ChangedAt: 1000, UpdatedAt: 1000,
	}))
	require.NoError(t, s.UpsertProbeState(ctx, &ProbeState{TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol", Status: StatusDown,
		ConsecutiveFails: 2, ChangedAt: 2000, UpdatedAt: 2000,
	}))

	st, err := s.ProbeState(ctx, "tier1", testGroupID, "gpt-6.1-sol")
	require.NoError(t, err)
	assert.Equal(t, StatusDown, st.Status)
	assert.Equal(t, 2, st.ConsecutiveFails)
	assert.Equal(t, 0, st.ConsecutiveOKs)
	assert.Equal(t, int64(2000), st.ChangedAt)

	all, err := s.AllProbeStates(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 1, "同一组合只该有一行")
}

func TestAllProbeStates(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertProbeState(ctx, &ProbeState{TierID: "tier1", GroupID: testGroupID, Model: "gpt-6.1-sol", Status: StatusUp, ChangedAt: 1000, UpdatedAt: 1000}))
	require.NoError(t, s.UpsertProbeState(ctx, &ProbeState{TierID: "tier2", GroupID: testGroupID, Model: "claude-opus-5-5", Status: StatusDown, ChangedAt: 2000, UpdatedAt: 2000}))

	all, err := s.AllProbeStates(ctx)
	require.NoError(t, err)
	require.Len(t, all, 2)
}

func TestProbeSourceManualIsPersisted(t *testing.T) {
	// 手工探针与定时探针都入库且都计入状态机（spec §7.1.1），但要能区分
	// 来源——排障时需要知道某条记录是人点出来的还是自己跑的。
	s := openTestStore(t)
	ctx := context.Background()
	p := newProbe("tier1", "gpt-6.1-sol", OutcomeOK, 1000)
	p.Source = ProbeSourceManual
	id, err := s.InsertProbe(ctx, p)
	require.NoError(t, err)

	got, err := s.ProbeByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, ProbeSourceManual, got.Source)
}

func TestInsertProbe_StoresErrorMessage(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	p := newProbe("tier1", "gpt-6.1-sol", OutcomeHTTPError, 1000)
	p.HTTPStatus = 503
	p.ErrorMessage = "no available channel for model"
	id, err := s.InsertProbe(ctx, p)
	require.NoError(t, err)

	got, err := s.ProbeByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "no available channel for model", got.ErrorMessage)
	assert.Equal(t, 503, got.HTTPStatus)
}

func TestUptimeStatsPerCombo_MatchesSingleQuery(t *testing.T) {
	// 批量与单个必须同口径：两套 SQL 分别演化会让看板与详情页显示
	// 不同的可用率，而那种不一致极难被发现。
	s := openTestStore(t)
	ctx := context.Background()

	seed := []struct {
		tier, model, outcome, verdict string
		at                            int64
	}{
		{"tier1", "gpt-6.1-sol", OutcomeOK, "", 1000},
		{"tier1", "gpt-6.1-sol", OutcomeHTTPError, "", 2000},
		{"tier1", "gpt-6.1-sol", OutcomeTransportError, "", 3000},
		{"tier1", "gpt-6.1-sol", OutcomeTransportError, RoundProbeSide, 4000},
		{"tier2", "claude-opus-5-5", OutcomeOK, "", 1500},
		{"tier2", "claude-opus-5-5", OutcomeOK, "", 2500},
	}
	for _, sd := range seed {
		p := newProbe(sd.tier, sd.model, sd.outcome, sd.at)
		p.RoundVerdict = sd.verdict
		_, err := s.InsertProbe(ctx, p)
		require.NoError(t, err)
	}

	batch, err := s.UptimeStatsPerCombo(ctx, 0)
	require.NoError(t, err)
	require.Len(t, batch, 2)

	for _, combo := range []struct{ tier, model string }{
		{"tier1", "gpt-6.1-sol"},
		{"tier2", "claude-opus-5-5"},
	} {
		single, err := s.UptimeStats(ctx, combo.tier, testGroupID, combo.model, 0)
		require.NoError(t, err)
		got := batch[ComboKey(combo.tier, testGroupID, combo.model)]
		assert.Equal(t, single, got, "%s/%s 两种查询口径必须一致", combo.tier, combo.model)
	}

	// 具体数值：tier1 有 3 条正常轮（1 OK + 2 失败）+ 1 条探针侧。
	t1 := batch[ComboKey("tier1", testGroupID, "gpt-6.1-sol")]
	assert.Equal(t, 3, t1.Total)
	assert.Equal(t, 1, t1.OKCount)
	assert.Equal(t, 1, t1.ProbeSideCount)
	assert.InDelta(t, 33.33, t1.UptimePercent, 0.01)
}

func TestUptimeStatsPerCombo_NeverProbedComboAbsent(t *testing.T) {
	// 没有记录的组合不出现在 map 里，调用方取零值即"没数据"。
	// 这样端点不必为每个配置组合都查一次。
	s := openTestStore(t)
	batch, err := s.UptimeStatsPerCombo(context.Background(), 0)
	require.NoError(t, err)
	assert.Empty(t, batch)

	zero := batch["tier1|never-probed"]
	assert.Zero(t, zero.Total, "零值即没数据")
}

func TestUptimeStatsPerCombo_HonorsWindow(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, at := range []int64{1000, 5000} {
		_, err := s.InsertProbe(ctx, newProbe("tier1", "gpt-6.1-sol", OutcomeOK, at))
		require.NoError(t, err)
	}
	batch, err := s.UptimeStatsPerCombo(ctx, 3000)
	require.NoError(t, err)
	assert.Equal(t, 1, batch[ComboKey("tier1", testGroupID, "gpt-6.1-sol")].Total, "窗口外的样本不计入")
}
