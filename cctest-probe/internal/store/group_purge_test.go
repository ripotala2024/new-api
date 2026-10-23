package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedGroupData 给两个分组各写一条探针与一条状态，用于验证清除的边界。
func seedGroupData(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()

	for _, g := range []string{"tier1-g1", "tier1-g2"} {
		_, err := s.InsertProbe(ctx, newGroupProbe("tier1", g, "gpt-6.1-sol", OutcomeOK, 1000))
		require.NoError(t, err)
		_, err = s.InsertProbe(ctx, newGroupProbe("tier1", g, "gpt-6.1-sol", OutcomeHTTPError, 2000))
		require.NoError(t, err)
		require.NoError(t, s.UpsertProbeState(ctx, &ProbeState{
			TierID: "tier1", GroupID: g, Model: "gpt-6.1-sol",
			Status: StatusDown, ConsecutiveFails: 2, ChangedAt: 2000, UpdatedAt: 2000,
		}))
	}
}

func TestDeleteGroupData_RemovesProbesAndStateForThatGroupOnly(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedGroupData(t, s)

	deleted, err := s.DeleteGroupData(ctx, "tier1", "tier1-g1")
	require.NoError(t, err)
	assert.EqualValues(t, 2, deleted, "返回的是探针记录条数")

	// 两张表都要清：只删 probes 会留下孤儿 state 行，看板据此显示一个
	// 永不更新的旧状态而没有任何历史能解释它。
	probes, err := s.ProbesByCombo(ctx, "tier1", "tier1-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	assert.Empty(t, probes)

	st, err := s.ProbeState(ctx, "tier1", "tier1-g1", "gpt-6.1-sol")
	require.NoError(t, err)
	assert.Nil(t, st, "状态行必须一并删除")

	// 另一个分组毫发无损——这是清除粒度的全部意义。
	probes, err = s.ProbesByCombo(ctx, "tier1", "tier1-g2", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	assert.Len(t, probes, 2)

	st, err = s.ProbeState(ctx, "tier1", "tier1-g2", "gpt-6.1-sol")
	require.NoError(t, err)
	require.NotNil(t, st)
	assert.Equal(t, StatusDown, st.Status)
}

func TestDeleteGroupData_WrongTierDeletesNothing(t *testing.T) {
	// 归属对不上时不能误删：group_id 虽然全局唯一，但按 (tier, group)
	// 删是与 ComboKey 一致的键形状，而调用方传错档位应当得到 0 而不是
	// 把另一条线路的数据抹掉。
	s := openTestStore(t)
	seedGroupData(t, s)

	deleted, err := s.DeleteGroupData(context.Background(), "tier2", "tier1-g1")
	require.NoError(t, err)
	assert.Zero(t, deleted)

	probes, err := s.ProbesByCombo(context.Background(), "tier1", "tier1-g1", "gpt-6.1-sol", 10, 0)
	require.NoError(t, err)
	assert.Len(t, probes, 2)
}

func TestDeleteGroupData_NoDataIsNotAnError(t *testing.T) {
	// 从未探测过的线路也要能清：管理员分不清"没数据"与"清不掉"，
	// 报错只会让人以为操作失败而反复点。
	s := openTestStore(t)

	deleted, err := s.DeleteGroupData(context.Background(), "tier1", "tier1-g9")
	require.NoError(t, err)
	assert.Zero(t, deleted)
}

func TestDeleteGroupData_LeavesQualityRunsIntact(t *testing.T) {
	// 质量检测历史是付费产生的，删掉不可恢复。清除一条线路的可用性数据
	// 绝不能碰 probe_runs。
	s := openTestStore(t)
	ctx := context.Background()
	seedGroupData(t, s)

	_, err := s.CreateRun(ctx, newRun("tier1", "gpt-6.1-sol", DepthDeep))
	require.NoError(t, err)

	_, err = s.DeleteGroupData(ctx, "tier1", "tier1-g1")
	require.NoError(t, err)

	runs, err := s.AllRuns(ctx, 10, 0, 0)
	require.NoError(t, err)
	assert.Len(t, runs, 1, "质量检测历史不得受影响")
}
