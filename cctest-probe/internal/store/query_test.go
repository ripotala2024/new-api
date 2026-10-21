package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedRun 插入一条已完成的记录，便于查询测试。
func seedRun(t *testing.T, s *Store, tier, model, depth string, startedAt int64, score int) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := s.CreateRun(ctx, &Run{
		TierID: tier, Model: model, Depth: depth,
		Provider: "claude", Status: StatusPending, StartedAt: startedAt,
	})
	require.NoError(t, err)

	_, err = s.DB().ExecContext(ctx,
		`UPDATE probe_runs SET status=?, verdict_key=?, total_score=?, finished_at=? WHERE id=?`,
		StatusDone, "official", score, startedAt+10, id)
	require.NoError(t, err)
	return id
}

func TestLatestPerCombo_OnePerTierModel(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// 同一组合三条记录，只有最新那条该返回
	seedRun(t, s, "tier1", "claude-opus-5-5", DepthShallow, 1000, 70)
	seedRun(t, s, "tier1", "claude-opus-5-5", DepthShallow, 2000, 80)
	newestID := seedRun(t, s, "tier1", "claude-opus-5-5", DepthShallow, 3000, 90)
	// 另一组合
	otherID := seedRun(t, s, "tier2", "gpt-6.1-sol", DepthDeep, 1500, 100)

	got, err := s.LatestPerCombo(ctx)
	require.NoError(t, err)
	require.Len(t, got, 2, "两个组合各一条")

	byID := map[int64]Run{}
	for _, r := range got {
		byID[r.ID] = r
	}
	assert.Contains(t, byID, newestID, "应当取 started_at 最大的那条")
	assert.Contains(t, byID, otherID)
	require.NotNil(t, byID[newestID].TotalScore)
	assert.Equal(t, 90, *byID[newestID].TotalScore)
}

func TestLatestPerCombo_EmptyDatabase(t *testing.T) {
	s := openTestStore(t)
	got, err := s.LatestPerCombo(context.Background())
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestTrendPoints_SeparatesDepths(t *testing.T) {
	// 守 spec §3.7 与 Global Constraints：浅测的 100 只代表归因一维，
	// 深测的 100 是 11 维满分。混进同一序列会让趋势图得出错误结论，
	// 所以查询层就强制隔开。
	s := openTestStore(t)
	ctx := context.Background()

	seedRun(t, s, "tier1", "claude-opus-5-5", DepthShallow, 1000, 100)
	seedRun(t, s, "tier1", "claude-opus-5-5", DepthShallow, 2000, 50)
	seedRun(t, s, "tier1", "claude-opus-5-5", DepthDeep, 1500, 82)

	shallow, err := s.TrendPoints(ctx, "tier1", "claude-opus-5-5", DepthShallow, 10)
	require.NoError(t, err)
	require.Len(t, shallow, 2)
	for _, r := range shallow {
		assert.Equal(t, DepthShallow, r.Depth)
	}

	deep, err := s.TrendPoints(ctx, "tier1", "claude-opus-5-5", DepthDeep, 10)
	require.NoError(t, err)
	require.Len(t, deep, 1)
	assert.Equal(t, DepthDeep, deep[0].Depth)
}

func TestTrendPoints_RequiresDepth(t *testing.T) {
	s := openTestStore(t)
	_, err := s.TrendPoints(context.Background(), "tier1", "claude-opus-5-5", "", 10)
	require.Error(t, err, "不指定深度等于允许混比，必须拒绝")
}

func TestTrendPoints_RespectsLimitAndOrder(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for i := int64(1); i <= 5; i++ {
		seedRun(t, s, "tier1", "m", DepthShallow, i*1000, int(i)*10)
	}

	got, err := s.TrendPoints(ctx, "tier1", "m", DepthShallow, 3)
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, int64(5000), got[0].StartedAt, "倒序：最新在前")
	assert.Equal(t, int64(3000), got[2].StartedAt)
}

func TestRunsByCombo_PaginatesDescending(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for i := int64(1); i <= 5; i++ {
		seedRun(t, s, "tier1", "m", DepthShallow, i*1000, 90)
	}

	page1, err := s.RunsByCombo(ctx, "tier1", "m", 2, 0, 0)
	require.NoError(t, err)
	require.Len(t, page1, 2)
	assert.Equal(t, int64(5000), page1[0].StartedAt)
	assert.Equal(t, int64(4000), page1[1].StartedAt)

	// 用 before 游标翻下一页
	page2, err := s.RunsByCombo(ctx, "tier1", "m", 2, page1[1].StartedAt, 0)
	require.NoError(t, err)
	require.Len(t, page2, 2)
	assert.Equal(t, int64(3000), page2[0].StartedAt)
	assert.Equal(t, int64(2000), page2[1].StartedAt)
}

func TestRunsByCombo_NonAdminRespectsRetentionWindow(t *testing.T) {
	// spec §6.4：public.retention_days 约束公开页回溯范围。
	// 数据本身不删，只是公开面不回溯那么远。
	s := openTestStore(t)
	ctx := context.Background()

	seedRun(t, s, "tier1", "m", DepthShallow, 1000, 90)  // 窗口外
	seedRun(t, s, "tier1", "m", DepthShallow, 10000, 95) // 窗口内

	public, err := s.RunsByCombo(ctx, "tier1", "m", 10, 0, 5000)
	require.NoError(t, err)
	require.Len(t, public, 1, "早于保留窗口的记录不对外")
	assert.Equal(t, int64(10000), public[0].StartedAt)

	admin, err := s.RunsByCombo(ctx, "tier1", "m", 10, 0, 0)
	require.NoError(t, err)
	assert.Len(t, admin, 2, "notBefore=0 表示不限，管理员能看全量")
}

func TestAllRuns_CrossesTiers(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedRun(t, s, "tier1", "claude-opus-5-5", DepthShallow, 1000, 90)
	seedRun(t, s, "tier2", "gpt-6.1-sol", DepthDeep, 2000, 100)

	got, err := s.AllRuns(ctx, 10, 0, 0)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, int64(2000), got[0].StartedAt, "倒序")
}

func TestAllRuns_RespectsRetentionWindow(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedRun(t, s, "tier1", "m", DepthShallow, 1000, 90)
	seedRun(t, s, "tier1", "m", DepthShallow, 10000, 95)

	got, err := s.AllRuns(ctx, 10, 0, 5000)
	require.NoError(t, err)
	assert.Len(t, got, 1)
}
