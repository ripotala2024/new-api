package availability

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// 停用线路在派发侧的契约。核心是一件在页面上看不出来的事：停用之后不能
// 再有任何请求带着这条线路的 sk 打到上游——而三条触发入口（定时 Tick、
// 一键全探、单组合手工）各自判一遍必然漏掉一条。

// disableTestGroups 是一停一开的两条线路，同档位。
func disableTestGroups() []config.Group {
	return []config.Group{
		{ID: "tier1-g1", Tier: "tier1", Name: "G1", SK: "sk-a",
			Models: []string{"gpt-6.1-sol"}, Disabled: true},
		{ID: "tier1-g2", Tier: "tier1", Name: "G2", SK: "sk-b",
			Models: []string{"gpt-6.1-sol"}},
	}
}

func TestRunRound_SkipsDisabledGroups(t *testing.T) {
	env := newSchedEnv(t, availTestCfg(disableTestGroups()))

	// 刻意传入含停用分组的完整列表：过滤必须发生在 probeAll 里，而不是
	// 依赖调用方先筛一遍。
	require.NoError(t, env.sched.RunRound(context.Background(),
		env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))

	env.exec.mu.Lock()
	calls := append([]string(nil), env.exec.calls...)
	env.exec.mu.Unlock()
	assert.Equal(t, []string{"tier1-g2/gpt-6.1-sol"}, calls,
		"停用的线路一个探针都不该发")

	// 不落库也同样要紧：留下一条停用后的记录会让看板显示它还在更新。
	states, err := env.st.AllProbeStates(context.Background())
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, "tier1-g2", states[0].GroupID)
}

func TestRunRound_AllGroupsDisabledYieldsNoProbes(t *testing.T) {
	groups := disableTestGroups()
	groups[1].Disabled = true
	env := newSchedEnv(t, availTestCfg(groups))

	require.NoError(t, env.sched.RunRound(context.Background(),
		env.snap.Cfg.Availability.Groups, 1000, store.ProbeSourceScheduled))
	assert.Zero(t, env.exec.callCount())
}

func TestTick_SkipsDisabledGroups(t *testing.T) {
	// 定时路径与 RunRound 共用 probeAll，但到点判定按档位：一个档位里
	// 只剩停用线路时，不能因为"该档到点了"就把它们派出去。
	env := newSchedEnv(t, availTestCfg(disableTestGroups()))

	// 00:05 是默认 */5 节奏的触发点，两条线路同属 tier1，整档到点。
	require.NoError(t, env.sched.Tick(context.Background(),
		time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)))

	env.exec.mu.Lock()
	calls := append([]string(nil), env.exec.calls...)
	env.exec.mu.Unlock()
	assert.Equal(t, []string{"tier1-g2/gpt-6.1-sol"}, calls)
}

func TestProbeAll_SkipsDisabledGroups(t *testing.T) {
	env := newSchedEnv(t, availTestCfg(disableTestGroups()))

	require.NoError(t, env.sched.ProbeAll(context.Background(), 1000))

	env.exec.mu.Lock()
	calls := append([]string(nil), env.exec.calls...)
	env.exec.mu.Unlock()
	assert.Equal(t, []string{"tier1-g2/gpt-6.1-sol"}, calls,
		"一键全探同样只覆盖在跑的线路")
}

func TestProbeCombo_RejectsDisabledGroup(t *testing.T) {
	// 手工触发必须明确报错而非静默成功：停用后 sk 可能已被回收，真发出去
	// 只会换来一串 401；而静默成功会让管理员以为这条线路还在被监控。
	env := newSchedEnv(t, availTestCfg(disableTestGroups()))

	err := env.sched.ProbeCombo(context.Background(), "tier1", "tier1-g1", "gpt-6.1-sol", 1000)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrGroupDisabled,
		"要能与总开关关闭区分开：两者的修复动作不同")
	assert.Zero(t, env.exec.callCount(), "被拒的触发不得发出请求")

	// 同档位未停用的线路照常可探，确认拒绝的粒度是分组而非整档。
	require.NoError(t, env.sched.ProbeCombo(
		context.Background(), "tier1", "tier1-g2", "gpt-6.1-sol", 1000))
	assert.Equal(t, 1, env.exec.callCount())
}

func TestProbeCombo_DisabledRejectionDoesNotConsumeDedupeWindow(t *testing.T) {
	// 被拒的触发不该占用去重窗口：否则在页面上把线路开回来之后，第一次
	// 手工探测会被自己刚才那次失败挡住 10 秒，而错误信息说的是"刚触发过"。
	groups := disableTestGroups()
	env := newSchedEnv(t, availTestCfg(groups))

	require.Error(t, env.sched.ProbeCombo(
		context.Background(), "tier1", "tier1-g1", "gpt-6.1-sol", 1000))

	// 换一份已启用该线路的快照，模拟管理员在配置页开回来。
	enabled := disableTestGroups()
	enabled[0].Disabled = false
	env.sched.live = staticSource{settings.Static(availTestCfg(enabled))}

	require.NoError(t, env.sched.ProbeCombo(
		context.Background(), "tier1", "tier1-g1", "gpt-6.1-sol", 2000),
		"启用后第一次触发不应被上一次被拒的尝试挡住")
}
