package errmon

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// realertCfg 是测试用的再次告警规则：10 分钟窗口内新增 3 条即再次告警。
var realertCfg = Config{RealertWindowMin: 10, RealertMinLogs: 3}

// TestNextSend 锁定放行规则：首报必发；已确认或未开启再次告警时静默；
// 开启后新增条数达到阈值才放行，序号在已发次数上递增。
func TestNextSend(t *testing.T) {
	cases := []struct {
		name    string
		st      AlertState
		found   bool
		newLogs int64
		cfg     Config
		wantOK  bool
		wantSeq int
	}{
		{"首报", AlertState{}, false, 0, Config{}, true, 1},
		{"未开启再次告警时已发过即静默", AlertState{SentCount: 1}, true, 999, Config{}, false, 0},
		{"人工确认后静默", AlertState{SentCount: 1, Acked: true}, true, 999, realertCfg, false, 0},
		{"新增不足阈值", AlertState{SentCount: 1}, true, 2, realertCfg, false, 0},
		{"新增恰好达到阈值", AlertState{SentCount: 1}, true, 3, realertCfg, true, 2},
		{"第三次告警", AlertState{SentCount: 2}, true, 50, realertCfg, true, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, seq := NextSend(tc.st, tc.found, tc.newLogs, tc.cfg)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantSeq, seq)
		})
	}
}

// gateFixture 是门控测试的夹具：真实 SQLite store + 可控时钟。
type gateFixture struct {
	t     *testing.T
	s     *Store
	g     *alertGate
	now   int64
	srcID int64
}

func newGateFixture(t *testing.T) *gateFixture {
	f := &gateFixture{t: t, s: newTestStore(t)}
	f.g = newAlertGate(f.s, nil)
	f.g.now = func() int64 { return f.now }
	return f
}

// ingest 向同一合并键落一条发生时间为 createdAt 的报错日志（自动递增 src_log_id）。
func (f *gateFixture) ingest(createdAt int64) {
	f.srcID++
	id := f.srcID
	_, err := f.s.IngestLog(context.Background(), logOf(func(lg *ErrorLog) {
		lg.SrcLogID = id
		lg.CreatedAt = createdAt
	}))
	require.NoError(f.t, err)
}

// event 读出唯一的那个事件（含最新 last_seen），供 Allow 使用。
func (f *gateFixture) event() Event {
	events, _, err := f.s.ListEvents(context.Background(), EventFilter{}, 1, 10)
	require.NoError(f.t, err)
	require.Len(f.t, events, 1, "同一合并键应只归集为一个事件")
	return events[0]
}

func (f *gateFixture) allow(cfg Config) (bool, alertDecision) {
	return f.g.Allow(context.Background(), f.event(), cfg)
}

// TestAlertGateOnlyOnceWhenRealertDisabled 验证未开启再次告警时保持原行为：
// 首报后无论新增多少报错都不再推送。
func TestAlertGateOnlyOnceWhenRealertDisabled(t *testing.T) {
	f := newGateFixture(t)
	f.now = 1000
	f.ingest(990)
	ok, dec := f.allow(Config{})
	require.True(t, ok)
	assert.Equal(t, 1, dec.Seq)

	for i := 0; i < 10; i++ {
		f.ingest(1000)
	}
	ok, _ = f.allow(Config{})
	assert.False(t, ok, "未开启再次告警时不应重发")
}

// TestAlertGateRealertOnThreshold 验证再次告警主流程：新增不足阈值不发，
// 达到阈值发第 2 次并带新增条数；推送后水位前移，同一批报错不会再次触发。
func TestAlertGateRealertOnThreshold(t *testing.T) {
	f := newGateFixture(t)
	f.now = 1000
	f.ingest(990)
	ok, _ := f.allow(realertCfg)
	require.True(t, ok, "首报")

	f.ingest(1010)
	f.ingest(1020)
	f.now = 1100
	ok, _ = f.allow(realertCfg)
	assert.False(t, ok, "新增 2 条不足阈值 3")

	f.ingest(1030)
	ok, dec := f.allow(realertCfg)
	require.True(t, ok, "新增 3 条达到阈值")
	assert.Equal(t, 2, dec.Seq)
	assert.EqualValues(t, 3, dec.NewLogs)

	ok, _ = f.allow(realertCfg)
	assert.False(t, ok, "已报告过的报错不应再次触发")

	st, found, err := f.s.GetAlertState(context.Background(), f.event().ID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 2, st.SentCount)
	assert.EqualValues(t, 1100, st.LastAt)
}

// TestAlertGateIgnoresLogsOutsideWindow 复现需求场景：事件首报后长期未处置，
// 零星报错攒在窗口之外不触发；之后在窗口内批量爆发才再次告警。
func TestAlertGateIgnoresLogsOutsideWindow(t *testing.T) {
	f := newGateFixture(t)
	f.now = 1000
	f.ingest(990)
	ok, _ := f.allow(realertCfg)
	require.True(t, ok, "首报")

	// 首报后陆续有 5 条零星报错，但距今都已超过 10 分钟窗口。
	for _, ts := range []int64{2000, 3000, 4000, 5000, 6000} {
		f.ingest(ts)
	}
	f.now = 10 * 86400
	ok, _ = f.allow(realertCfg)
	assert.False(t, ok, "窗口外的旧报错不计入")

	// 10 天后在窗口内批量爆发。
	for i := int64(0); i < 3; i++ {
		f.ingest(f.now - 60 + i)
	}
	ok, dec := f.allow(realertCfg)
	require.True(t, ok, "窗口内批量报错应再次告警")
	assert.EqualValues(t, 3, dec.NewLogs, "只计窗口内的新报错")
}

// TestAlertGateCountsLateIngestedLogs 验证水位按日志 id 而非时间：
// 发生在首报之前、但首报之后才入库的日志（上游落库延迟）也算新报错。
func TestAlertGateCountsLateIngestedLogs(t *testing.T) {
	f := newGateFixture(t)
	f.now = 1000
	f.ingest(990)
	ok, _ := f.allow(realertCfg)
	require.True(t, ok, "首报")

	for _, ts := range []int64{980, 985, 995} {
		f.ingest(ts)
	}
	ok, dec := f.allow(realertCfg)
	require.True(t, ok, "延迟入库的日志也应计入")
	assert.EqualValues(t, 3, dec.NewLogs)
}

// TestAlertGateResolveResets 验证处置后删记录，同事件再触发重新从首报开始。
func TestAlertGateResolveResets(t *testing.T) {
	f := newGateFixture(t)
	f.now = 1000
	f.ingest(990)
	ok, _ := f.allow(realertCfg)
	require.True(t, ok)

	ev := f.event()
	f.g.Resolve(context.Background(), ev.ID)
	_, found, err := f.s.GetAlertState(context.Background(), ev.ID)
	require.NoError(t, err)
	assert.False(t, found, "记录应被删除")

	ok, dec := f.allow(realertCfg)
	assert.True(t, ok)
	assert.Equal(t, 1, dec.Seq, "重置后应视为新一轮首报")
}

// TestAlertGateReadFailure 验证 SQLite 读失败时降级放行且 seq=0，不中断流程。
func TestAlertGateReadFailure(t *testing.T) {
	s := newTestStore(t)
	_ = s.db.Close() // 关库模拟失败
	g := newAlertGate(s, nil)
	ok, dec := g.Allow(context.Background(), Event{ID: 1}, realertCfg)
	assert.True(t, ok, "读失败降级放行")
	assert.Equal(t, 0, dec.Seq, "seq=0 表示次序未知")
}

// TestMigrationBackfillsLegacyWatermark 验证存量收敛记录（无水位）在迁移时补成当前最大日志 id，
// 否则上线首轮会把事件的全部历史日志当成新报错触发再次告警。
func TestMigrationBackfillsLegacyWatermark(t *testing.T) {
	f := newGateFixture(t)
	f.ingest(990)
	f.ingest(995)
	ev := f.event()
	ctx := context.Background()
	require.NoError(t, f.s.UpsertAlertState(ctx, AlertState{
		EventID: ev.ID, FirstAt: 1000, LastAt: 1000, SentCount: 1}))

	require.NoError(t, ApplyMigrations(f.s.db))

	st, found, err := f.s.GetAlertState(ctx, ev.ID)
	require.NoError(t, err)
	require.True(t, found)
	maxID, err := f.s.MaxEventLogID(ctx, ev.ID)
	require.NoError(t, err)
	assert.Equal(t, maxID, st.LastLogID)

	f.now = 1000
	ok, _ := f.allow(Config{RealertWindowMin: 10, RealertMinLogs: 1})
	assert.False(t, ok, "补水位后历史日志不应被当成新报错")
}
