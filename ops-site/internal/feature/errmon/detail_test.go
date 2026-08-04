package errmon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedPublicEvent 铺一个公共档事件：alice 两次调用（其中一次含 2 条同站重试）、
// bob 一次调用。返回事件 ID。
func seedPublicEvent(t *testing.T, s *Store) int64 {
	t.Helper()
	// alice req-1：两条日志（同一 request_id = 同站重试，合并为一次调用）
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID, l.CreatedAt = 1, "req-1", 1000
		l.UpstreamRequestID = "up-1"
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID, l.CreatedAt = 2, "req-1", 1005
		l.UpstreamRequestID = "up-1b"
	}))
	// alice req-2：一条
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID, l.CreatedAt = 3, "req-2", 1010
	}))
	// bob req-3：一条
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID, l.CreatedAt = 4, "req-3", 1020
		l.Username, l.TokenID, l.TokenName = "bob", 22, "tk-b"
		l.IP = "10.0.0.9"
	}))

	events, _, err := s.ListEvents(context.Background(), EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1, "四条同键日志应合并为一个事件")
	return events[0].ID
}

// TestTriggerUserIsFirstLogUser 验证触发用户取首条日志的用户 —— 它决定 Tab②/③ 的边界。
func TestTriggerUserIsFirstLogUser(t *testing.T) {
	s := newTestStore(t)
	id := seedPublicEvent(t, s)

	u, err := s.TriggerUser(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, "alice", u)
}

// TestTriggerUserNoRows 验证事件无日志时返回空串而非报错。
func TestTriggerUserNoRows(t *testing.T) {
	s := newTestStore(t)
	u, err := s.TriggerUser(context.Background(), 9999)
	require.NoError(t, err)
	assert.Empty(t, u)
}

// TestListEventCallsMergesRetries 是 Tab② 的核心契约：
// 同一 request_id 下的多条日志是同站重试，必须合并为一行并记 attempts，不重复计调用。
func TestListEventCallsMergesRetries(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := seedPublicEvent(t, s)

	calls, err := s.ListEventCalls(ctx, id, scopeSameUser, "alice")
	require.NoError(t, err)
	require.Len(t, calls, 2, "alice 有 2 次独立调用（req-1 的两条重试合并）")

	// 按 first_seen 降序：req-2 在前。
	assert.Equal(t, "req-2", calls[0].RequestID)
	assert.EqualValues(t, 1, calls[0].Attempts)

	assert.Equal(t, "req-1", calls[1].RequestID)
	assert.EqualValues(t, 2, calls[1].Attempts, "同站两次尝试合并为一行")
	assert.EqualValues(t, 1000, calls[1].FirstSeen)
	assert.EqualValues(t, 1005, calls[1].LastSeen)
	// 首条日志的 id 与 upstream_request_id，供链路查询定位。
	assert.EqualValues(t, 1, calls[1].SrcLogID)
	assert.Equal(t, "up-1", calls[1].UpstreamRequestID)
	assert.Equal(t, "biz1", calls[1].StationID)
}

// TestListEventCallsOtherScope 验证 Tab③ 只取触发用户之外的调用。
func TestListEventCallsOtherScope(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := seedPublicEvent(t, s)

	others, err := s.ListEventCalls(ctx, id, scopeOtherUser, "alice")
	require.NoError(t, err)
	require.Len(t, others, 1, "只剩 bob 的那次调用")
	assert.Equal(t, "bob", others[0].Username)
	assert.Equal(t, "req-3", others[0].RequestID)
	assert.Equal(t, "10.0.0.9", others[0].IP)
}

// TestListEventCallsKeepsEmptyRequestID 验证 request_id 缺失的日志仍成行，
// 不因无法归成「调用」而丢失证据。
func TestListEventCallsKeepsEmptyRequestID(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	mustIngest(t, s, logOf(func(l *ErrorLog) { l.SrcLogID, l.RequestID = 1, "" }))

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)

	calls, err := s.ListEventCalls(ctx, events[0].ID, scopeSameUser, "alice")
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Empty(t, calls[0].RequestID)
	assert.EqualValues(t, 1, calls[0].Attempts)
}

// TestListEventChannels 验证 Tab④ 按渠道聚合报错事实，报错条数多的排前。
func TestListEventChannels(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := seedPublicEvent(t, s)

	chans, err := s.ListEventChannels(ctx, id)
	require.NoError(t, err)
	require.Len(t, chans, 1, "本事件只涉及一个业务站渠道")

	c := chans[0]
	assert.EqualValues(t, 7, c.ChannelID)
	assert.Equal(t, "ch-7", c.ChannelName)
	assert.Equal(t, "gpt-4", c.ModelName)
	assert.Equal(t, 502, c.StatusCode)
	assert.EqualValues(t, 4, c.LogCount, "四条报错日志")
	assert.EqualValues(t, 3, c.CallCount, "去重 request_id 后三次调用")
	assert.EqualValues(t, 2, c.UserCount, "alice + bob")
	assert.EqualValues(t, 1000, c.FirstSeen)
	assert.EqualValues(t, 1020, c.LastSeen)
}

// TestListEventChannelsMultipleChannels 验证同一事件内出现多个渠道时分别成行。
// 用户档的合并键不含渠道，故一个用户档事件可能横跨多个渠道。
func TestListEventChannelsMultipleChannels(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// 用户档（401）：同用户同令牌，但命中了两个不同渠道。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.StatusCode, l.RequestID = 1, 401, "r1"
		l.ChannelID, l.ChannelName = 7, "ch-7"
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.StatusCode, l.RequestID = 2, 401, "r2"
		l.ChannelID, l.ChannelName = 9, "ch-9"
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.StatusCode, l.RequestID = 3, 401, "r3"
		l.ChannelID, l.ChannelName = 9, "ch-9"
	}))

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "用户档键不含渠道，三条应并为一个事件")

	chans, err := s.ListEventChannels(ctx, events[0].ID)
	require.NoError(t, err)
	require.Len(t, chans, 2)
	assert.EqualValues(t, 9, chans[0].ChannelID, "报错条数多的渠道排前")
	assert.EqualValues(t, 2, chans[0].LogCount)
	assert.EqualValues(t, 7, chans[1].ChannelID)
	assert.EqualValues(t, 1, chans[1].LogCount)
}

// TestListEventChannelsEmpty 验证无日志的事件返回空切片而非报错。
func TestListEventChannelsEmpty(t *testing.T) {
	s := newTestStore(t)
	chans, err := s.ListEventChannels(context.Background(), 9999)
	require.NoError(t, err)
	assert.Empty(t, chans)
}
