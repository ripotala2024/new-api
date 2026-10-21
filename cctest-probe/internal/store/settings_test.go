package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLatestSettings_EmptyWhenNeverSaved(t *testing.T) {
	s := openTestStore(t)

	rev, err := s.LatestSettings(context.Background())
	require.NoError(t, err)
	// 从未保存过时返回 nil 而非零值行：调用方据此走"全部用 yaml 初值"，
	// 若返回一个空 payload 的行，会被当成"管理员把所有字段清空了"。
	assert.Nil(t, rev)
}

func TestSaveSettings_ReturnsLatestRevision(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	first, err := s.SaveSettings(ctx, `{"tiers":{"tier1":{"cron":"0 5 * * *"}}}`, "改 tier1 节奏", 1000)
	require.NoError(t, err)
	assert.Equal(t, int64(1), first.ID)

	second, err := s.SaveSettings(ctx, `{"tiers":{"tier1":{"cron":"0 6 * * *"}}}`, "再改一次", 2000)
	require.NoError(t, err)
	assert.Greater(t, second.ID, first.ID)

	got, err := s.LatestSettings(ctx)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, second.ID, got.ID, "最新一行即生效配置")
	assert.JSONEq(t, `{"tiers":{"tier1":{"cron":"0 6 * * *"}}}`, got.PayloadJSON)
	assert.Equal(t, "再改一次", got.Note)
	assert.Equal(t, int64(2000), got.CreatedAt)
}

// 旧版本必须留痕：分数断层要靠变更时间线解释，覆盖写就失去了这个能力。
func TestSettingsHistory_KeepsOlderRevisions(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	_, err := s.SaveSettings(ctx, `{"v":1}`, "一", 1000)
	require.NoError(t, err)
	_, err = s.SaveSettings(ctx, `{"v":2}`, "二", 2000)
	require.NoError(t, err)
	_, err = s.SaveSettings(ctx, `{"v":3}`, "三", 3000)
	require.NoError(t, err)

	history, err := s.SettingsHistory(ctx, 10)
	require.NoError(t, err)
	require.Len(t, history, 3)
	// 倒序：页面上最近的变更该在最前。
	assert.Equal(t, "三", history[0].Note)
	assert.Equal(t, "一", history[2].Note)
}

func TestSettingsHistory_RespectsLimit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	for i := range 5 {
		_, err := s.SaveSettings(ctx, `{"v":1}`, "n", int64(1000+i))
		require.NoError(t, err)
	}

	history, err := s.SettingsHistory(ctx, 2)
	require.NoError(t, err)
	assert.Len(t, history, 2)
}
