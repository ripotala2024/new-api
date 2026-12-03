package errmon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOverviewKPICounts 验证 KPI 计数口径：只算未处理事件，
// 影响用户/令牌/调用须跨事件去重（同一用户出现在多个事件里只算一次）。
func TestOverviewKPICounts(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const now int64 = 1_700_000_000

	// 事件一：alice + bob 命中同一渠道模型的 502（合并键不含用户，合为一条）。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 1
		l.CreatedAt = now - 100
		l.RequestID = "req-1"
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 2
		l.CreatedAt = now - 90
		l.Username, l.TokenID = "bob", 22
		l.RequestID = "req-2"
	}))
	// 事件二：alice 的 429（状态码不同即另一个事件；与事件一共用 alice，
	// 跨事件去重后 AffUsers 仍应只算她一次）。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 3
		l.CreatedAt = now - 80
		l.StatusCode = 429
		l.RequestID = "req-3"
	}))

	ov, err := s.GetOverview(ctx, "", now)
	require.NoError(t, err)

	assert.EqualValues(t, 2, ov.Unhandled, "两个未处理事件")
	assert.EqualValues(t, 2, ov.AffUsers, "alice + bob 跨事件去重后为 2")
	assert.EqualValues(t, 2, ov.AffTokens)
	assert.EqualValues(t, 3, ov.AffCalls, "三个不同 request_id")

	// 处置 502 事件后，计数与影响面都应只剩另一个事件的部分。
	events, _, err := s.ListEvents(ctx, EventFilter{StatusCode: 502}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.NoError(t, s.HandleEvent(ctx, events[0].ID, StatusHandled, "已切渠道", "admin", now))

	ov, err = s.GetOverview(ctx, "", now)
	require.NoError(t, err)
	assert.EqualValues(t, 1, ov.Unhandled, "已处置事件不计入")
	assert.EqualValues(t, 1, ov.AffUsers, "只剩 429 事件里的 alice")
	assert.EqualValues(t, 1, ov.AffCalls)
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

	ov, err := s.GetOverview(context.Background(), "biz1", now)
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
		l.StatusCode = 429 // 换状态码，避免并入上一个事件
	}))

	ov, err := s.GetOverview(context.Background(), "", now)
	require.NoError(t, err)
	assert.EqualValues(t, 2, ov.Unhandled)
	assert.EqualValues(t, 1, ov.TodayNew, "昨天创建的事件不算今日新增")
}

// TestOverviewEmptyStore 验证空库不报错、各计数归零而非报错或负值。
func TestOverviewEmptyStore(t *testing.T) {
	s := newTestStore(t)
	ov, err := s.GetOverview(context.Background(), "", 1_700_000_000)
	require.NoError(t, err)
	assert.Zero(t, ov.Unhandled)
	assert.Zero(t, ov.TodayNew)
	assert.Zero(t, ov.AffUsers)
	assert.Zero(t, ov.AffTokens)
	assert.Zero(t, ov.AffCalls)
}

// mustIngest 入库一条日志并断言成功，简化测试铺设。
func mustIngest(t *testing.T, s *Store, lg ErrorLog) {
	t.Helper()
	ok, err := s.IngestLog(context.Background(), lg)
	require.NoError(t, err)
	require.True(t, ok)
}
