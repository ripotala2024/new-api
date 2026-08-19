package logsync

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite" // 注册纯 Go sqlite driver（名为 "sqlite"）
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestStore 起一个独立内存库并建表，时钟固定便于断言时间字段。
func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	s := NewStore(db)
	s.now = func() int64 { return 1700000000 }
	return s
}

// ruleOf 造一条测试规则，调用方按需覆盖字段。
func ruleOf(mut func(*Rule)) Rule {
	r := Rule{
		Name: "cn→main", SrcStation: "biz1", DstStation: "main1",
		LogType: 2, Enabled: true,
	}
	if mut != nil {
		mut(&r)
	}
	return r
}

func TestCreateRule_RoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)
	require.Positive(t, id)

	got, err := s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "cn→main", got.Name)
	assert.Equal(t, "biz1", got.SrcStation)
	assert.Equal(t, "main1", got.DstStation)
	assert.Equal(t, 2, got.LogType)
	assert.True(t, got.Enabled)
	assert.Zero(t, got.CursorSec)
	assert.EqualValues(t, 1700000000, got.CreatedAt)
}

// 同「源站→目标站→类型」重复建规则必须拒绝：两条同向规则各持游标，
// 会重复投递同一批日志、白跑一倍请求量。
func TestCreateRule_RejectsDuplicateRoute(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)

	_, err = s.CreateRule(ctx, ruleOf(nil))
	require.ErrorIs(t, err, ErrDuplicateRoute)
}

// 同一对站点下不同 log_type 属于不同通道，允许并存。
func TestCreateRule_AllowsSameRouteDifferentLogType(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.CreateRule(ctx, ruleOf(func(r *Rule) { r.LogType = 2 }))
	require.NoError(t, err)
	_, err = s.CreateRule(ctx, ruleOf(func(r *Rule) { r.LogType = 5 }))
	require.NoError(t, err)

	rules, err := s.ListRules(ctx)
	require.NoError(t, err)
	assert.Len(t, rules, 2)
}

// 源站=目标站会把本站日志重复写回本站，必须在建/改两条路径都拒绝。
func TestRule_RejectsSameStation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.CreateRule(ctx, ruleOf(func(r *Rule) { r.DstStation = r.SrcStation }))
	require.ErrorIs(t, err, ErrSameStation)

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)
	err = s.UpdateRule(ctx, Rule{ID: id, SrcStation: "x", DstStation: "x"})
	require.ErrorIs(t, err, ErrSameStation)
}

func TestCreateRule_RejectsEmptyStations(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.CreateRule(ctx, ruleOf(func(r *Rule) { r.SrcStation = "" }))
	require.Error(t, err)
	_, err = s.CreateRule(ctx, ruleOf(func(r *Rule) { r.DstStation = "" }))
	require.Error(t, err)
}

// 改路由不应顺带重置进度：游标重置必须经 ResetCursor 显式发起，
// 否则误编辑名称就会导致整段历史被重拉。
func TestUpdateRule_PreservesCursor(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, s.AdvanceCursor(ctx, id, 1699999000, 30))

	require.NoError(t, s.UpdateRule(ctx, Rule{
		ID: id, Name: "renamed", SrcStation: "biz1", DstStation: "main1",
		LogType: 2, Enabled: false,
	}))

	got, err := s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.Name)
	assert.False(t, got.Enabled)
	assert.EqualValues(t, 1699999000, got.CursorSec, "改规则不应重置游标")
	assert.EqualValues(t, 30, got.SyncedTotal)
}

// 游标只增不减：乱序回写不能把进度往回拨，否则会反复重拉同一区间。
func TestAdvanceCursor_NeverGoesBackward(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)

	require.NoError(t, s.AdvanceCursor(ctx, id, 2000, 10))
	require.NoError(t, s.AdvanceCursor(ctx, id, 1500, 5))

	got, err := s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.EqualValues(t, 2000, got.CursorSec)
	// 计数仍应累加：那 5 条确实写入了，只是时间位点更早。
	assert.EqualValues(t, 15, got.SyncedTotal)
	assert.Equal(t, StatusOK, got.LastStatus)
}

// 成功后必须清空上一次的错误信息，否则 UI 会一直显示已恢复的旧故障。
func TestAdvanceCursor_ClearsPreviousError(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, s.MarkFailed(ctx, id, "网络不可达"))

	got, err := s.GetRule(ctx, id)
	require.NoError(t, err)
	require.Equal(t, StatusFailed, got.LastStatus)

	require.NoError(t, s.AdvanceCursor(ctx, id, 3000, 1))
	got, err = s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, StatusOK, got.LastStatus)
	assert.Empty(t, got.LastError)
}

// 失败不动游标：下一轮须从同一位点重试，否则失败区间的日志被永久跳过。
func TestMarkFailed_KeepsCursor(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, s.AdvanceCursor(ctx, id, 5000, 2))

	require.NoError(t, s.MarkFailed(ctx, id, "上游 500"))
	got, err := s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.EqualValues(t, 5000, got.CursorSec, "失败不应推进或回退游标")
	assert.Equal(t, StatusFailed, got.LastStatus)
	assert.Equal(t, "上游 500", got.LastError)
}

func TestMarkFailed_TruncatesLongError(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, s.MarkFailed(ctx, id, strings.Repeat("x", 2000)))

	got, err := s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(got.LastError), 500)
}

func TestResetCursor(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, s.AdvanceCursor(ctx, id, 9000, 1))

	require.NoError(t, s.ResetCursor(ctx, id, 4000))
	got, err := s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.EqualValues(t, 4000, got.CursorSec, "回溯需要能把游标往早置")

	// 负值归零，回到「首次运行」态。
	require.NoError(t, s.ResetCursor(ctx, id, -1))
	got, err = s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.Zero(t, got.CursorSec)
}

func TestListEnabledRules_FiltersDisabled(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	onID, err := s.CreateRule(ctx, ruleOf(func(r *Rule) { r.LogType = 2 }))
	require.NoError(t, err)
	_, err = s.CreateRule(ctx, ruleOf(func(r *Rule) { r.LogType = 5; r.Enabled = false }))
	require.NoError(t, err)

	enabled, err := s.ListEnabledRules(ctx)
	require.NoError(t, err)
	require.Len(t, enabled, 1)
	assert.Equal(t, onID, enabled[0].ID)

	all, err := s.ListRules(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 2)
}

func TestSetEnabled_Toggles(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)

	require.NoError(t, s.SetEnabled(ctx, id, false))
	got, err := s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.False(t, got.Enabled)

	require.NoError(t, s.SetEnabled(ctx, id, true))
	got, err = s.GetRule(ctx, id)
	require.NoError(t, err)
	assert.True(t, got.Enabled)
}

func TestDeleteRule(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateRule(ctx, ruleOf(nil))
	require.NoError(t, err)
	require.NoError(t, s.DeleteRule(ctx, id))

	_, err = s.GetRule(ctx, id)
	assert.ErrorIs(t, err, ErrRuleNotFound)
}

// 不存在的 id 须返回 ErrRuleNotFound 而非静默成功，
// 让 handler 能回 404 而不是假装操作生效。
func TestMutations_OnMissingRuleReturnNotFound(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const missing int64 = 4242

	assert.ErrorIs(t, s.DeleteRule(ctx, missing), ErrRuleNotFound)
	assert.ErrorIs(t, s.SetEnabled(ctx, missing, true), ErrRuleNotFound)
	assert.ErrorIs(t, s.ResetCursor(ctx, missing, 0), ErrRuleNotFound)
	assert.ErrorIs(t, s.AdvanceCursor(ctx, missing, 100, 1), ErrRuleNotFound)
	assert.ErrorIs(t, s.MarkFailed(ctx, missing, "x"), ErrRuleNotFound)
	assert.ErrorIs(t, s.UpdateRule(ctx, Rule{
		ID: missing, SrcStation: "a", DstStation: "b",
	}), ErrRuleNotFound)
}

// 迁移需可重复执行（每次启动都会跑一遍）。
func TestApplyMigrations_Idempotent(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	require.NoError(t, ApplyMigrations(db))
	require.NoError(t, ApplyMigrations(db))
}
