package latmon

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 只实现本测试用到的 LogList，其余方法由嵌入的接口占位
// （调用即 panic，说明被测代码走了不该走的路径）。
type fakeUpstream struct {
	upstream.Upstream
	rows []upstream.LogRow
	err  error
	// calls 记录每次 LogList 的过滤条件与分页，用于断言窗口边界与日志类型。
	calls []logListCall
}

type logListCall struct {
	filter   upstream.LogFilter
	page     int
	pageSize int
}

func (f *fakeUpstream) LogList(_ context.Context, filter upstream.LogFilter,
	page, pageSize int) ([]upstream.LogRow, int64, error) {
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

// rowOf 造一条主站消费日志。默认非流式、耗时 45s。
func rowOf(mut func(*upstream.LogRow)) upstream.LogRow {
	r := upstream.LogRow{
		ID: 1, CreatedAt: 1000, Username: "alice", TokenID: 11, TokenName: "tk-a",
		ModelName: "gpt-4", ChannelID: 7, ChannelName: "ch-7",
		RequestID: "req-1", UseTime: 45, IsStream: false,
	}
	if mut != nil {
		mut(&r)
	}
	return r
}

// streamRow 造一条流式日志，frt 以毫秒写入 other（与主站写入侧一致）。
func streamRow(id int64, frtMs float64) upstream.LogRow {
	other, _ := json.Marshal(map[string]any{"frt": frtMs})
	return rowOf(func(r *upstream.LogRow) {
		r.ID = id
		r.IsStream = true
		r.UseTime = 600 // 故意设很大，验证流式不看 use_time
		r.Other = string(other)
	})
}

// newPollFixture 组装一个只含主站的注册表与可控时钟的 job。
func newPollFixture(t *testing.T, up upstream.Upstream, now int64) (*PollJob, *Store) {
	t.Helper()
	s := newTestStore(t)
	reg := station.New([]station.Station{
		{ID: "main1", Name: "主站一", IsMain: true},
	}, "")
	j := NewPollJob(s, func(string) upstream.Upstream { return up }, reg, nil, "", nil)
	j.now = func() int64 { return now }
	return j, s
}

// TestCollectWindow_QueriesConsumeLogsOnly 只拉 type=2 消费日志。
// 拉错类型（如 errmon 的 type=5 错误日志）会让延迟统计的分母完全失真。
func TestCollectWindow_QueriesConsumeLogsOnly(t *testing.T) {
	up := &fakeUpstream{rows: []upstream.LogRow{rowOf(nil)}}
	j, _ := newPollFixture(t, up, 10_000)

	_, err := j.collectWindow(context.Background(), up, "main1", 9700, 10_000, DefaultConfig())
	require.NoError(t, err)
	require.NotEmpty(t, up.calls)
	assert.Equal(t, logTypeConsume, up.calls[0].filter.Type)
	assert.EqualValues(t, 9700, up.calls[0].filter.StartSec)
	assert.EqualValues(t, 10_000, up.calls[0].filter.EndSec)
}

// TestCollectWindow_GroupsByChannelAndModel 按渠道+模型分组统计。
func TestCollectWindow_GroupsByChannelAndModel(t *testing.T) {
	up := &fakeUpstream{rows: []upstream.LogRow{
		rowOf(func(r *upstream.LogRow) { r.ID = 1; r.ChannelID = 7; r.ModelName = "gpt-4"; r.UseTime = 45 }),
		rowOf(func(r *upstream.LogRow) { r.ID = 2; r.ChannelID = 7; r.ModelName = "gpt-4"; r.UseTime = 1 }),
		rowOf(func(r *upstream.LogRow) { r.ID = 3; r.ChannelID = 8; r.ModelName = "gpt-4"; r.UseTime = 45 }),
		rowOf(func(r *upstream.LogRow) { r.ID = 4; r.ChannelID = 7; r.ModelName = "gpt-4o"; r.UseTime = 45 }),
	}}
	j, _ := newPollFixture(t, up, 10_000)

	cfg := DefaultConfig()
	cfg.ThresholdMs = 30_000
	got, err := j.collectWindow(context.Background(), up, "main1", 9700, 10_000, cfg)
	require.NoError(t, err)
	assert.Len(t, got, 3, "应分出 (7,gpt-4) (8,gpt-4) (7,gpt-4o) 三组")

	byKey := map[string]GroupStat{}
	for _, g := range got {
		byKey[mergeKeyOf(g.StationID, g.ChannelID, g.ModelName)] = g
	}
	g74 := byKey[mergeKeyOf("main1", 7, "gpt-4")]
	assert.EqualValues(t, 2, g74.Total, "分母含未超标的调用")
	assert.EqualValues(t, 1, g74.Hit)
	assert.Equal(t, 50, g74.RatioPct())
}

// TestCollectWindow_StreamUsesFrtNotUseTime 流式按 frt 判定，不受 use_time 影响。
//
// 这道防线最关键：流式请求 use_time 动辄几百秒（整段生成），若误用
// use_time，所有流式调用都会命中，占比恒为 100%。
func TestCollectWindow_StreamUsesFrtNotUseTime(t *testing.T) {
	up := &fakeUpstream{rows: []upstream.LogRow{
		streamRow(1, 500),    // 首字 0.5s，正常
		streamRow(2, 800),    // 首字 0.8s，正常
		streamRow(3, 45_000), // 首字 45s，超标
	}}
	j, _ := newPollFixture(t, up, 10_000)

	cfg := DefaultConfig()
	cfg.ThresholdMs = 30_000
	got, err := j.collectWindow(context.Background(), up, "main1", 9700, 10_000, cfg)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.EqualValues(t, 3, got[0].Total)
	assert.EqualValues(t, 1, got[0].Hit, "只有 frt=45s 那条超标，use_time=600s 不参与判定")
	assert.EqualValues(t, 1, got[0].StreamHit)
}

// TestCollectWindow_SkipsRowsWithoutLatency 无有效延迟的行既不计分母也不计命中。
func TestCollectWindow_SkipsRowsWithoutLatency(t *testing.T) {
	up := &fakeUpstream{rows: []upstream.LogRow{
		rowOf(func(r *upstream.LogRow) { r.ID = 1; r.UseTime = 45 }),
		// 流式断流哨兵：不是延迟观测值。
		rowOf(func(r *upstream.LogRow) { r.ID = 2; r.IsStream = true; r.Other = `{"frt":-1000}` }),
		// 非流式缺耗时。
		rowOf(func(r *upstream.LogRow) { r.ID = 3; r.UseTime = 0 }),
	}}
	j, _ := newPollFixture(t, up, 10_000)

	cfg := DefaultConfig()
	cfg.ThresholdMs = 30_000
	got, err := j.collectWindow(context.Background(), up, "main1", 9700, 10_000, cfg)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.EqualValues(t, 1, got[0].Total, "只有 1 条有有效观测值")
	assert.EqualValues(t, 1, got[0].Hit)
}

// TestCollectWindow_ThresholdIsInclusive 恰好等于阈值算命中。
func TestCollectWindow_ThresholdIsInclusive(t *testing.T) {
	up := &fakeUpstream{rows: []upstream.LogRow{
		rowOf(func(r *upstream.LogRow) { r.ID = 1; r.UseTime = 30 }),
	}}
	j, _ := newPollFixture(t, up, 10_000)

	cfg := DefaultConfig()
	cfg.ThresholdMs = 30_000
	got, err := j.collectWindow(context.Background(), up, "main1", 9700, 10_000, cfg)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.EqualValues(t, 1, got[0].Hit, "延迟 == 阈值应算超标（>= 语义）")
}

// TestRunOnce_MinSamplesSuppressesEvent 样本不足不建事件。
func TestRunOnce_MinSamplesSuppressesEvent(t *testing.T) {
	ctx := context.Background()
	// 窗口内仅 1 次调用且超标 → 占比 100%，但样本不足应被压制。
	up := &fakeUpstream{rows: []upstream.LogRow{
		rowOf(func(r *upstream.LogRow) { r.ID = 1; r.UseTime = 45; r.CreatedAt = 9900 }),
	}}
	j, s := newPollFixture(t, up, 10_000)
	require.NoError(t, s.SaveConfig(ctx, Config{
		ThresholdMs: 30_000, RatioPct: 50, WindowSec: 300, PollSec: 60, MinSamples: 20,
	}, "t", 1))

	require.NoError(t, j.runOnce(ctx))

	_, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 0, total, "样本 1 < minSamples 20，不该建事件")
}

// TestRunOnce_CreatesEventWhenBreached 越线时建事件并落样本。
func TestRunOnce_CreatesEventWhenBreached(t *testing.T) {
	ctx := context.Background()
	rows := []upstream.LogRow{}
	// 10 条调用，6 条超标 → 占比 60% > 50%，样本数 10 >= minSamples 5。
	for i := 1; i <= 10; i++ {
		useTime := int64(1)
		if i <= 6 {
			useTime = 45
		}
		rows = append(rows, rowOf(func(r *upstream.LogRow) {
			r.ID = int64(i)
			r.UseTime = useTime
			r.CreatedAt = 9900
		}))
	}
	up := &fakeUpstream{rows: rows}
	j, s := newPollFixture(t, up, 10_000)
	require.NoError(t, s.SaveConfig(ctx, Config{
		ThresholdMs: 30_000, RatioPct: 50, WindowSec: 300, PollSec: 60, MinSamples: 5,
	}, "t", 1))

	require.NoError(t, j.runOnce(ctx))

	items, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	ev := items[0]
	assert.Equal(t, StatusUnhandled, ev.Status)
	assert.Equal(t, "main1", ev.StationID)
	assert.EqualValues(t, 7, ev.ChannelID)
	assert.Equal(t, "gpt-4", ev.ModelName)
	assert.EqualValues(t, 60, ev.RatioPct)
	assert.EqualValues(t, 10, ev.SampleTotal)
	assert.EqualValues(t, 6, ev.HitCount, "6 条超标样本落库")
}

// TestRunOnce_IdempotentAcrossOverlappingWindows 窗口重叠重复跑不放大命中数。
//
// 每轮都重扫完整窗口，相邻两轮必然重叠。若不幂等，hit_count 会随轮次
// 线性膨胀，页面上「累计超标调用」将完全失真。
func TestRunOnce_IdempotentAcrossOverlappingWindows(t *testing.T) {
	ctx := context.Background()
	rows := []upstream.LogRow{}
	for i := 1; i <= 10; i++ {
		useTime := int64(1)
		if i <= 6 {
			useTime = 45
		}
		rows = append(rows, rowOf(func(r *upstream.LogRow) {
			r.ID = int64(i)
			r.UseTime = useTime
			r.CreatedAt = 9900
		}))
	}
	up := &fakeUpstream{rows: rows}
	j, s := newPollFixture(t, up, 10_000)
	require.NoError(t, s.SaveConfig(ctx, Config{
		ThresholdMs: 30_000, RatioPct: 50, WindowSec: 300, PollSec: 60, MinSamples: 5,
	}, "t", 1))

	require.NoError(t, j.runOnce(ctx))
	// 第二轮：时钟前进但日志不变，模拟窗口重叠。
	j.now = func() int64 { return 10_060 }
	require.NoError(t, j.runOnce(ctx))

	items, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "同合并键应复用事件，不新建")
	assert.EqualValues(t, 6, items[0].HitCount, "重复样本不得重复计数")
}

// TestRunOnce_HandledEventDoesNotAbsorbNewSamples 已处置事件不再吸收新样本。
func TestRunOnce_HandledEventDoesNotAbsorbNewSamples(t *testing.T) {
	ctx := context.Background()
	mk := func(startID int64, createdAt int64) []upstream.LogRow {
		rows := []upstream.LogRow{}
		for i := int64(0); i < 10; i++ {
			useTime := int64(1)
			if i < 6 {
				useTime = 45
			}
			rows = append(rows, rowOf(func(r *upstream.LogRow) {
				r.ID = startID + i
				r.UseTime = useTime
				r.CreatedAt = createdAt
			}))
		}
		return rows
	}
	up := &fakeUpstream{rows: mk(1, 9900)}
	j, s := newPollFixture(t, up, 10_000)
	require.NoError(t, s.SaveConfig(ctx, Config{
		ThresholdMs: 30_000, RatioPct: 50, WindowSec: 300, PollSec: 60, MinSamples: 5,
	}, "t", 1))

	require.NoError(t, j.runOnce(ctx))
	items, _, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, items, 1)
	firstID := items[0].ID
	require.NoError(t, s.HandleEvent(ctx, firstID, StatusHandled, "换了上游线路", "bob", 10_010))

	// 新一批日志（不同 src_log_id）再次越线。
	up.rows = mk(100, 10_100)
	j.now = func() int64 { return 10_200 }
	require.NoError(t, j.runOnce(ctx))

	_, total, err := s.ListEvents(ctx, EventFilter{}, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total, "已处置事件不吸收新样本，应新建独立事件")

	handled, err := s.GetEvent(ctx, firstID)
	require.NoError(t, err)
	assert.EqualValues(t, 6, handled.HitCount, "已处置事件的命中数不再变化")
}

// TestTick_ThrottlesByConfiguredPollSec 基准节拍下按配置周期节流。
//
// 调度器以固定 TickSec 唤醒，真正的周期由配置决定；未到点必须不打上游，
// 否则改配置等于没改。
func TestTick_ThrottlesByConfiguredPollSec(t *testing.T) {
	ctx := context.Background()
	up := &fakeUpstream{rows: []upstream.LogRow{rowOf(nil)}}
	j, s := newPollFixture(t, up, 10_000)
	require.NoError(t, s.SaveConfig(ctx, Config{
		ThresholdMs: 30_000, RatioPct: 50, WindowSec: 300, PollSec: 60, MinSamples: 5,
	}, "t", 1))

	require.NoError(t, j.Tick(ctx))
	after := len(up.calls)
	assert.Positive(t, after, "首次必须真跑")

	// 距上次仅 10s < poll_sec 60s：不该打上游。
	j.now = func() int64 { return 10_010 }
	require.NoError(t, j.Tick(ctx))
	assert.Equal(t, after, len(up.calls), "未到周期不得拉取")

	// 距上次 60s：到点，应真跑。
	j.now = func() int64 { return 10_060 }
	require.NoError(t, j.Tick(ctx))
	assert.Greater(t, len(up.calls), after, "到点应拉取")
}

// TestRunOnce_UpstreamErrorDoesNotPanic 上游报错时优雅返回，不 panic。
func TestRunOnce_UpstreamErrorDoesNotPanic(t *testing.T) {
	up := &fakeUpstream{err: assert.AnError}
	j, _ := newPollFixture(t, up, 10_000)
	assert.NotPanics(t, func() { _ = j.runOnce(context.Background()) })
}

// TestRunOnce_SkipsLatmonDisabledStation 数据源关闭延迟预警时跳过该主站。
func TestRunOnce_SkipsLatmonDisabledStation(t *testing.T) {
	s := newTestStore(t)
	reg := station.New([]station.Station{
		{ID: "main-off", Name: "关闭站", IsMain: true, LatmonDisabled: true},
		{ID: "main-on", Name: "开启站", IsMain: true, LatmonDisabled: false},
	}, "")
	called := map[string]int{}
	upFactory := func(id string) upstream.Upstream {
		return &countingUpstream{onCall: func() { called[id]++ }}
	}
	j := NewPollJob(s, upFactory, reg, nil, "", nil)
	j.now = func() int64 { return 10_000 }

	require.NoError(t, j.runOnce(context.Background()))
	assert.Equal(t, 0, called["main-off"], "关闭延迟预警的站点不得拉取上游")
	assert.Equal(t, 1, called["main-on"], "开启延迟预警的站点应正常拉取")
}

type countingUpstream struct {
	upstream.Upstream
	onCall func()
}

func (c *countingUpstream) LogList(_ context.Context, _ upstream.LogFilter, _, _ int) ([]upstream.LogRow, int64, error) {
	c.onCall()
	return nil, 0, nil
}
