package availability

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// 这组测试守的是与现有测试**相反**方向的契约。
//
// 原有测试全在守「探针侧异常不要误报成故障」，一条都没守「目标站真挂了
// 要报故障」。结果是 transport_error 被无条件豁免，IsProbeSideRound 的
// 返回值成了死代码——整站连不上时看板显示「从未探测」，而那正是本功能
// 存在的理由（spec §1）。
//
// 判据必须是**轮级**的（spec §3.2.1），不是 outcome 级的。

func TestMixedRound_LoneUnreachableComboGoesDown(t *testing.T) {
	// 一个组合连不上、一个好着：网络明显是通的，那个连不上的模型
	// 是真问题。spec §3.2.1 原话「单个组合的 transport_error 仍然算
	// 目标站失败——只有某个模型连不上，那是真问题」。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeTransportError, ErrorMessage: "dial refused"}
	env.exec.byModel["gpt-6-astra"] = Result{Outcome: OutcomeOK, HTTPStatus: 200}

	for i := 0; i < 2; i++ {
		require.NoError(t, env.sched.RunRound(context.Background(),
			env.snap.Cfg.Availability.Groups, int64(1000+i*300), store.ProbeSourceScheduled))
	}

	st, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol")
	require.NoError(t, err)
	require.NotNil(t, st)
	assert.Equal(t, store.StatusDown, st.Status, "网络通而此模型连不上 → 真故障")
	assert.Equal(t, 2, st.ConsecutiveFails)

	// 好着的那个走向 up，互不影响。
	okState, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6-astra")
	require.NoError(t, err)
	assert.Equal(t, store.StatusUp, okState.Status)
}

func TestMixedRound_UnreachableComboCountsInUptime(t *testing.T) {
	// 正常轮里的 transport_error 要进可用率分母：客户确实用不了。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeTransportError}
	env.exec.byModel["gpt-6-astra"] = Result{Outcome: OutcomeOK, HTTPStatus: 200}

	require.NoError(t, env.sched.RunRound(context.Background(),
		env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	stats, err := env.st.UptimeStats(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 0)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Total, "正常轮的失败要计入分母")
	assert.Equal(t, 0, stats.OKCount)
	assert.Zero(t, stats.ProbeSideCount, "不是探针侧失败")
	assert.InDelta(t, 0.0, stats.UptimePercent, 0.001)
}

func TestSingleComboRound_UnreachableGoesDown(t *testing.T) {
	// spec §3.2.1 的单组合边界：只配一个模型时无法区分「我们网络挂了」
	// 与「这个模型连不上」，此时按目标站失败处理。
	//
	// 缺这条会让单组合配置**永远不标红**——spec 原文点名了这个失效模式。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	}))
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeTransportError}

	for i := 0; i < 2; i++ {
		require.NoError(t, env.sched.RunRound(context.Background(),
			env.snap.Cfg.Availability.Groups, int64(1000+i*300), store.ProbeSourceScheduled))
	}

	st, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol")
	require.NoError(t, err)
	require.NotNil(t, st)
	assert.Equal(t, store.StatusDown, st.Status)

	stats, err := env.st.UptimeStats(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 0)
	require.NoError(t, err)
	assert.Equal(t, 2, stats.Total, "单组合轮不算探针侧，要进分母")
}

func TestProbeSideRound_DoesNotCountAsFailure(t *testing.T) {
	// 反向：>= 2 组合全部连不上 → 探针侧异常，不计连败、不进分母。
	// 这是原有行为，修复不能把它改坏。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	for _, m := range []string{"gpt-6.1-sol", "gpt-6-astra"} {
		env.exec.byModel[m] = Result{Outcome: OutcomeTransportError}
	}

	for i := 0; i < 5; i++ {
		require.NoError(t, env.sched.RunRound(context.Background(),
			env.snap.Cfg.Availability.Groups, int64(1000+i*300), store.ProbeSourceScheduled))
	}

	st, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol")
	require.NoError(t, err)
	assert.NotEqual(t, store.StatusDown, st.Status, "探针侧异常不标红")
	assert.Zero(t, st.ConsecutiveFails)

	stats, err := env.st.UptimeStats(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 0)
	require.NoError(t, err)
	assert.Zero(t, stats.Total, "探针侧样本不进分母")
	assert.Equal(t, 5, stats.ProbeSideCount)
}

func TestProbeSideRound_PersistsRoundVerdict(t *testing.T) {
	// round_verdict 必须落库：它是「这次失败是我们的还是他们的」的唯一
	// 依据，不存就无法在历史数据上回答这个问题，公开面归并也失去依据。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	for _, m := range []string{"gpt-6.1-sol", "gpt-6-astra"} {
		env.exec.byModel[m] = Result{Outcome: OutcomeTransportError}
	}
	require.NoError(t, env.sched.RunRound(context.Background(),
		env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	probes, err := env.st.ProbesByCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	require.Len(t, probes, 1)
	assert.Equal(t, store.RoundProbeSide, probes[0].RoundVerdict)
	// outcome 仍按实际落库——留痕要如实。
	assert.Equal(t, store.OutcomeTransportError, probes[0].Outcome)
}

func TestNormalRound_LeavesRoundVerdictEmpty(t *testing.T) {
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeTransportError}
	env.exec.byModel["gpt-6-astra"] = Result{Outcome: OutcomeOK, HTTPStatus: 200}
	require.NoError(t, env.sched.RunRound(context.Background(),
		env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	probes, err := env.st.ProbesByCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	require.Len(t, probes, 1)
	assert.Empty(t, probes[0].RoundVerdict, "正常轮的 round_verdict 为空串")
}

func TestManualProbe_IsNeverProbeSide(t *testing.T) {
	// 手工单探是单组合，不适用同轮判定：连不上就是连不上。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.exec.byModel["gpt-6.1-sol"] = Result{Outcome: OutcomeTransportError}

	// 两次之间要跨过去重窗口，否则第二次会被正常拦下。
	clock := int64(1000)
	env.sched.now = func() int64 { return clock }
	for i := 0; i < 2; i++ {
		require.NoError(t, env.sched.ProbeCombo(context.Background(),
			"tier1", "tier1-g1", "gpt-6.1-sol", clock))
		clock += int64(dedupeWindow.Seconds()) + 1
	}

	st, err := env.st.ProbeState(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol")
	require.NoError(t, err)
	assert.Equal(t, store.StatusDown, st.Status, "手工探针连不上要如实报故障")
}

func TestApplyProbe_TransportErrorCountsWhenNotProbeSide(t *testing.T) {
	// 状态机层面：probeSide=false 时 transport_error 算目标站失败。
	st := ApplyProbe(nil, OutcomeTransportError, 1000, false, 2, 2)
	assert.Equal(t, 1, st.ConsecutiveFails)

	st = ApplyProbe(&st, OutcomeTransportError, 2000, false, 2, 2)
	assert.Equal(t, 2, st.ConsecutiveFails)
	assert.Equal(t, StatusDown, st.Status)
}

func TestApplyProbe_ProbeSideSkipsEntirely(t *testing.T) {
	// probeSide=true 时跳过：不计失败、不打断连胜、只更新 UpdatedAt。
	prev := ProbeState{Status: StatusUp, ConsecutiveOKs: 5, ChangedAt: 1000, UpdatedAt: 1000}
	next := ApplyProbe(&prev, OutcomeTransportError, 2000, true, 2, 2)

	assert.Equal(t, StatusUp, next.Status)
	assert.Zero(t, next.ConsecutiveFails)
	assert.Equal(t, 5, next.ConsecutiveOKs, "不打断连胜——没有新的目标站信息")
	assert.Equal(t, int64(1000), next.ChangedAt)
	assert.Equal(t, int64(2000), next.UpdatedAt, "但确实探过了")
}

func TestApplyProbe_ProbeSideCannotWashAwayDown(t *testing.T) {
	prev := ProbeState{Status: StatusDown, ConsecutiveFails: 3, ChangedAt: 1000, UpdatedAt: 1000}
	st := prev
	for i := 0; i < 5; i++ {
		st = ApplyProbe(&st, OutcomeTransportError, int64(2000+i*300), true, 2, 2)
	}
	assert.Equal(t, StatusDown, st.Status)
	assert.Equal(t, 3, st.ConsecutiveFails)
}

func TestProbeCombo_DedupeWindow(t *testing.T) {
	// 并发闸门只限制同时在飞数，不限制总量——连点 20 次就是 20 次真实
	// 计费请求（spec §2.4.1）。spec §7.3 原话「但仍要有」。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	}))
	clock := int64(1000)
	env.sched.now = func() int64 { return clock }

	require.NoError(t, env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", clock))
	require.Equal(t, 1, env.exec.callCount())

	err := env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", clock)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrTriggerTooSoon)
	assert.Equal(t, 1, env.exec.callCount(), "窗口内不该发出第二次请求")

	// 窗口外放行。
	clock += int64(dedupeWindow.Seconds()) + 1
	require.NoError(t, env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", clock))
	assert.Equal(t, 2, env.exec.callCount())
}

func TestProbeCombo_DedupeIsPerCombo(t *testing.T) {
	// 探了 A 不该挡住 B：它们是不同的观测对象。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.sched.now = func() int64 { return 1000 }

	require.NoError(t, env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 1000))
	require.NoError(t, env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6-astra", 1000))
	assert.Equal(t, 2, env.exec.callCount())
}

func TestProbeCombo_InvalidComboDoesNotConsumeWindow(t *testing.T) {
	// 打错组合名不该把正确的那次也挡住——去重在校验之后。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	}))
	env.sched.now = func() int64 { return 1000 }

	require.Error(t, env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "typo-model", 1000))
	require.NoError(t, env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 1000))
	assert.Equal(t, 1, env.exec.callCount())
}

func TestProbeAll_DedupeWindowSeparateFromCombo(t *testing.T) {
	// 全探与单组合各自一个窗口：全探刚跑完不该挡住对某个组合的复查。
	env := newSchedEnv(t, availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol", "gpt-6-astra"}},
	}))
	env.sched.now = func() int64 { return 1000 }

	require.NoError(t, env.sched.ProbeAll(context.Background(), 1000))
	require.Equal(t, 2, env.exec.callCount())

	err := env.sched.ProbeAll(context.Background(), 1000)
	assert.ErrorIs(t, err, ErrTriggerTooSoon, "全探窗口内重复要被拦")

	// 单组合不受全探窗口影响。
	require.NoError(t, env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 1000))
	assert.Equal(t, 3, env.exec.callCount())
}

func TestManualTriggers_RejectedWhenDisabled(t *testing.T) {
	// 三个入口语义统一：总开关关掉后手工触发也不发请求，且明确报错
	// 而非静默成功——管理员点了按钮就该得到一个答案。
	cfg := availTestCfg([]config.Group{
		{ID: "tier1" + "-g1", Tier: "tier1", Name: "G1", SK: "sk-x", Models: []string{"gpt-6.1-sol"}},
	})
	cfg.Availability.Enabled = false
	env := newSchedEnv(t, cfg)

	err := env.sched.ProbeCombo(context.Background(), "tier1", "tier1"+"-g1", "gpt-6.1-sol", 1000)
	assert.ErrorIs(t, err, ErrAvailabilityDisabled)

	err = env.sched.ProbeAll(context.Background(), 1000)
	assert.ErrorIs(t, err, ErrAvailabilityDisabled)

	assert.Zero(t, env.exec.callCount(), "停用时一个请求都不该发")
}
