package errmon

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeNotifier 记录每次推送的 markdown，失败可注入。
type fakeNotifier struct {
	sent []string
	err  error
}

func (f *fakeNotifier) Send(_ context.Context, markdown string) error {
	f.sent = append(f.sent, markdown)
	return f.err
}

// newNotifyFixture 组装一个带通知器的 job：单业务站 + 可控时钟 + 固定 baseURL。
func newNotifyFixture(t *testing.T, rows []upstream.LogRow, now int64) (*PollJob, *Store, *fakeNotifier) {
	t.Helper()
	s := newTestStore(t)
	n := &fakeNotifier{}
	reg := station.New([]station.Station{{ID: "biz1", Name: "智源业务站"}}, "")
	up := &fakeUpstream{rows: rows}
	j := NewPollJob(s, func(string) upstream.Upstream { return up }, reg, n,
		"https://ops.example.com", nil)
	j.now = func() int64 { return now }
	j.alertGate.now = func() int64 { return now }
	return j, s, n
}

// TestAlertContainsAllRequiredFields 验证钉钉文案含全部约定字段：
// 令牌、模型、渠道、报错内容、数据站名、快速处理链接、触发时间。
// 这是与需求方约定的告警内容契约，缺任一项接收方无法判断该找谁。
func TestAlertContainsAllRequiredFields(t *testing.T) {
	j, _, n := newNotifyFixture(t, []upstream.LogRow{{
		ID: 1, Type: 5, CreatedAt: 900, Username: "alice",
		TokenID: 552, TokenName: "生产令牌", ModelName: "gpt-4o",
		ChannelID: 7, ChannelName: "Azure-East", RequestID: "req-1",
		Content: "upstream returned 502 bad gateway",
		Other:   `{"status_code":502}`,
	}}, 1000)

	require.NoError(t, j.runOnce(context.Background()))
	require.Len(t, n.sent, 1, "应推送一条告警")

	md := n.sent[0]
	assert.Contains(t, md, "智源业务站", "缺数据站名")
	assert.Contains(t, md, "gpt-4o", "缺模型")
	assert.Contains(t, md, "Azure-East", "缺渠道")
	assert.Contains(t, md, "502", "缺状态码")
	assert.Contains(t, md, "upstream returned 502 bad gateway", "缺报错内容")
	assert.Contains(t, md, "https://ops.example.com/f/errmon/detail?event=", "缺快速处理链接")
	assert.Contains(t, md, "触发时间", "缺触发时间")
	// created_at=900 → 东八区 1970-01-01 08:15:00。固定时区而非跟随容器 TZ，
	// 否则 UTC 环境下会少 8 小时，接收方对不上业务站日志时间。
	assert.Contains(t, md, "1970-01-01 08:15:00", "触发时间应按东八区展示")
}

// TestAlertShowsBothTimesWhenRecurring 验证事件多次触发时，
// 告警同时给首次与最近触发时间及累计条数——收敛到第 2/3 报时接收方要判断问题起止。
func TestAlertShowsBothTimesWhenRecurring(t *testing.T) {
	j, _, n := newNotifyFixture(t, []upstream.LogRow{
		{ID: 1, Type: 5, CreatedAt: 900, Username: "alice", TokenID: 11,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "r1", Content: "boom",
			Other: `{"status_code":502}`},
		{ID: 2, Type: 5, CreatedAt: 960, Username: "bob", TokenID: 22,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "r2", Content: "boom",
			Other: `{"status_code":502}`},
	}, 1000)

	require.NoError(t, j.runOnce(context.Background()))
	require.Len(t, n.sent, 1)

	md := n.sent[0]
	assert.Contains(t, md, "首次触发", "多次触发应显示首次时间")
	assert.Contains(t, md, "最近触发", "多次触发应显示最近时间")
	assert.Contains(t, md, "1970-01-01 08:15:00", "首次触发时间")
	assert.Contains(t, md, "1970-01-01 08:16:00", "最近触发时间")
	assert.Contains(t, md, "累计 2 条")
}

// TestFormatAlertTimeZeroReturnsEmpty 验证时间为 0 时返回空串，
// 由模板省略该行，而不是在告警里印出 1970。
func TestFormatAlertTimeZeroReturnsEmpty(t *testing.T) {
	assert.Empty(t, formatAlertTime(0))
	assert.Empty(t, formatAlertTime(-1))
	assert.NotEmpty(t, formatAlertTime(1))
}

// TestAlert4xxCarriesToken 验证 4xx 报错的告警带令牌名——客服要凭令牌名
// 找到首个触发的客户。合并键取消分档后 4xx 与 5xx 走同一条文案路径，
// 令牌取事件首条日志的快照。
func TestAlert4xxCarriesToken(t *testing.T) {
	j, _, n := newNotifyFixture(t, []upstream.LogRow{{
		ID: 1, Type: 5, CreatedAt: 900, Username: "bob",
		TokenID: 88, TokenName: "测试令牌", ModelName: "gpt-4",
		RequestID: "req-x", Content: "rate limit exceeded",
		Other: `{"status_code":429}`,
	}}, 1000)

	require.NoError(t, j.runOnce(context.Background()))
	require.Len(t, n.sent, 1)
	assert.Contains(t, n.sent[0], "测试令牌", "告警须带触发用户的令牌名")
	assert.Contains(t, n.sent[0], "429", "须带状态码")
	assert.Contains(t, n.sent[0], "rate limit exceeded", "须带报错内容")
}

// TestHandledEventStopsAlerting 验证事件处置后不再推送——本次需求的核心约束。
func TestHandledEventStopsAlerting(t *testing.T) {
	j, s, n := newNotifyFixture(t, []upstream.LogRow{{
		ID: 1, Type: 5, CreatedAt: 900, Username: "alice", TokenID: 11,
		ChannelID: 7, ModelName: "gpt-4", RequestID: "req-1",
		Content: "boom", Other: `{"status_code":502}`,
	}}, 1000)
	ctx := context.Background()

	require.NoError(t, j.runOnce(ctx))
	require.Len(t, n.sent, 1, "首轮应推送")

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.NoError(t, s.HandleEvent(ctx, events[0].ID, StatusHandled, "已联系上游修复", "ops", 1100))

	// 处置后即便时间推进很久，也不该再推。
	j.now = func() int64 { return 100000 }
	j.alertGate.now = func() int64 { return 100000 }
	require.NoError(t, j.runOnce(ctx))
	assert.Len(t, n.sent, 1, "已处置事件不应再推送")
}

// TestHandleEventClearsGateState 验证处置会清掉收敛记录，
// 使事件改回未处理后从首报重新计次，而不是沿用已发过的静默态。
func TestHandleEventClearsGateState(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, err := s.IngestLog(ctx, ErrorLog{
		StationID: "biz1", SrcLogID: 1, CreatedAt: 900, StatusCode: 502, Content: "x",
	})
	require.NoError(t, err)
	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	id := events[0].ID
	require.NoError(t, s.UpsertAlertState(ctx, AlertState{EventID: id, SentCount: 3, LastAt: 500}))

	require.NoError(t, s.HandleEvent(ctx, id, StatusHandled, "修好了", "ops", 1000))
	_, found, err := s.GetAlertState(ctx, id)
	require.NoError(t, err)
	assert.False(t, found, "处置后收敛记录应被清除")
}

// TestReopenEventClearsGateState 验证改回未处理同样重置收敛态。
func TestReopenEventClearsGateState(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.IngestLog(ctx, ErrorLog{
		StationID: "biz1", SrcLogID: 1, CreatedAt: 900, StatusCode: 502, Content: "x",
	})
	require.NoError(t, err)
	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	id := events[0].ID

	require.NoError(t, s.HandleEvent(ctx, id, StatusHandled, "修好了", "ops", 1000))
	require.NoError(t, s.UpsertAlertState(ctx, AlertState{EventID: id, SentCount: 3, LastAt: 500}))
	require.NoError(t, s.ReopenEvent(ctx, id))

	_, found, err := s.GetAlertState(ctx, id)
	require.NoError(t, err)
	assert.False(t, found, "改回未处理后收敛记录应被清除")
}

// TestMergedLogsAlertOnce 验证合并进同一事件的后续报错不重复推送：
// 同一合并键的第 2、3 条日志只累加事件，不触发新告警（受收敛门控约束）。
func TestMergedLogsAlertOnce(t *testing.T) {
	rows := []upstream.LogRow{
		{ID: 1, Type: 5, CreatedAt: 900, Username: "alice", TokenID: 11,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "r1", Content: "boom",
			Other: `{"status_code":502}`},
		{ID: 2, Type: 5, CreatedAt: 901, Username: "bob", TokenID: 22,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "r2", Content: "boom",
			Other: `{"status_code":502}`},
		{ID: 3, Type: 5, CreatedAt: 902, Username: "carol", TokenID: 33,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "r3", Content: "boom",
			Other: `{"status_code":502}`},
	}
	j, s, n := newNotifyFixture(t, rows, 1000)
	ctx := context.Background()

	require.NoError(t, j.runOnce(ctx))

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "3 条同渠道 502 应合并为 1 个事件")
	assert.EqualValues(t, 3, events[0].LogCount)
	assert.Len(t, n.sent, 1, "合并进同一事件只告警一次")
}

// TestNotifyFailureDoesNotBreakRound 验证推送失败不影响本轮入库与归集
// （网络抖动不该让采集回滚）。
func TestNotifyFailureDoesNotBreakRound(t *testing.T) {
	j, s, n := newNotifyFixture(t, []upstream.LogRow{{
		ID: 1, Type: 5, CreatedAt: 900, Username: "alice", TokenID: 11,
		ChannelID: 7, ModelName: "gpt-4", RequestID: "r1", Content: "boom",
		Other: `{"status_code":502}`,
	}}, 1000)
	n.err = fmt.Errorf("webhook 502")

	require.NoError(t, j.runOnce(context.Background()), "推送失败不应让 runOnce 报错")

	_, total, err := s.ListEvents(context.Background(), EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total, "事件仍应正常入库")
}

// TestNilNotifierSkipsPush 验证未配置钉钉时（notifier 为 nil）采集正常、不 panic。
func TestNilNotifierSkipsPush(t *testing.T) {
	s := newTestStore(t)
	reg := station.New([]station.Station{{ID: "biz1", Name: "业务站"}}, "")
	up := &fakeUpstream{rows: []upstream.LogRow{{
		ID: 1, Type: 5, CreatedAt: 900, ChannelID: 7, RequestID: "r1",
		Other: `{"status_code":502}`,
	}}}
	j := NewPollJob(s, func(string) upstream.Upstream { return up }, reg, nil, "", nil)
	j.now = func() int64 { return 1000 }

	require.NoError(t, j.runOnce(context.Background()))
	_, total, err := s.ListEvents(context.Background(), EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
}

// TestDetailURLWithoutBaseURL 验证未配 baseURL 时链接退化为相对路径而非空串——
// 接收方仍能看出该去哪个页面。
func TestDetailURLWithoutBaseURL(t *testing.T) {
	j := &PollJob{}
	assert.Equal(t, "/f/errmon/detail?event=42", j.detailURL(42))
}

// TestErrorLabelTruncatesLongContent 验证超长报错内容被截断：
// 钉钉 markdown 单行过长会折行成不可读的一片。
func TestErrorLabelTruncatesLongContent(t *testing.T) {
	long := strings.Repeat("超", 300)
	got := errorLabel(500, long)
	assert.LessOrEqual(t, len([]rune(got)), 130, "应被截断")
	assert.Contains(t, got, "…", "截断处应有省略号")
	assert.True(t, strings.HasPrefix(got, "500 "), "应保留状态码前缀")
}

// TestChannelLabelFallback 验证渠道名缺失时的回落顺序：名字 → #ID → 占位符。
func TestChannelLabelFallback(t *testing.T) {
	assert.Equal(t, "Azure", channelLabel(7, "Azure"))
	assert.Equal(t, "#7", channelLabel(7, ""), "无名字回落 #ID")
	assert.Equal(t, "—", channelLabel(0, ""), "两者皆无用占位符")
}

// TestPollAndAlertIgnores401And403 验证 401/403 报错既不创建事件也不推送告警，
// 同时不影响同批其他状态码（如 502）正常建事件与告警。
func TestPollAndAlertIgnores401And403(t *testing.T) {
	j, s, n := newNotifyFixture(t, []upstream.LogRow{
		{ID: 1, Type: 5, CreatedAt: 900, Username: "alice", TokenID: 11, TokenName: "tk-401",
			ChannelID: 7, ModelName: "gpt-4", RequestID: "req-401",
			Content: "invalid api key", Other: `{"status_code":401}`},
		{ID: 2, Type: 5, CreatedAt: 901, Username: "bob", TokenID: 22, TokenName: "tk-403",
			ChannelID: 7, ModelName: "gpt-4", RequestID: "req-403",
			Content: "forbidden", Other: `{"status_code":403}`},
		{ID: 3, Type: 5, CreatedAt: 902, Username: "carol", TokenID: 33, TokenName: "tk-502",
			ChannelID: 8, ModelName: "gpt-4o", RequestID: "req-502",
			Content: "bad gateway", Other: `{"status_code":502}`},
	}, 1000)
	ctx := context.Background()

	require.NoError(t, j.runOnce(ctx))

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "401 与 403 不得创建事件，仅 502 入库建事件")
	assert.Equal(t, 502, events[0].StatusCode)

	require.Len(t, n.sent, 1, "只应推送 502 告警，401/403 不得报警")
	assert.Contains(t, n.sent[0], "502")
	assert.NotContains(t, n.sent[0], "401")
	assert.NotContains(t, n.sent[0], "403")
}

// TestPushUnhandledAlertsSkipsExisting401And403 验证即便库里已有未处理的 401/403 存量事件，
// 轮询推告警时也必须跳过，不得触发钉钉报警或写入收敛态。
func TestPushUnhandledAlertsSkipsExisting401And403(t *testing.T) {
	j, s, n := newNotifyFixture(t, nil, 1000)
	ctx := context.Background()

	for i, code := range []int{401, 403} {
		_, err := s.db.ExecContext(ctx,
			`INSERT INTO error_event(
				merge_key, merge_kind, station_id, status_code, channel_id, channel_name,
				model_name, username, token_name, first_content,
				first_request_id, first_upstream_request_id, first_seen, last_seen,
				log_count, status, created_at
			) VALUES (?,'','biz1',?,7,'ch-7','gpt-4','alice','tk','err','r1','u1',900,900,1,'unhandled',900)`,
			fmt.Sprintf("legacy-%d", i), code)
		require.NoError(t, err)
	}

	require.NoError(t, j.runOnce(ctx))
	assert.Empty(t, n.sent, "存量 401/403 未处理事件不得触发告警")

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	for _, ev := range events {
		_, found, gateErr := s.GetAlertState(ctx, ev.ID)
		require.NoError(t, gateErr)
		assert.False(t, found, "跳过的 401/403 事件不应写入 alert_state")
	}
}

// TestRealertPushesAgainAfterBurst 端到端验证再次告警：首报后事件一直未处置，
// 开启阈值后窗口内批量复发会再推一条「再次告警」，文案带次序、新增条数与重发规则。
func TestRealertPushesAgainAfterBurst(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	n := &fakeNotifier{}
	reg := station.New([]station.Station{{ID: "biz1", Name: "智源业务站"}}, "")
	up := &fakeUpstream{rows: []upstream.LogRow{{ID: 1, Type: 5, CreatedAt: 900,
		ChannelID: 7, ModelName: "gpt-4", Content: "boom", Other: `{"status_code":502}`}}}
	j := NewPollJob(s, func(string) upstream.Upstream { return up }, reg, n, "", nil)
	var now int64 = 1000
	j.now = func() int64 { return now }
	j.alertGate.now = func() int64 { return now }
	require.NoError(t, s.SaveConfig(ctx, Config{RealertWindowMin: 10, RealertMinLogs: 3}, "ops", 1000))

	require.NoError(t, j.runOnce(ctx))
	require.Len(t, n.sent, 1, "首报")
	assert.Contains(t, n.sent[0], "3 条将再次提醒", "首报尾注应说明重发规则")

	// 10 天后同一合并键批量复发 3 条。
	now = 10 * 86400
	up.rows = nil
	for i := int64(0); i < 3; i++ {
		up.rows = append(up.rows, upstream.LogRow{ID: 100 + i, Type: 5, CreatedAt: now - 60 + i,
			ChannelID: 7, ModelName: "gpt-4", Content: "boom", Other: `{"status_code":502}`})
	}
	require.NoError(t, j.runOnce(ctx))
	require.Len(t, n.sent, 2, "窗口内批量复发应再次告警")
	md := n.sent[1]
	assert.Contains(t, md, "报错事件再次告警")
	assert.Contains(t, md, "第 2 次")
	assert.Contains(t, md, "新增 **3** 条")
	assert.Contains(t, md, "累计 4 条")

	events, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.Len(t, events, 1, "复发报错应合并进原事件而非新建")
}
