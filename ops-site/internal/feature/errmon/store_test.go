package errmon

import (
	"context"
	"database/sql"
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

// logOf 造一条测试日志。默认值凑成公共故障档（502），调用方按需覆盖字段。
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

// TestMergeKeyOf 锁定两档合并键的分档边界与字段构成。
// 公共档必须不含用户维度，否则详情页「影响 N 个用户」恒为 1。
func TestMergeKeyOf(t *testing.T) {
	tests := []struct {
		name     string
		log      ErrorLog
		wantKind string
		wantKey  string
	}{
		{
			name:     "502 走公共档，键不含用户与令牌",
			log:      logOf(nil),
			wantKind: KindPublic,
			wantKey:  "public|biz1|7|gpt-4|502",
		},
		{
			name:     "500 是公共档下界，包含在内",
			log:      logOf(func(l *ErrorLog) { l.StatusCode = 500 }),
			wantKind: KindPublic,
			wantKey:  "public|biz1|7|gpt-4|500",
		},
		{
			name:     "499 落用户档，键含用户与令牌、不含渠道模型",
			log:      logOf(func(l *ErrorLog) { l.StatusCode = 499 }),
			wantKind: KindUser,
			wantKey:  "user|biz1|alice|11|499",
		},
		{
			name:     "401 令牌失效走用户档",
			log:      logOf(func(l *ErrorLog) { l.StatusCode = 401 }),
			wantKind: KindUser,
			wantKey:  "user|biz1|alice|11|401",
		},
		{
			name:     "状态码缺失(0)按用户档处理，避免归入公共故障",
			log:      logOf(func(l *ErrorLog) { l.StatusCode = 0 }),
			wantKind: KindUser,
			wantKey:  "user|biz1|alice|11|0",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind, key := mergeKeyOf(tc.log)
			assert.Equal(t, tc.wantKind, kind)
			assert.Equal(t, tc.wantKey, key)
		})
	}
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
	assert.Equal(t, KindPublic, ev.MergeKind)
	assert.EqualValues(t, 3, ev.LogCount, "累计日志数按条累加")
	assert.EqualValues(t, 2, ev.UserCount, "影响用户去重后为 2")
	assert.EqualValues(t, 2, ev.TokenCount)
	assert.EqualValues(t, 2, ev.IPCount)
	assert.EqualValues(t, 3, ev.CallCount, "三个不同 request_id = 三次调用")
	assert.EqualValues(t, 1000, ev.FirstSeen)
	assert.EqualValues(t, 1020, ev.LastSeen, "最近发生时间随新日志推进")
	assert.Equal(t, "alice", ev.Username, "触发用户固定为首条日志的用户")
}

// TestUserEventSplitsByUser 验证用户侧档按用户+令牌拆分，
// 不会把两个人的余额不足/令牌失效错误合成一个大事件。
func TestUserEventSplitsByUser(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	base := func(l *ErrorLog) { l.StatusCode = 401; l.Content = "invalid token" }
	for _, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { base(l); l.SrcLogID = 1 }),
		logOf(func(l *ErrorLog) {
			base(l)
			l.SrcLogID = 2
			l.Username, l.TokenID = "bob", 22
		}),
	} {
		ok, err := s.IngestLog(ctx, lg)
		require.NoError(t, err)
		require.True(t, ok)
	}

	_, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total, "不同用户的用户侧错误必须是两个独立事件")
}

// TestSameUserDifferentTokenSplits 锁定用户档把令牌纳入键：
// 同一用户换令牌后仍报同样的错，属于两个待处置对象（可能只有一个令牌配置有问题）。
func TestSameUserDifferentTokenSplits(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for _, lg := range []ErrorLog{
		logOf(func(l *ErrorLog) { l.SrcLogID = 1; l.StatusCode = 403; l.TokenID = 11 }),
		logOf(func(l *ErrorLog) { l.SrcLogID = 2; l.StatusCode = 403; l.TokenID = 12 }),
	} {
		ok, err := s.IngestLog(ctx, lg)
		require.NoError(t, err)
		require.True(t, ok)
	}

	_, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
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
		l.StatusCode = 401
	}))
	require.NoError(t, err)

	cases := []struct {
		name string
		f    EventFilter
		want int64
	}{
		{"不过滤取全部", EventFilter{}, 2},
		{"按业务站过滤", EventFilter{StationID: "biz1"}, 1},
		{"按合并档过滤", EventFilter{MergeKind: KindPublic}, 1},
		{"按状态码过滤", EventFilter{StatusCode: 401}, 1},
		{"按状态过滤（均未处理）", EventFilter{Status: StatusUnhandled}, 2},
		{"站点与档位组合无交集", EventFilter{StationID: "biz2", MergeKind: KindPublic}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, total, err := s.ListEvents(ctx, tc.f, 1, 10)
			require.NoError(t, err)
			assert.EqualValues(t, tc.want, total)
		})
	}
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
