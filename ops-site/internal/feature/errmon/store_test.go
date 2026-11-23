package errmon

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite" // 注册纯 Go sqlite driver（名为 "sqlite"）
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestStore 起一个内存库并建表。用 file::memory: + cache=shared 之外的独立库，
// 每个测试互不干扰。
func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	return NewStore(db)
}

// logOf 造一条测试日志（默认 502），调用方按需覆盖字段。
func logOf(mut func(*ErrorLog)) ErrorLog {
	lg := ErrorLog{
		StationID: "biz1", SrcLogID: 1, CreatedAt: 1000, IngestedAt: 1000,
		Username: "alice", TokenID: 11, TokenName: "tk-a", IP: "10.0.0.1",
		ModelName: "gpt-4", ChannelID: 7, ChannelName: "ch-7",
		RequestID: "req-1", UpstreamRequestID: "up-1",
		StatusCode: 502, Content: "upstream unavailable",
	}
	if mut != nil {
		mut(&lg)
	}
	return lg
}

// TestMergeKeyOf 锁定合并键的字段构成：站点+渠道+模型+状态码+错误特征，
// 不含用户与令牌——否则同一渠道故障会按人拆成 N 条事件，
// 详情页「影响 N 个用户」恒为 1，看不出故障面。
//
// 断言键前缀而非全串：末段是报错文案的哈希特征，写死哈希值会让用例在
// 归一化规则调整时集体失败，且失败信息读不出所以然。特征段的行为由
// signature_test.go 专门覆盖。
func TestMergeKeyOf(t *testing.T) {
	tests := []struct {
		name       string
		log        ErrorLog
		wantPrefix string
	}{
		{
			name:       "键以 站点|渠道|模型|状态码 开头，不含用户与令牌",
			log:        logOf(nil),
			wantPrefix: "biz1|7|gpt-4|502|",
		},
		{
			name:       "换用户不改键：同渠道同模型同状态码同报错归同一事件",
			log:        logOf(func(l *ErrorLog) { l.Username, l.TokenID = "bob", 22 }),
			wantPrefix: "biz1|7|gpt-4|502|",
		},
		{
			name:       "4xx 与 5xx 同规则，不再按 500 分档",
			log:        logOf(func(l *ErrorLog) { l.StatusCode = 401 }),
			wantPrefix: "biz1|7|gpt-4|401|",
		},
		{
			name:       "状态码缺失(0)也按同一规则成键",
			log:        logOf(func(l *ErrorLog) { l.StatusCode = 0 }),
			wantPrefix: "biz1|7|gpt-4|0|",
		},
		{
			name:       "换渠道即另一个事件",
			log:        logOf(func(l *ErrorLog) { l.ChannelID = 8 }),
			wantPrefix: "biz1|8|gpt-4|502|",
		},
		{
			name:       "换模型即另一个事件",
			log:        logOf(func(l *ErrorLog) { l.ModelName = "gpt-4o" }),
			wantPrefix: "biz1|7|gpt-4o|502|",
		},
		{
			name:       "换站点即另一个事件",
			log:        logOf(func(l *ErrorLog) { l.StationID = "biz2" }),
			wantPrefix: "biz2|7|gpt-4|502|",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			key := mergeKeyOf(tc.log)
			assert.True(t, strings.HasPrefix(key, tc.wantPrefix),
				"键应以 %q 开头，实际为 %q", tc.wantPrefix, key)
		})
	}

	// 同状态码但报错内容性质不同 → 必须是不同的键。这是本次改动的目的：
	// 改动前同一个 502 会把「上游挂了」和「参数错」合成一条事件。
	upstream := logOf(func(l *ErrorLog) { l.Content = "upstream error: do request failed" })
	badParam := logOf(func(l *ErrorLog) { l.Content = "field messages is required" })
	assert.NotEqual(t, mergeKeyOf(upstream), mergeKeyOf(badParam),
		"同状态码下性质不同的报错必须分属不同事件")

	// 同一种报错、仅 request id 不同 → 必须是同一个键，否则会散成单条事件。
	a := logOf(func(l *ErrorLog) { l.Content = "status_code=502, upstream unavailable (request id: aaa-111)" })
	b := logOf(func(l *ErrorLog) { l.Content = "status_code=502, upstream unavailable (request id: bbb-222)" })
	assert.Equal(t, mergeKeyOf(a), mergeKeyOf(b),
		"同一种报错不应因 request id 不同而分裂")
}

// TestPublicEventMergesAcrossUsers 是本功能的核心契约：
// 同渠道同模型同状态码的 5xx，不同用户的报错必须落进同一事件，
// 且影响用户/令牌/IP/调用数按去重实时聚合。
func TestPublicEventMergesAcrossUsers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// alice 报错两次（不同 request_id）、bob 报错一次，均为 502 + 同渠道同模型。
	for i, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.RequestID = "req-1" }),
		logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.RequestID = "req-2"; l.CreatedAt = 1010 }),
		logOf(func(l *ErrorLog) {
			l.SrcLogID = 3
			l.Username, l.TokenID, l.TokenName = "bob", 22, "tk-b"
			l.IP, l.RequestID, l.CreatedAt = "10.0.0.2", "req-3", 1020
		}),
	} {
		ok, err := s.IngestLog(ctx, lg)
		require.NoError(t, err, "第 %d 条入库失败", i+1)
		require.True(t, ok)
	}

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "三条同键日志必须合并为一个事件")
	require.Len(t, events, 1)

	ev := events[0]
	assert.EqualValues(t, 3, ev.LogCount, "累计日志数按条累加")
	assert.EqualValues(t, 2, ev.UserCount, "影响用户去重后为 2")
	assert.EqualValues(t, 2, ev.TokenCount)
	assert.EqualValues(t, 2, ev.IPCount)
	assert.EqualValues(t, 3, ev.CallCount, "三个不同 request_id = 三次调用")
	assert.EqualValues(t, 1000, ev.FirstSeen)
	assert.EqualValues(t, 1020, ev.LastSeen, "最近发生时间随新日志推进")
	assert.Equal(t, "alice", ev.Username, "触发用户固定为首条日志的用户")
	assert.Equal(t, "req-1", ev.FirstRequestID, "首个请求 ID 固定为首条日志的")
	assert.Equal(t, "up-1", ev.FirstUpstreamRequestID)
}

// Test4xxMergesAcrossUsers 是取消用户侧档后的核心契约反面：
// 4xx 不再按用户拆事件，同渠道同模型同状态码的报错必须合并成一条，
// 由「影响 N 个用户」体现面。
func Test4xxMergesAcrossUsers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	base := func(l *ErrorLog) { l.StatusCode = 429; l.Content = "rate limit" }
	for _, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { base(l); l.SrcLogID = 1 }),
		logOf(func(l *ErrorLog) {
			base(l)
			l.SrcLogID = 2
			l.Username, l.TokenID = "bob", 22
			l.RequestID = "req-2"
		}),
	} {
		ok, err := s.IngestLog(ctx, lg)
		require.NoError(t, err)
		require.True(t, ok)
	}

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "4xx 不再按用户拆分，两人的同类报错合为一个事件")
	require.Len(t, events, 1)
	assert.EqualValues(t, 2, events[0].UserCount, "影响用户去重后为 2")
}

// TestSameUserDifferentTokenMerges 锁定令牌不再进合并键：
// 同一用户换令牌报同样的错仍是同一个待处置对象（问题在渠道/模型侧，不在令牌）。
func TestSameUserDifferentTokenMerges(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for _, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.StatusCode = 400; l.TokenID = 11 }),
		logOf(func(l *ErrorLog) {
			l.SrcLogID = 2
			l.StatusCode = 400
			l.TokenID = 12
			l.RequestID = "req-2"
		}),
	} {
		ok, err := s.IngestLog(ctx, lg)
		require.NoError(t, err)
		require.True(t, ok)
	}

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "令牌不进合并键，两个令牌的同类报错合为一个事件")
	assert.EqualValues(t, 2, events[0].TokenCount)
}

// TestIngestLogIgnores401And403 验证 401/403 报错不入库、不创建事件。
func TestIngestLogIgnores401And403(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for i, code := range []int{401, 403} {
		ok, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) {
			l.SrcLogID = int64(i + 1)
			l.StatusCode = code
			l.Content = "auth failed"
		}))
		require.NoError(t, err)
		assert.False(t, ok, "状态码 %d 不应入库", code)
	}

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 0, total, "401/403 不应创建事件")
	assert.Empty(t, events)

	var logCount int64
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM error_log`).Scan(&logCount))
	assert.Zero(t, logCount, "401/403 不应写入 error_log")
}

// TestChannelOrModelSplitsEvents 验证渠道与模型仍是合并键的一部分：
// 换渠道或换模型的同状态码报错是不同的待处置对象，不能并成一条。
func TestChannelOrModelSplitsEvents(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for _, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { l.SrcLogID = 1 }),
		logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.ChannelID = 8; l.RequestID = "req-2" }),
		logOf(func(l *ErrorLog) { l.SrcLogID = 3; l.ModelName = "gpt-4o"; l.RequestID = "req-3" }),
	} {
		ok, err := s.IngestLog(ctx, lg)
		require.NoError(t, err)
		require.True(t, ok)
	}

	_, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total, "渠道/模型不同即独立事件")
}

// TestIngestIdempotent 验证重复投递同一条上游日志不重复计数、不重复建事件。
// 拉取窗口左边界不做 +1 秒偏移，靠这个唯一约束兜同秒重复，故该契约必须成立。
func TestIngestIdempotent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	lg := logOf(nil)
	ok, err := s.IngestLog(ctx, lg)
	require.NoError(t, err)
	require.True(t, ok, "首次入库应返回 true")

	ok, err = s.IngestLog(ctx, lg)
	require.NoError(t, err)
	assert.False(t, ok, "重复投递应返回 false")

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.EqualValues(t, 1, events[0].LogCount, "重复投递不得增加报错次数")
}

// TestSameSrcLogIDDifferentStations 验证幂等键含站点：
// 两个业务站的日志 id 各自自增，同号不同站不是重复。
func TestSameSrcLogIDDifferentStations(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for _, st := range []string{"biz1", "biz2"} {
		ok, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.StationID = st; l.SrcLogID = 100 }))
		require.NoError(t, err)
		require.True(t, ok, "站点 %s 的日志不应被判为重复", st)
	}

	_, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total, "不同业务站是不同事件")
}

// TestHandledEventDoesNotAcceptNewLogs 是生命周期核心契约：
// 事件处置后不再接收新日志，同类问题再次发生要新建独立未处理事件。
func TestHandledEventDoesNotAcceptNewLogs(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	ok, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 1 }))
	require.NoError(t, err)
	require.True(t, ok)

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	firstID := events[0].ID

	require.NoError(t, s.HandleEvent(ctx, firstID, StatusHandled, "已切换渠道", "admin", 2000))

	// 同键日志再次到达。
	ok, err = s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.CreatedAt = 3000 }))
	require.NoError(t, err)
	require.True(t, ok)

	all, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 2, total, "已处置事件不接收新日志，应新建独立事件")

	byID := map[int64]Event{}
	for _, e := range all {
		byID[e.ID] = e
	}
	assert.EqualValues(t, 1, byID[firstID].LogCount, "已处置事件的日志数不得变化")
	assert.Equal(t, StatusHandled, byID[firstID].Status)

	unhandled, total, err := s.ListEvents(ctx, EventFilter{Status: StatusUnhandled}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.NotEqual(t, firstID, unhandled[0].ID)
	assert.EqualValues(t, 1, unhandled[0].LogCount)
}

// TestHandleEventValidation 验证处置必填与状态白名单。
func TestHandleEventValidation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	ok, err := s.IngestLog(ctx, logOf(nil))
	require.NoError(t, err)
	require.True(t, ok)
	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	id := events[0].ID

	assert.Error(t, s.HandleEvent(ctx, id, StatusHandled, "   ", "admin", 2000),
		"处理方案为空白应被拒绝")
	assert.Error(t, s.HandleEvent(ctx, id, "whatever", "理由", "admin", 2000),
		"非法状态应被拒绝")
	assert.ErrorIs(t, s.HandleEvent(ctx, 9999, StatusHandled, "理由", "admin", 2000), sql.ErrNoRows,
		"事件不存在应返回 ErrNoRows")

	require.NoError(t, s.HandleEvent(ctx, id, StatusIgnored, "客户自身参数错误", "admin", 2000))
	ev, err := s.GetEvent(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, StatusIgnored, ev.Status)
	assert.Equal(t, "客户自身参数错误", ev.Resolution)
	assert.Equal(t, "admin", ev.HandledBy)
	assert.EqualValues(t, 2000, ev.HandledAt)
}

// TestReopenConflict 验证改回未处理时的唯一性冲突：
// 同一合并键此刻已有未处理事件时，必须拒绝改回而非产生两个并行未处理事件。
func TestReopenConflict(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 1 }))
	require.NoError(t, err)
	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	firstID := events[0].ID
	require.NoError(t, s.HandleEvent(ctx, firstID, StatusHandled, "处理完毕", "admin", 2000))

	// 同键新日志建了第二个未处理事件。
	_, err = s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.CreatedAt = 3000 }))
	require.NoError(t, err)

	err = s.ReopenEvent(ctx, firstID)
	require.Error(t, err, "已有同键未处理事件时不得改回")
	assert.Contains(t, err.Error(), "未处理事件")

	// 处置掉第二个后，第一个可以改回。
	second, _, err := s.ListEvents(ctx, EventFilter{Status: StatusUnhandled}, 1, 10)
	require.NoError(t, err)
	require.Len(t, second, 1)
	require.NoError(t, s.HandleEvent(ctx, second[0].ID, StatusHandled, "一并处理", "admin", 4000))
	require.NoError(t, s.ReopenEvent(ctx, firstID))

	ev, err := s.GetEvent(ctx, firstID)
	require.NoError(t, err)
	assert.Equal(t, StatusUnhandled, ev.Status)
	assert.Empty(t, ev.Resolution, "改回未处理须清空处置说明")
	assert.EqualValues(t, 0, ev.HandledAt)
}

// TestOutOfOrderIngestKeepsEarliestFirstSeen 验证乱序补拉的旧日志
// 不会把事件首次发生时间推后（first_seen 取 MIN、last_seen 取 MAX）。
func TestOutOfOrderIngestKeepsEarliestFirstSeen(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.CreatedAt = 5000 }))
	require.NoError(t, err)
	_, err = s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.CreatedAt = 4000 }))
	require.NoError(t, err)

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.EqualValues(t, 4000, events[0].FirstSeen, "首次时间取更早值")
	assert.EqualValues(t, 5000, events[0].LastSeen, "最近时间保持最大值")
}

// TestDistinctCountsIgnoreEmptyValues 验证去重统计跳过空值：
// 上游缺 ip / token_id 时不能把「无数据」算成一个受影响对象。
func TestDistinctCountsIgnoreEmptyValues(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) {
		l.SrcLogID = 1
		l.IP, l.TokenID, l.RequestID = "", 0, ""
	}))
	require.NoError(t, err)

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.EqualValues(t, 1, events[0].UserCount)
	assert.EqualValues(t, 0, events[0].TokenCount, "token_id=0 不计入去重")
	assert.EqualValues(t, 0, events[0].IPCount, "空 IP 不计入去重")
	assert.EqualValues(t, 0, events[0].CallCount, "空 request_id 不计入调用数")
}

// TestListEventsFilters 验证列表过滤条件按字段生效。
func TestListEventsFilters(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.StatusCode = 502 }))
	require.NoError(t, err)
	_, err = s.IngestLog(ctx, logOf(func(l *ErrorLog) {
		l.SrcLogID = 2
		l.StationID = "biz2"
		l.StatusCode = 429
		l.RequestID, l.UpstreamRequestID = "req-2", "up-2"
	}))
	require.NoError(t, err)

	cases := []struct {
		name string
		f    EventFilter
		want int64
	}{
		{"不过滤取全部", EventFilter{}, 2},
		{"按业务站过滤", EventFilter{StationID: "biz1"}, 1},
		{"按状态码过滤", EventFilter{StatusCode: 429}, 1},
		{"按状态过滤（均未处理）", EventFilter{Status: StatusUnhandled}, 2},
		{"按请求 ID 反查", EventFilter{RequestID: "req-2"}, 1},
		{"按上游请求 ID 反查", EventFilter{RequestID: "up-2"}, 1},
		{"请求 ID 不存在返回空", EventFilter{RequestID: "req-nope"}, 0},
		{"站点与状态码组合无交集", EventFilter{StationID: "biz2", StatusCode: 502}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, total, err := s.ListEvents(ctx, tc.f, 1, 10)
			require.NoError(t, err)
			assert.EqualValues(t, tc.want, total)
		})
	}
}

// TestFilterByNonFirstRequestID 是请求 ID 反查的核心契约：
// 事件下有 N 条日志即 N 个请求 ID，用第 3 条的请求 ID 也必须能定位到该事件，
// 而不是只匹配事件表快照里的首条——否则客服拿着用户给的请求 ID 多半查不到。
func TestFilterByNonFirstRequestID(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for i, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.RequestID, l.UpstreamRequestID = "req-1", "up-1" }),
		logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.RequestID, l.UpstreamRequestID = "req-2", "up-2" }),
		logOf(func(l *ErrorLog) {
			l.SrcLogID = 3
			l.Username = "bob"
			l.RequestID, l.UpstreamRequestID = "req-3", "up-3"
		}),
	} {
		ok, err := s.IngestLog(ctx, lg)
		require.NoError(t, err, "第 %d 条入库失败", i+1)
		require.True(t, ok)
	}

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "三条同键日志应合并为一个事件")
	wantID := events[0].ID
	assert.Equal(t, "req-1", events[0].FirstRequestID, "事件快照存首条请求 ID")

	for _, rid := range []string{"req-1", "req-2", "req-3", "up-2", "up-3"} {
		t.Run("反查 "+rid, func(t *testing.T) {
			got, n, qErr := s.ListEvents(ctx, EventFilter{RequestID: rid}, 1, 10)
			require.NoError(t, qErr)
			require.EqualValues(t, 1, n)
			assert.Equal(t, wantID, got[0].ID)
		})
	}
}

// TestFilterByRequestIDFindsHandledEvent 锁定反查不受事件已处置影响：
// 客服拿到请求 ID 时事件可能已经处理完，仍要能查到它归属哪个事件与结论。
func TestFilterByRequestIDFindsHandledEvent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	ok, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.RequestID = "req-x" }))
	require.NoError(t, err)
	require.True(t, ok)

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.NoError(t, s.HandleEvent(ctx, events[0].ID, StatusHandled, "已切渠道", "ops", 2000))

	got, n, err := s.ListEvents(ctx, EventFilter{RequestID: "req-x"}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, n, "已处置事件仍可被请求 ID 反查到")
	assert.Equal(t, StatusHandled, got[0].Status)
}

// TestListEventUsers 验证按用户聚合的影响面汇总。
func TestListEventUsers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for _, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.RequestID = "req-1"; l.CreatedAt = 1000 }),
		logOf(func(l *ErrorLog) {
			l.SrcLogID = 2
			l.RequestID, l.CreatedAt = "req-2", 1100
			l.TokenID, l.TokenName = 12, "tk-a2"
		}),
		logOf(func(l *ErrorLog) {
			l.SrcLogID = 3
			l.Username, l.TokenID, l.TokenName = "bob", 22, "tk-b"
			l.RequestID, l.CreatedAt = "req-3", 1200
		}),
	} {
		_, err := s.IngestLog(ctx, lg)
		require.NoError(t, err)
	}

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)

	users, err := s.ListEventUsers(ctx, events[0].ID)
	require.NoError(t, err)
	require.Len(t, users, 2)

	// 报错条数多的排前：alice 两条、bob 一条。
	assert.Equal(t, "alice", users[0].Username)
	assert.EqualValues(t, 2, users[0].LogCount)
	assert.EqualValues(t, 2, users[0].CallCount)
	assert.EqualValues(t, 1000, users[0].FirstSeen)
	assert.EqualValues(t, 1100, users[0].LastSeen)
	assert.Contains(t, users[0].TokenNames, "tk-a")
	assert.Contains(t, users[0].TokenNames, "tk-a2")

	assert.Equal(t, "bob", users[1].Username)
	assert.EqualValues(t, 1, users[1].LogCount)
}

// TestListEventLogsOrderAndPaging 验证事件日志明细按发生时间升序（即调用顺序）。
func TestListEventLogsOrderAndPaging(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for i, ts := range []int64{3000, 1000, 2000} {
		_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) {
			l.SrcLogID = int64(i + 1)
			l.CreatedAt = ts
			l.RequestID = "req-" + string(rune('a'+i))
		}))
		require.NoError(t, err)
	}

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	eventID := events[0].ID

	logs, total, err := s.ListEventLogs(ctx, eventID, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, logs, 3)
	assert.EqualValues(t, 1000, logs[0].CreatedAt)
	assert.EqualValues(t, 2000, logs[1].CreatedAt)
	assert.EqualValues(t, 3000, logs[2].CreatedAt)
	assert.Equal(t, eventID, logs[0].EventID, "日志须回写所属事件 ID")

	// 第二页只剩一条，验证分页偏移正确。
	page2, _, err := s.ListEventLogs(ctx, eventID, 2, 2)
	require.NoError(t, err)
	require.Len(t, page2, 1)
	assert.EqualValues(t, 3000, page2[0].CreatedAt)
}

// TestLatestLogTime 验证拉取游标：返回该站已入库日志的最大发生时间，空库返回 0。
func TestLatestLogTime(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	ts, err := s.LatestLogTime(ctx, "biz1")
	require.NoError(t, err)
	assert.EqualValues(t, 0, ts, "空库应返回 0 以便回落默认窗口")

	_, err = s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.CreatedAt = 1500 }))
	require.NoError(t, err)
	_, err = s.IngestLog(ctx, logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.CreatedAt = 1200 }))
	require.NoError(t, err)
	// 另一站更晚的日志不得影响本站游标。
	_, err = s.IngestLog(ctx, logOf(func(l *ErrorLog) {
		l.StationID = "biz2"
		l.SrcLogID = 3
		l.CreatedAt = 9999
	}))
	require.NoError(t, err)

	ts, err = s.LatestLogTime(ctx, "biz1")
	require.NoError(t, err)
	assert.EqualValues(t, 1500, ts)
}

// TestGetEventNotFound 验证取不存在的事件返回 ErrNoRows，供 handler 转 404。
func TestGetEventNotFound(t *testing.T) {
	s := newTestStore(t)
	_, err := s.GetEvent(context.Background(), 12345)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

// TestParseStatusFromOther 验证状态码解析：上游未提独立列，只能从 other JSON 取。
func TestParseStatusFromOther(t *testing.T) {
	tests := []struct {
		name  string
		other string
		want  int
	}{
		{"正常解析", `{"status_code":502,"frt":120}`, 502},
		{"空串", "", 0},
		{"非法 JSON", `{oops`, 0},
		{"无该字段", `{"frt":120}`, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, parseStatusFromOther(tc.other))
		})
	}
}

// TestErrorLogCarriesDetailFields 锁定详情弹窗所需字段的存取往返。
// 这些列（计费/tokens/耗时/流式/分组）本身不参与合并与告警，纯为详情弹窗复用
// 日志归集的卡片渲染而采集；漏存任一列，弹窗对应卡片就会静默显示 '-'。
func TestErrorLogCarriesDetailFields(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.IngestLog(ctx, logOf(func(l *ErrorLog) {
		l.LogType, l.Quota, l.PromptTokens, l.CompletionTokens = 5, 12345, 100, 200
		l.UseTime, l.IsStream, l.Group = 7, true, "vip"
	}))
	require.NoError(t, err)

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)

	logs, _, err := s.ListEventLogs(ctx, events[0].ID, 1, 10)
	require.NoError(t, err)
	require.Len(t, logs, 1)

	lg := logs[0]
	assert.EqualValues(t, 5, lg.LogType)
	assert.EqualValues(t, 12345, lg.Quota)
	assert.EqualValues(t, 100, lg.PromptTokens)
	assert.EqualValues(t, 200, lg.CompletionTokens)
	assert.EqualValues(t, 7, lg.UseTime)
	assert.True(t, lg.IsStream)
	assert.Equal(t, "vip", lg.Group)
}

// TestErrorLogDetailFieldsDefaultZero 验证未采集这些字段的日志（存量数据）
// 回读为零值而非报错——旧库 ADD COLUMN 的默认值必须能被正常 scan。
func TestErrorLogDetailFieldsDefaultZero(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.IngestLog(ctx, logOf(nil))
	require.NoError(t, err)

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	logs, _, err := s.ListEventLogs(ctx, events[0].ID, 1, 10)
	require.NoError(t, err)
	require.Len(t, logs, 1)

	assert.Zero(t, logs[0].Quota)
	assert.Zero(t, logs[0].UseTime)
	assert.False(t, logs[0].IsStream)
	assert.Empty(t, logs[0].Group)
}

// TestListEventsFiltersByLastSeen 锁定「最近触发」筛选与既有「存续期重叠」的语义差别。
//
// 两者容易混淆：一个从很早开始、至今仍在报的事件，在存续期重叠下命中，
// 但若最近一次触发早于区间下界，「最近触发」就不该命中。这个差别正是筛选器的用途
// （「最近还在报的是哪些」而非「这段时间有哪些在发生」），故用同一份数据对照验证。
func TestListEventsFiltersByLastSeen(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// 老事件：很早触发，最近一次也早（1000~1100）。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 1
		l.RequestID = "old-1"
		l.CreatedAt = 1000
		l.ChannelID = 1
	}))
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 2
		l.RequestID = "old-2"
		l.CreatedAt = 1100
		l.ChannelID = 1
	}))
	// 新事件：最近一次触发很晚（5000）。不同渠道以免与老事件合并。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.SrcLogID = 3
		l.RequestID = "new-1"
		l.CreatedAt = 5000
		l.ChannelID = 2
	}))

	// last_from=2000：只有最近一次触发晚于 2000 的新事件命中。
	got, _, err := s.ListEvents(ctx, EventFilter{LastFromSec: 2000}, 1, 10)
	require.NoError(t, err)
	require.Len(t, got, 1, "只应命中最近触发晚于 2000 的事件")
	assert.EqualValues(t, 5000, got[0].LastSeen)

	// 对照：同样的下界走存续期重叠（StartSec），老事件的 last_seen=1100 < 2000
	// 也不命中——这里两者恰好一致，因为 StartSec 也是打在 last_seen 上。
	// 真正的差别在上界：见下。
	got, _, err = s.ListEvents(ctx, EventFilter{StartSec: 2000}, 1, 10)
	require.NoError(t, err)
	assert.Len(t, got, 1)

	// 上界的差别：EndSec 打 first_seen，LastToSec 打 last_seen。
	// 新事件 first_seen=last_seen=5000，老事件 first_seen=1000、last_seen=1100。
	// end=1050：老事件 first_seen<=1050 命中（存续期与区间有重叠）。
	got, _, err = s.ListEvents(ctx, EventFilter{EndSec: 1050}, 1, 10)
	require.NoError(t, err)
	require.Len(t, got, 1, "存续期重叠：老事件起始早于上界，命中")
	assert.EqualValues(t, 1000, got[0].FirstSeen)

	// last_to=1050：老事件 last_seen=1100 > 1050，不命中——最近一次触发晚于上界。
	got, _, err = s.ListEvents(ctx, EventFilter{LastToSec: 1050}, 1, 10)
	require.NoError(t, err)
	assert.Empty(t, got, "最近触发筛选：老事件最近一次晚于上界，不该命中")

	// 两端同时给，取交集。
	got, _, err = s.ListEvents(ctx, EventFilter{LastFromSec: 1000, LastToSec: 2000}, 1, 10)
	require.NoError(t, err)
	require.Len(t, got, 1, "区间应框住老事件的最近触发时刻 1100")
	assert.EqualValues(t, 1100, got[0].LastSeen)
}
