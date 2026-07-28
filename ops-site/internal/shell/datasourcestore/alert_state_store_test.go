package datasourcestore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAlertStateCRUD 验证告警收敛状态的完整读写生命周期：
// 无记录 → Upsert 建行 → 覆盖更新 → Ack 全站置位 → Delete 重置。
func TestAlertStateCRUD(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// 无记录
	_, ok, err := s.GetAlertState(ctx, 1, "balance")
	require.NoError(t, err)
	assert.False(t, ok)

	// Upsert 后读回
	st := AlertState{TargetID: 1, AlertType: "balance", FirstAt: 100, LastAt: 100, SentCount: 1}
	require.NoError(t, s.UpsertAlertState(ctx, st))
	got, ok, err := s.GetAlertState(ctx, 1, "balance")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, st, got)

	// Upsert 覆盖更新（同主键整行覆盖）
	st.SentCount = 2
	st.LastAt = 400
	require.NoError(t, s.UpsertAlertState(ctx, st))
	got, _, err = s.GetAlertState(ctx, 1, "balance")
	require.NoError(t, err)
	assert.Equal(t, 2, got.SentCount)
	assert.Equal(t, int64(400), got.LastAt)

	// Ack 置位（同站点全部类型），不同站点不受影响
	require.NoError(t, s.UpsertAlertState(ctx, AlertState{TargetID: 1, AlertType: "captcha", FirstAt: 1, LastAt: 1, SentCount: 1}))
	require.NoError(t, s.UpsertAlertState(ctx, AlertState{TargetID: 2, AlertType: "balance", FirstAt: 1, LastAt: 1, SentCount: 1}))
	require.NoError(t, s.AckAlertStates(ctx, 1))
	list, err := s.ListAlertStates(ctx, 1)
	require.NoError(t, err)
	require.Len(t, list, 2)
	for _, a := range list {
		assert.True(t, a.Acked, "站点 1 全部告警应被 ack")
	}
	other, _, err := s.GetAlertState(ctx, 2, "balance")
	require.NoError(t, err)
	assert.False(t, other.Acked, "站点 2 不受站点 1 的 ack 影响")

	// Delete 后消失（条件消失自动重置路径）
	require.NoError(t, s.DeleteAlertState(ctx, 1, "balance"))
	_, ok, err = s.GetAlertState(ctx, 1, "balance")
	require.NoError(t, err)
	assert.False(t, ok)
	list, err = s.ListAlertStates(ctx, 1)
	require.NoError(t, err)
	assert.Len(t, list, 1) // captcha 还在
}
