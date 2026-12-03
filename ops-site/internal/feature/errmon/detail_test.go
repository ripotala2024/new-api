package errmon

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedMultiUserEvent 铺一个跨用户事件：alice 两次调用（其中一次含 2 条同站重试）、
// bob 一次调用，四条日志同键合并为一个事件。返回事件 ID。
func seedMultiUserEvent(t *testing.T, s *Store) int64 {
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

// TestListEventCallsMergesRetries 是「影响范围」的核心契约：
// 同一 request_id 下的多条日志是同站重试，必须合并为一行并记 attempts，不重复计调用。
func TestListEventCallsMergesRetries(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := seedMultiUserEvent(t, s)

	calls, _, err := s.ListEventCalls(ctx, id, "", 1, 1000)
	require.NoError(t, err)
	require.Len(t, calls, 3, "三次独立调用（req-1 的两条重试合并）")

	// 按 first_seen 降序：req-3(1020) → req-2(1010) → req-1(1000)。
	assert.Equal(t, "req-3", calls[0].RequestID)
	assert.Equal(t, "req-2", calls[1].RequestID)
	assert.EqualValues(t, 1, calls[1].Attempts)

	assert.Equal(t, "req-1", calls[2].RequestID)
	assert.EqualValues(t, 2, calls[2].Attempts, "同站两次尝试合并为一行")
	assert.EqualValues(t, 1000, calls[2].FirstSeen)
	assert.EqualValues(t, 1005, calls[2].LastSeen)
	// 首条日志的上游 ID 与 upstream_request_id，供详情弹窗与链路查询定位。
	assert.EqualValues(t, 1, calls[2].SrcLogID)
	assert.Equal(t, "up-1", calls[2].UpstreamRequestID)
	assert.Equal(t, "biz1", calls[2].StationID)
}

// TestListEventCallsPaginates 锁定分页契约：翻页不重不漏，total 与实际行数口径一致。
//
// total 用独立的 COUNT 子查询算，取数用 GROUP BY + LIMIT/OFFSET，两处口径必须相同
// （都按 request_id 分组）。若 total 误算成日志条数，前端会算出多余的空白页；
// 若排序不稳定，翻页会重复或漏掉行——两者都只有跨页比对才看得出来。
func TestListEventCallsPaginates(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// 7 次独立调用，各带 1 条日志。created_at 递增以保证 ORDER BY 稳定。
	// 同渠道同模型同状态码 → 合并进同一个事件。
	const n = 7
	for i := 0; i < n; i++ {
		i := i
		mustIngest(t, s, logOf(func(l *ErrorLog) {
			l.SrcLogID = int64(9000 + i)
			l.RequestID = fmt.Sprintf("req-p%02d", i)
			l.CreatedAt = int64(2000 + i)
		}))
	}
	evs, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, evs, 1, "七次调用应合并为一个事件")
	id := evs[0].ID

	// total 是独立调用数，不是日志条数。
	_, total, err := s.ListEventCalls(ctx, id, "", 1, 3)
	require.NoError(t, err)
	assert.EqualValues(t, n, total, "total 应等于独立调用数")

	// 逐页取完，汇总后应恰好覆盖全部调用且无重复。
	seen := map[string]int{}
	rows := 0
	for page := 1; page <= 3; page++ {
		got, tt, err := s.ListEventCalls(ctx, id, "", page, 3)
		require.NoError(t, err)
		assert.EqualValues(t, n, tt, "每页返回的 total 都应是全量数")
		for _, c := range got {
			seen[c.RequestID]++
			rows++
		}
	}
	assert.Equal(t, n, rows, "三页合计行数应等于总数（3+3+1）")
	assert.Len(t, seen, n, "不应有重复或遗漏的 request_id")
	for rq, cnt := range seen {
		assert.Equal(t, 1, cnt, "%s 跨页重复出现", rq)
	}

	// 越界页返回空而非报错，前端点过头不会炸。
	got, _, err := s.ListEventCalls(ctx, id, "", 99, 3)
	require.NoError(t, err)
	assert.Empty(t, got, "越界页应返回空列表")
}

// TestListEventCallsCoversAllUsers 锁定取消 scope 后的新契约：
// 返回事件内全部用户的调用，不再按触发用户切分。客服要在一处看全受影响面。
func TestListEventCallsCoversAllUsers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := seedMultiUserEvent(t, s)

	calls, _, err := s.ListEventCalls(ctx, id, "", 1, 1000)
	require.NoError(t, err)

	users := map[string]bool{}
	for _, c := range calls {
		users[c.Username] = true
	}
	assert.True(t, users["alice"], "含触发用户 alice")
	assert.True(t, users["bob"], "含其他用户 bob")

	// bob 那次调用的字段完整回填，供弹窗定位。
	var bob *EventCall
	for i := range calls {
		if calls[i].Username == "bob" {
			bob = &calls[i]
		}
	}
	require.NotNil(t, bob)
	assert.Equal(t, "req-3", bob.RequestID)
	assert.Equal(t, "10.0.0.9", bob.IP)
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

	calls, _, err := s.ListEventCalls(ctx, events[0].ID, "", 1, 1000)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Empty(t, calls[0].RequestID)
	assert.EqualValues(t, 1, calls[0].Attempts)
}

// TestListEventChannels 验证 Tab④ 按渠道聚合报错事实，报错条数多的排前。
func TestListEventChannels(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := seedMultiUserEvent(t, s)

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

// TestEventNeverSpansChannels 锁定渠道进合并键后的新契约：
// 同用户同状态码但命中不同渠道的报错必须拆成独立事件，每个事件的渠道视角
// 恒为一行。这是「渠道是合并维度」的直接体现——一个事件对应一个可处置对象
// （去切某个渠道），横跨多渠道的事件无从处置。
func TestEventNeverSpansChannels(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// 同用户同令牌同状态码，但命中了两个不同渠道。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.StatusCode, l.RequestID = 1, 429, "r1"
		l.ChannelID, l.ChannelName = 7, "ch-7"
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.StatusCode, l.RequestID = 2, 429, "r2"
		l.ChannelID, l.ChannelName = 9, "ch-9"
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.StatusCode, l.RequestID = 3, 429, "r3"
		l.ChannelID, l.ChannelName = 9, "ch-9"
	}))

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 2, total, "渠道进合并键，两个渠道拆成两个事件")

	// 每个事件的渠道视角恒为一行，且行内渠道与事件自身的渠道一致。
	for _, ev := range events {
		chans, cErr := s.ListEventChannels(ctx, ev.ID)
		require.NoError(t, cErr)
		require.Len(t, chans, 1, "事件不跨渠道，渠道视角恒为一行")
		assert.EqualValues(t, ev.ChannelID, chans[0].ChannelID)
	}

	// ch-9 收了两条日志，ch-7 一条。
	byCh := map[int64]int64{}
	for _, ev := range events {
		byCh[ev.ChannelID] = ev.LogCount
	}
	assert.EqualValues(t, 2, byCh[9], "ch-9 两条报错")
	assert.EqualValues(t, 1, byCh[7], "ch-7 一条报错")
}

// TestListEventChannelsEmpty 验证无日志的事件返回空切片而非报错。
func TestListEventChannelsEmpty(t *testing.T) {
	s := newTestStore(t)
	chans, err := s.ListEventChannels(context.Background(), 9999)
	require.NoError(t, err)
	assert.Empty(t, chans)
}

// TestCallsAndLogsShareSrcLogID 锁定 calls 与 logs 两个接口的 src_log_id 同源。
// 前端用 calls 行的 src_log_id 去 logs 拉回的明细里取完整日志行打开详情弹窗；
// 若 calls 误回本地主键 error_log.id，两边取值体系不同，点行永远查不到明细。
// 用一个 src_log_id 与本地主键必然不相等的值（100+）来暴露这类错位。
func TestCallsAndLogsShareSrcLogID(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for i, sid := range []int64{101, 102} {
		mustIngest(t, s, logOf(func(l *ErrorLog) {
			l.SrcLogID = sid
			l.RequestID = "rq-" + string(rune('A'+i))
			l.CreatedAt = 1000 + int64(i)
		}))
	}

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	id := events[0].ID

	calls, _, err := s.ListEventCalls(ctx, id, "", 1, 1000)
	require.NoError(t, err)
	logs, _, err := s.ListEventLogs(ctx, id, 1, 100)
	require.NoError(t, err)

	logIDs := map[int64]bool{}
	for _, lg := range logs {
		logIDs[lg.SrcLogID] = true
	}
	require.Len(t, calls, 2)
	for _, c := range calls {
		assert.True(t, logIDs[c.SrcLogID],
			"calls 的 src_log_id=%d 必须能在 logs 明细里找到（两者同源）", c.SrcLogID)
		assert.GreaterOrEqual(t, c.SrcLogID, int64(101), "须是上游日志 ID 而非本地主键")
	}
}

// TestListEventCallsFiltersByRequestID 锁定表内 request_id 筛选的三条契约：
// 子串匹配、同时比对上游 ID、total 与筛选结果同口径。
//
// total 若不带筛选条件，前端会按未筛选的总数算页数，翻到后面全是空页；
// 这是分页 + 筛选组合最容易漏的地方，故每次断言都连 total 一起验。
func TestListEventCallsFiltersByRequestID(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID, l.UpstreamRequestID = 1, "abc-111", "up-aaa"
		l.CreatedAt = 1000
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID, l.UpstreamRequestID = 2, "abc-222", "up-bbb"
		l.CreatedAt = 1010
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID, l.RequestID, l.UpstreamRequestID = 3, "xyz-333", "up-ccc"
		l.CreatedAt = 1020
	}))
	id := onlyEvent(t, s, ctx)

	// 空筛选返回全部，作为基线。
	got, total, err := s.ListEventCalls(ctx, id, "", 1, 10)
	require.NoError(t, err)
	assert.Len(t, got, 3)
	assert.EqualValues(t, 3, total)

	// 子串命中多行：abc 前缀两条。total 必须同步收窄。
	got, total, err = s.ListEventCalls(ctx, id, "abc", 1, 10)
	require.NoError(t, err)
	assert.Len(t, got, 2, "abc 应命中两条")
	assert.EqualValues(t, 2, total, "total 必须跟随筛选，否则前端算出空白页")

	// 中段子串也命中，不只是前缀。
	got, _, err = s.ListEventCalls(ctx, id, "c-22", 1, 10)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "abc-222", got[0].RequestID)

	// 上游 ID 也参与匹配：运维手里的单号可能是上游那个。
	got, total, err = s.ListEventCalls(ctx, id, "up-ccc", 1, 10)
	require.NoError(t, err)
	require.Len(t, got, 1, "应能按 upstream_request_id 命中")
	assert.Equal(t, "xyz-333", got[0].RequestID)
	assert.EqualValues(t, 1, total)

	// 无命中返回空而非报错。
	got, total, err = s.ListEventCalls(ctx, id, "nonexistent", 1, 10)
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.EqualValues(t, 0, total)

	// 前后空格不应影响匹配——手动粘贴单号常带空格。
	got, _, err = s.ListEventCalls(ctx, id, "  abc-111  ", 1, 10)
	require.NoError(t, err)
	assert.Len(t, got, 1, "应容忍粘贴带来的首尾空格")

	// 通配符按字面处理：% 不该匹配任意串，否则输入 % 会搜出全部。
	got, total, err = s.ListEventCalls(ctx, id, "%", 1, 10)
	require.NoError(t, err)
	assert.Empty(t, got, "% 应按字面匹配，没有 ID 含该字符故为空")
	assert.EqualValues(t, 0, total)

	// _ 同理，不该当成「任意单字符」。
	got, _, err = s.ListEventCalls(ctx, id, "abc_111", 1, 10)
	require.NoError(t, err)
	assert.Empty(t, got, "_ 应按字面匹配，不该命中 abc-111")

	// 筛选与分页叠加：abc 两条按每页 1 条翻，两页各 1 条且 total 恒为 2。
	seen := map[string]bool{}
	for page := 1; page <= 2; page++ {
		got, total, err = s.ListEventCalls(ctx, id, "abc", page, 1)
		require.NoError(t, err)
		require.Len(t, got, 1, "第 %d 页应有 1 条", page)
		assert.EqualValues(t, 2, total, "筛选后的 total 在各页应一致")
		seen[got[0].RequestID] = true
	}
	assert.Len(t, seen, 2, "两页应取到不同的两条，不重复")
}

// onlyEvent 取库里唯一的事件 ID，断言确实只有一个（用例数据应合并成单事件）。
func onlyEvent(t *testing.T, s *Store, ctx context.Context) int64 {
	t.Helper()
	evs, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, evs, 1, "用例数据应合并为一个事件")
	return evs[0].ID
}
