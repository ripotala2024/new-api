package errmon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOverviewKPICounts 验证 KPI 计数口径：档位计数只算未处理事件，
// 影响用户/令牌须跨事件去重（同一用户出现在多个事件里只算一次）。
func TestOverviewKPICounts(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const now int64 = 1_700_000_000

	// 公共档：alice + bob 命中同一渠道模型的 502。
	mustIngest(t, s, logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.CreatedAt = now - 100 }))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 2
		l.CreatedAt = now - 90
		l.Username, l.TokenID = "bob", 22
	}))
	// 用户档：alice 的 401（与上面公共档共用 alice，跨事件去重后仍应只算一次）。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 3
		l.CreatedAt = now - 80
		l.StatusCode = 401
	}))

	ov, err := s.GetOverview(ctx, "", now, 3600, 300)
	require.NoError(t, err)

	assert.EqualValues(t, 2, ov.Unhandled, "两个未处理事件")
	assert.EqualValues(t, 1, ov.Public)
	assert.EqualValues(t, 1, ov.User)
	assert.EqualValues(t, 2, ov.AffUsers, "alice + bob 跨事件去重后为 2")
	assert.EqualValues(t, 2, ov.AffTokens)

	// 处置公共档后，档位计数与影响面都应只剩用户档的部分。
	events, _, err := s.ListEvents(ctx, EventFilter{MergeKind: KindPublic}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.NoError(t, s.HandleEvent(ctx, events[0].ID, StatusHandled, "已切渠道", "admin", now))

	ov, err = s.GetOverview(ctx, "", now, 3600, 300)
	require.NoError(t, err)
	assert.EqualValues(t, 1, ov.Unhandled)
	assert.EqualValues(t, 0, ov.Public, "已处置事件不计入档位计数")
	assert.EqualValues(t, 1, ov.AffUsers, "只剩用户档里的 alice")
}

// TestOverviewStationFilter 验证按业务站过滤时 KPI 与影响面都只统计该站。
func TestOverviewStationFilter(t *testing.T) {
	s := newTestStore(t)
	const now int64 = 1_700_000_000

	mustIngest(t, s, logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.CreatedAt = now - 100 }))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 2
		l.CreatedAt = now - 90
		l.StationID = "biz2"
		l.Username, l.TokenID = "carol", 33
	}))

	ov, err := s.GetOverview(context.Background(), "biz1", now, 3600, 300)
	require.NoError(t, err)
	assert.EqualValues(t, 1, ov.Unhandled)
	assert.EqualValues(t, 1, ov.AffUsers, "只算 biz1 的用户")
}

// TestOverviewTodayNew 验证「今日新增」按本地零点切分，昨天创建的事件不计入。
func TestOverviewTodayNew(t *testing.T) {
	s := newTestStore(t)
	const now int64 = 1_700_000_000
	dayStart := now - (now % 86400)

	// IngestedAt 决定 error_event.created_at，用它把一个事件放到昨天。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 1
		l.CreatedAt = dayStart - 7200
		l.IngestedAt = dayStart - 7200
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 2
		l.CreatedAt = now - 60
		l.IngestedAt = now - 60
		l.StatusCode = 401 // 换档位，避免并入上一个事件
	}))

	ov, err := s.GetOverview(context.Background(), "", now, 3600, 300)
	require.NoError(t, err)
	assert.EqualValues(t, 2, ov.Unhandled)
	assert.EqualValues(t, 1, ov.TodayNew, "昨天创建的事件不算今日新增")
}

// TestOverviewTrendBucketsAndSplit 验证趋势分桶：
// 公共故障与用户侧分开计数，空桶补 0 保证 x 轴连续。
func TestOverviewTrendBucketsAndSplit(t *testing.T) {
	s := newTestStore(t)
	const (
		now    int64 = 1_700_000_000
		bucket int64 = 300
		rng    int64 = 1800
	)

	// 同一桶内放 2 条 5xx + 1 条 4xx。
	base := (now-600)/bucket*bucket + 10
	mustIngest(t, s, logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.CreatedAt = base }))
	mustIngest(t, s, logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.CreatedAt = base + 5 }))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 3
		l.CreatedAt = base + 8
		l.StatusCode = 429
	}))

	ov, err := s.GetOverview(context.Background(), "", now, rng, bucket)
	require.NoError(t, err)

	require.NotEmpty(t, ov.Trend)
	// 桶数应覆盖整个区间（连续、含空桶）。
	assert.GreaterOrEqual(t, len(ov.Trend), int(rng/bucket), "空桶须补齐以保证 x 轴连续")

	var pub, usr int64
	for _, p := range ov.Trend {
		pub += p.Public
		usr += p.User
	}
	assert.EqualValues(t, 2, pub, "两条 5xx 计入公共故障线")
	assert.EqualValues(t, 1, usr, "429 计入用户侧线")

	// 落在同一桶：验证分桶键按 bucket 对齐。
	hit := 0
	for _, p := range ov.Trend {
		if p.Public+p.User > 0 {
			hit++
			assert.EqualValues(t, 0, p.TS%bucket, "桶起始时间须按桶宽对齐")
		}
	}
	assert.Equal(t, 1, hit, "三条日志应落在同一个桶")
}

// TestOverviewCodeDist 验证状态码分布同时给出事件数与日志数，按日志数降序。
func TestOverviewCodeDist(t *testing.T) {
	s := newTestStore(t)
	const now int64 = 1_700_000_000

	// 502 事件含 3 条日志；401 事件含 1 条。
	for i := 1; i <= 3; i++ {
		mustIngest(t, s, logOf(func(l *ErrorLog) {
			l.SrcLogID = int64(i)
			l.CreatedAt = now - int64(100-i)
		}))
	}
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 10
		l.CreatedAt = now - 50
		l.StatusCode = 401
	}))

	ov, err := s.GetOverview(context.Background(), "", now, 3600, 300)
	require.NoError(t, err)
	require.Len(t, ov.CodeDist, 2)

	assert.Equal(t, 502, ov.CodeDist[0].StatusCode, "日志数多的排前")
	assert.Equal(t, KindPublic, ov.CodeDist[0].Kind)
	assert.EqualValues(t, 1, ov.CodeDist[0].Events)
	assert.EqualValues(t, 3, ov.CodeDist[0].Logs)

	assert.Equal(t, 401, ov.CodeDist[1].StatusCode)
	assert.Equal(t, KindUser, ov.CodeDist[1].Kind)
	assert.EqualValues(t, 1, ov.CodeDist[1].Logs)
}

// TestOverviewEmptyStore 验证空库不报错、趋势仍返回连续空桶。
func TestOverviewEmptyStore(t *testing.T) {
	s := newTestStore(t)
	ov, err := s.GetOverview(context.Background(), "", 1_700_000_000, 3600, 300)
	require.NoError(t, err)
	assert.Zero(t, ov.Unhandled)
	assert.Zero(t, ov.AffUsers)
	assert.Empty(t, ov.CodeDist)
	assert.NotEmpty(t, ov.Trend, "空库也应返回补齐的空桶")
	for _, p := range ov.Trend {
		assert.Zero(t, p.Public+p.User)
	}
}

// mustIngest 入库一条日志并断言成功，简化测试铺设。
func mustIngest(t *testing.T, s *Store, lg ErrorLog) {
	t.Helper()
	ok, err := s.IngestLog(context.Background(), lg)
	require.NoError(t, err)
	require.True(t, ok)
}
