package errmon

import (
	"context"
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeUpstream 只实现本测试用到的 LogList，其余方法由嵌入的接口占位（调用即 panic，
// 说明被测代码走了不该走的路径）。
type fakeUpstream struct {
	upstream.Upstream
	rows []upstream.LogRow
	err  error
	// calls 记录每次 LogList 的过滤条件与分页，用于断言窗口边界与翻页行为。
	calls []logListCall
}

type logListCall struct {
	filter   upstream.LogFilter
	page     int
	pageSize int
}

func (f *fakeUpstream) LogList(_ context.Context, filter upstream.LogFilter, page, pageSize int) ([]upstream.LogRow, int64, error) {
	f.calls = append(f.calls, logListCall{filter: filter, page: page, pageSize: pageSize})
	if f.err != nil {
		return nil, 0, f.err
	}
	// 只在第一页返回数据，模拟单页取尽。
	if page > 1 {
		return nil, 0, nil
	}
	return f.rows, int64(len(f.rows)), nil
}

// newPollFixture 组装一个只含业务站的注册表与可控时钟的 job。
func newPollFixture(t *testing.T, up upstream.Upstream, stations []station.Station, now int64) (*PollJob, *Store) {
	t.Helper()
	s := newTestStore(t)
	reg := station.New(stations, "")
	j := NewPollJob(s, func(string) upstream.Upstream { return up }, reg, nil, "", nil)
	j.now = func() int64 { return now }
	return j, s
}

// TestPollStationOnlyPullsBusinessStations 验证只拉非主站：
// 主站报错不创建客户侧事件，仅在链路追溯时实时查询。
func TestPollStationOnlyPullsBusinessStations(t *testing.T) {
	up := &fakeUpstream{rows: []upstream.LogRow{
		{ID: 1, Type: 5, CreatedAt: 900, Username: "alice", TokenID: 11,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "req-1", Other: `{"status_code":502}`},
	}}
	j, s := newPollFixture(t, up, []station.Station{
		{ID: "biz1", Name: "业务站1", IsMain: false},
		{ID: "main1", Name: "主站1", IsMain: true},
	}, 1000)

	require.NoError(t, j.runOnce(context.Background()))

	// 只应对 biz1 发起过拉取（主站被 BusinessStations 排除）。
	require.Len(t, up.calls, 1, "只应拉取一个业务站")

	events, total, err := s.ListEvents(context.Background(), EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.Equal(t, "biz1", events[0].StationID)
}

// TestPollStationWindowAndFilter 验证拉取窗口与过滤条件：
// 只拉 type=5；右边界回退 ingestLagSec 留上游落库缓冲；空库左边界回落默认窗口。
func TestPollStationWindowAndFilter(t *testing.T) {
	const now = 100000
	up := &fakeUpstream{}
	j, _ := newPollFixture(t, up, []station.Station{{ID: "biz1", IsMain: false}}, now)

	require.NoError(t, j.runOnce(context.Background()))
	require.Len(t, up.calls, 1)

	c := up.calls[0]
	assert.Equal(t, logTypeError, c.filter.Type, "只拉错误日志")
	assert.EqualValues(t, now-ingestLagSec, c.filter.EndSec, "右边界须回退落库缓冲")
	assert.EqualValues(t, now-ingestLagSec-defaultWindowSec, c.filter.StartSec,
		"空库左边界回落默认窗口")
	assert.Equal(t, fetchPageSize, c.pageSize)
}

// TestPollStationUsesCursor 验证第二轮以已入库最大 created_at 为左边界，
// 且不做 +1 秒偏移（同秒重复由唯一索引兜住，偏移会漏同秒日志）。
func TestPollStationUsesCursor(t *testing.T) {
	const now = 100000
	up := &fakeUpstream{rows: []upstream.LogRow{
		{ID: 1, Type: 5, CreatedAt: 99000, Username: "alice", TokenID: 11,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "req-1", Other: `{"status_code":502}`},
	}}
	j, _ := newPollFixture(t, up, []station.Station{{ID: "biz1", IsMain: false}}, now)

	require.NoError(t, j.runOnce(context.Background()))
	up.calls = nil
	// 第二轮：游标应为上一轮入库日志的 created_at。
	require.NoError(t, j.runOnce(context.Background()))

	require.Len(t, up.calls, 1)
	assert.EqualValues(t, 99000, up.calls[0].filter.StartSec, "左边界取游标原值，不加偏移")
}

// TestPollStationCapsCatchUp 验证停机较久后单轮回溯跨度被限制，
// 避免一次拉取几天的日志把上游打满。
func TestPollStationCapsCatchUp(t *testing.T) {
	const now = 10_000_000
	up := &fakeUpstream{rows: []upstream.LogRow{
		{ID: 1, Type: 5, CreatedAt: 1000, Username: "alice", TokenID: 11,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "req-1", Other: `{"status_code":502}`},
	}}
	j, _ := newPollFixture(t, up, []station.Station{{ID: "biz1", IsMain: false}}, now)

	// 先入一条很旧的日志，把游标压到远古。
	require.NoError(t, j.runOnce(context.Background()))
	up.calls = nil
	require.NoError(t, j.runOnce(context.Background()))

	require.Len(t, up.calls, 1)
	to := int64(now - ingestLagSec)
	assert.EqualValues(t, to-maxCatchUpSec, up.calls[0].filter.StartSec,
		"单轮回溯跨度须被 maxCatchUpSec 限制")
}

// TestRunOnceContinuesAfterStationError 验证单站失败不影响其他站：
// job 出错只记 log + 跳过本轮，不中断调度。
func TestRunOnceContinuesAfterStationError(t *testing.T) {
	s := newTestStore(t)
	okUp := &fakeUpstream{rows: []upstream.LogRow{
		{ID: 1, Type: 5, CreatedAt: 900, Username: "alice", TokenID: 11,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "req-1", Other: `{"status_code":502}`},
	}}
	badUp := &fakeUpstream{err: errors.New("上游不可达")}

	reg := station.New([]station.Station{
		{ID: "bad", IsMain: false},
		{ID: "good", IsMain: false},
	}, "")
	j := NewPollJob(s, func(id string) upstream.Upstream {
		if id == "bad" {
			return badUp
		}
		return okUp
	}, reg, nil, "", nil)
	j.now = func() int64 { return 1000 }

	require.NoError(t, j.runOnce(context.Background()), "单站失败不应让整轮返回错误")

	events, total, err := s.ListEvents(context.Background(), EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "失败站不阻断正常站入库")
	assert.Equal(t, "good", events[0].StationID)
}

// TestPollStationSkipsNilUpstream 验证站点未配置上游（工厂返回 nil）时安全跳过，
// 不 panic、不报错。
func TestPollStationSkipsNilUpstream(t *testing.T) {
	s := newTestStore(t)
	reg := station.New([]station.Station{{ID: "biz1", IsMain: false}}, "")
	j := NewPollJob(s, func(string) upstream.Upstream { return nil }, reg, nil, "", nil)
	j.now = func() int64 { return 1000 }

	require.NoError(t, j.runOnce(context.Background()))
	_, total, err := s.ListEvents(context.Background(), EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 0, total)
}

// TestToErrorLog 验证上游日志行到本地报错日志的字段映射，
// 特别是 status_code 必须从 other JSON 解析（上游未提独立列）。
func TestToErrorLog(t *testing.T) {
	row := upstream.LogRow{
		ID: 42, Type: 5, CreatedAt: 1700000000,
		ChannelID: 7, ChannelName: "ch-7", Username: "alice",
		TokenName: "tk-a", TokenID: 11, ModelName: "gpt-4",
		IP: "10.0.0.1", RequestID: "req-1", UpstreamRequestID: "up-1",
		Content: "upstream unavailable", Other: `{"status_code":503}`,
	}

	got := toErrorLog("biz1", row, 1700000009)

	assert.Equal(t, "biz1", got.StationID)
	assert.EqualValues(t, 42, got.SrcLogID, "上游 logs.id 存为 src_log_id 作幂等键")
	assert.EqualValues(t, 1700000000, got.CreatedAt)
	assert.EqualValues(t, 1700000009, got.IngestedAt)
	assert.Equal(t, 503, got.StatusCode, "status_code 从 other JSON 解析")
	assert.Equal(t, "alice", got.Username)
	assert.EqualValues(t, 11, got.TokenID)
	assert.Equal(t, "tk-a", got.TokenName)
	assert.Equal(t, "10.0.0.1", got.IP)
	assert.Equal(t, "req-1", got.RequestID)
	assert.Equal(t, "up-1", got.UpstreamRequestID)
	assert.Equal(t, "upstream unavailable", got.Content)
	assert.Equal(t, row.Other, got.Other, "原始 other 完整保留供后续排查")
}

// TestBackfillIgnoresCursorAndCatchUpLimit 是手动回溯与定时轮询的隔离契约。
//
// 定时轮询把窗口夹在 maxCatchUpSec（1 小时）内、且左边界取游标；回溯必须无视两者，
// 否则「回溯最近 3 天」实际只会拉最近 1 小时——联调时表现为怎么拉都是 0 条。
func TestBackfillIgnoresCursorAndCatchUpLimit(t *testing.T) {
	const now = 3 * 86400
	up := &fakeUpstream{}
	j, s := newPollFixture(t, up, []station.Station{
		{ID: "biz1", Name: "业务站1", IsMain: false},
	}, now)
	ctx := context.Background()

	// 先塞一条「近期」日志把游标推到 now-100，定时轮询此后只会看最近 100 秒。
	mustIngest(t, s, logOf(func(l *ErrorLog) {
		l.StationID, l.SrcLogID, l.CreatedAt = "biz1", 1, now-100
	}))

	from, to := int64(now-3*86400), int64(now)
	_, err := j.Backfill(ctx, "biz1", from, to)
	require.NoError(t, err)
	require.NotEmpty(t, up.calls, "回溯必须真的请求上游")

	// 覆盖整个 3 天窗口，而非被游标或 maxCatchUpSec 夹到最近一小段。
	var minStart, maxEnd int64 = 1 << 62, 0
	for _, c := range up.calls {
		if c.filter.StartSec < minStart {
			minStart = c.filter.StartSec
		}
		if c.filter.EndSec > maxEnd {
			maxEnd = c.filter.EndSec
		}
	}
	assert.EqualValues(t, from, minStart, "左边界须是入参，不受游标影响")
	assert.EqualValues(t, to, maxEnd, "右边界须是入参")
	assert.Greater(t, maxEnd-minStart, int64(maxCatchUpSec),
		"回溯跨度须超过定时轮询的单轮上限")

	// 回溯后游标不该被回溯行为本身改动（仍是那条近期日志）。
	cur, err := s.LatestLogTime(ctx, "biz1")
	require.NoError(t, err)
	assert.EqualValues(t, now-100, cur, "回溯不得回退定时轮询的游标")
}

// TestBackfillRejectsBadWindow 验证非法时间窗直接报错，不去打上游。
func TestBackfillRejectsBadWindow(t *testing.T) {
	up := &fakeUpstream{}
	j, _ := newPollFixture(t, up, []station.Station{
		{ID: "biz1", Name: "业务站1", IsMain: false},
	}, 1000)

	_, err := j.Backfill(context.Background(), "biz1", 1000, 1000)
	require.Error(t, err)
	assert.Empty(t, up.calls, "窗口非法时不该请求上游")
}

// TestRunOnce_SkipsErrmonDisabledStation 数据源关闭报错监控时跳过该业务站。
func TestRunOnce_SkipsErrmonDisabledStation(t *testing.T) {
	s := newTestStore(t)
	reg := station.New([]station.Station{
		{ID: "biz-off", Name: "关闭业务站", IsMain: false, ErrmonDisabled: true},
		{ID: "biz-on", Name: "开启业务站", IsMain: false, ErrmonDisabled: false},
	}, "")
	called := map[string]int{}
	j := NewPollJob(s, func(id string) upstream.Upstream {
		return &countingUpstream{onCall: func() { called[id]++ }}
	}, reg, nil, "", nil)
	j.now = func() int64 { return 1000 }

	require.NoError(t, j.runOnce(context.Background()))
	assert.Equal(t, 0, called["biz-off"], "关闭报错监控的站点不得拉取上游")
	assert.Equal(t, 1, called["biz-on"], "开启报错监控的站点应正常拉取")
}

type countingUpstream struct {
	upstream.Upstream
	onCall func()
}

func (c *countingUpstream) LogList(_ context.Context, _ upstream.LogFilter, _, _ int) ([]upstream.LogRow, int64, error) {
	c.onCall()
	return nil, 0, nil
}

// TestBackfillIgnores401And403 验证手动回溯同样过滤 401/403，不入库也不建事件。
func TestBackfillIgnores401And403(t *testing.T) {
	const now = 2000
	up := &fakeUpstream{rows: []upstream.LogRow{
		{ID: 1, Type: 5, CreatedAt: 1000, Username: "alice", TokenID: 11,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "r1", Other: `{"status_code":401}`},
		{ID: 2, Type: 5, CreatedAt: 1001, Username: "bob", TokenID: 22,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "r2", Other: `{"status_code":403}`},
		{ID: 3, Type: 5, CreatedAt: 1002, Username: "carol", TokenID: 33,
			ChannelID: 7, ModelName: "gpt-4", RequestID: "r3", Other: `{"status_code":502}`},
	}}
	j, s := newPollFixture(t, up, []station.Station{{ID: "biz1", IsMain: false}}, now)
	ctx := context.Background()

	inserted, err := j.Backfill(ctx, "biz1", 900, 1100)
	require.NoError(t, err)
	assert.Equal(t, 1, inserted, "仅 502 应计入新入库条数")

	events, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.Equal(t, 502, events[0].StatusCode)
}
