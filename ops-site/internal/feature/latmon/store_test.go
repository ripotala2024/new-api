package latmon

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite" // 注册纯 Go sqlite driver（名为 "sqlite"）
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestStore 起一个独立内存库并建表，每个测试互不干扰。
func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	return NewStore(db)
}

// sampleOf 造一条命中样本，调用方按需覆盖字段。
func sampleOf(mut func(*Sample)) Sample {
	sp := Sample{
		StationID: "main1", SrcLogID: 1, CreatedAt: 1000,
		Username: "alice", TokenID: 11, TokenName: "tk-a",
		ModelName: "gpt-4", ChannelID: 7, ChannelName: "ch-7",
		RequestID: "req-1", LatencyMs: 45000, IsStream: true,
	}
	if mut != nil {
		mut(&sp)
	}
	return sp
}

// breachOf 造一次越线判定。
func breachOf(samples []Sample, mut func(*Breach)) Breach {
	b := Breach{
		StationID: "main1", ChannelID: 7, ChannelName: "ch-7", ModelName: "gpt-4",
		ThresholdMs: 30000, RatioPct: 62, SampleTotal: 100, SampleHit: 62,
		Samples: samples,
	}
	if mut != nil {
		mut(&b)
	}
	return b
}

// TestGetConfig_EmptyDBFallsBackToDefaults 空库返回默认配置。
// 阈值绝不能是 0——那会让每条日志都算命中，等于全量告警。
func TestGetConfig_EmptyDBFallsBackToDefaults(t *testing.T) {
	s := newTestStore(t)
	cfg, err := s.GetConfig(context.Background())
	require.NoError(t, err)
	assert.EqualValues(t, defaultThresholdMs, cfg.ThresholdMs)
	assert.Equal(t, defaultRatioPct, cfg.RatioPct)
	assert.Equal(t, defaultWindowSec, cfg.WindowSec)
	assert.Equal(t, defaultPollSec, cfg.PollSec)
	assert.Equal(t, defaultMinSamples, cfg.MinSamples)
}

// TestSaveConfig_RoundTrip 保存后读回一致。
func TestSaveConfig_RoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	want := Config{ThresholdMs: 45000, RatioPct: 35, WindowSec: 600, PollSec: 120, MinSamples: 8}
	require.NoError(t, s.SaveConfig(ctx, want, "bob", 5000))

	got, err := s.GetConfig(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 45000, got.ThresholdMs)
	assert.Equal(t, 35, got.RatioPct)
	assert.Equal(t, 600, got.WindowSec)
	assert.Equal(t, 120, got.PollSec)
	assert.Equal(t, 8, got.MinSamples)
	assert.EqualValues(t, 5000, got.UpdatedAt)
	assert.Equal(t, "bob", got.UpdatedBy)
}

// TestSaveConfig_OverwritesSingleRow 二次保存覆盖同一行，不产生多行。
func TestSaveConfig_OverwritesSingleRow(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.SaveConfig(ctx, Config{ThresholdMs: 10000, RatioPct: 10,
		WindowSec: 300, PollSec: 60, MinSamples: 5}, "a", 1))
	require.NoError(t, s.SaveConfig(ctx, Config{ThresholdMs: 20000, RatioPct: 20,
		WindowSec: 300, PollSec: 60, MinSamples: 5}, "b", 2))

	var rows int
	require.NoError(t, s.db.QueryRow(`SELECT COUNT(*) FROM lat_config`).Scan(&rows))
	assert.Equal(t, 1, rows, "配置必须是单行")

	got, err := s.GetConfig(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 20000, got.ThresholdMs)
}

// TestIngestBreach_CreatesEventAndSamples 首次越线建事件并挂样本。
func TestIngestBreach_CreatesEventAndSamples(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	samples := []Sample{
		sampleOf(func(sp *Sample) { sp.SrcLogID = 1; sp.LatencyMs = 45000; sp.IsStream = true }),
		sampleOf(func(sp *Sample) { sp.SrcLogID = 2; sp.LatencyMs = 88000; sp.IsStream = false }),
	}
	eventID, inserted, err := s.IngestBreach(ctx, breachOf(samples, nil), 2000)
	require.NoError(t, err)
	require.Positive(t, eventID)
	assert.Equal(t, 2, inserted)

	ev, err := s.GetEvent(ctx, eventID)
	require.NoError(t, err)
	assert.Equal(t, StatusUnhandled, ev.Status)
	assert.EqualValues(t, 2, ev.HitCount)
	assert.EqualValues(t, 1, ev.StreamHits)
	assert.EqualValues(t, 1, ev.NonStreamHit)
	assert.EqualValues(t, 88000, ev.MaxLatencyMs, "最大延迟取样本峰值")
	assert.EqualValues(t, 66500, ev.AvgLatencyMs, "平均延迟为 (45000+88000)/2")
	assert.EqualValues(t, 62, ev.RatioPct)
	assert.EqualValues(t, 100, ev.SampleTotal)
	assert.EqualValues(t, 1, ev.TokenCount, "同一令牌多条样本只算一个")
}

// TestIngestBreach_ImpactCountedByToken 影响面按令牌去重，与用户名无关。
//
// 同一用户名下多个令牌常分属不同业务系统，用用户数衡量会把「三个业务都在超时」
// 显示成「影响 1 人」，严重低估爆炸半径；反过来多个用户共用一个令牌
// （服务端代理场景）也不该被算成多份影响。
func TestIngestBreach_ImpactCountedByToken(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	samples := []Sample{
		// 同一用户的三个不同令牌。
		sampleOf(func(sp *Sample) { sp.SrcLogID = 1; sp.Username = "alice"; sp.TokenID = 11 }),
		sampleOf(func(sp *Sample) { sp.SrcLogID = 2; sp.Username = "alice"; sp.TokenID = 12 }),
		sampleOf(func(sp *Sample) { sp.SrcLogID = 3; sp.Username = "alice"; sp.TokenID = 13 }),
		// 不同用户但共用同一令牌，不额外增加影响面。
		sampleOf(func(sp *Sample) { sp.SrcLogID = 4; sp.Username = "bob"; sp.TokenID = 11 }),
	}
	eventID, _, err := s.IngestBreach(ctx, breachOf(samples, nil), 2000)
	require.NoError(t, err)

	ev, err := s.GetEvent(ctx, eventID)
	require.NoError(t, err)
	assert.EqualValues(t, 3, ev.TokenCount,
		"应为去重令牌数 3（11/12/13），而非用户数 2")
}

// TestIngestBreach_SamplesAreIdempotent 重复投递同一样本不重复计数。
//
// 窗口重叠是常态（每轮都重扫完整窗口），若不幂等，hit_count 会随轮次
// 线性膨胀，页面上的「累计超标调用」将完全失真。
func TestIngestBreach_SamplesAreIdempotent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	samples := []Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1 })}

	id1, n1, err := s.IngestBreach(ctx, breachOf(samples, nil), 2000)
	require.NoError(t, err)
	assert.Equal(t, 1, n1)

	id2, n2, err := s.IngestBreach(ctx, breachOf(samples, nil), 2100)
	require.NoError(t, err)
	assert.Equal(t, id1, id2, "同合并键应复用同一未处理事件")
	assert.Equal(t, 0, n2, "重复样本不得再次计数")

	ev, err := s.GetEvent(ctx, id1)
	require.NoError(t, err)
	assert.EqualValues(t, 1, ev.HitCount)
}

// TestIngestBreach_RefreshesWindowSnapshot 重复轮次刷新占比快照。
// 占比是「当下窗口」的瞬时观测值，即使无新样本也要更新，
// 否则页面显示的判定依据会停在第一次触发时。
func TestIngestBreach_RefreshesWindowSnapshot(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	samples := []Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1 })}

	id, _, err := s.IngestBreach(ctx, breachOf(samples, nil), 2000)
	require.NoError(t, err)

	_, _, err = s.IngestBreach(ctx, breachOf(samples, func(b *Breach) {
		b.RatioPct, b.SampleTotal, b.SampleHit = 91, 200, 182
	}), 2100)
	require.NoError(t, err)

	ev, err := s.GetEvent(ctx, id)
	require.NoError(t, err)
	assert.EqualValues(t, 91, ev.RatioPct)
	assert.EqualValues(t, 200, ev.SampleTotal)
	assert.EqualValues(t, 182, ev.SampleHit)
}

// TestIngestBreach_SeenTimesTrackSampleRange first/last_seen 收敛到样本真实区间。
func TestIngestBreach_SeenTimesTrackSampleRange(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	samples := []Sample{
		sampleOf(func(sp *Sample) { sp.SrcLogID = 1; sp.CreatedAt = 5000 }),
		sampleOf(func(sp *Sample) { sp.SrcLogID = 2; sp.CreatedAt = 5300 }),
	}
	id, _, err := s.IngestBreach(ctx, breachOf(samples, nil), 9999)
	require.NoError(t, err)

	ev, err := s.GetEvent(ctx, id)
	require.NoError(t, err)
	assert.EqualValues(t, 5000, ev.FirstSeen)
	assert.EqualValues(t, 5300, ev.LastSeen)
}

// TestIngestBreach_HandledEventNotReused 处置后再超标应新建独立事件，
// 不把新问题并进已有结论里。
func TestIngestBreach_HandledEventNotReused(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id1, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1 })}, nil), 2000)
	require.NoError(t, err)
	require.NoError(t, s.HandleEvent(ctx, id1, StatusHandled, "换了上游", "bob", 3000))

	id2, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 2 })}, nil), 4000)
	require.NoError(t, err)
	assert.NotEqual(t, id1, id2, "已处置事件不得接收新样本")
}

// TestIngestBreach_DifferentModelsAreSeparateEvents 不同模型互不合并。
func TestIngestBreach_DifferentModelsAreSeparateEvents(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id1, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1 })}, nil), 2000)
	require.NoError(t, err)

	id2, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 2; sp.ModelName = "gpt-4o" })},
			func(b *Breach) { b.ModelName = "gpt-4o" }), 2000)
	require.NoError(t, err)
	assert.NotEqual(t, id1, id2)
}

// TestHandleEvent_RequiresResolution 处置说明必填。
func TestHandleEvent_RequiresResolution(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(nil)}, nil), 2000)
	require.NoError(t, err)

	assert.Error(t, s.HandleEvent(ctx, id, StatusHandled, "   ", "bob", 3000))
	assert.Error(t, s.HandleEvent(ctx, id, "bogus", "有说明", "bob", 3000),
		"非法状态必须拒绝")
}

// TestHandleEvent_RejectsDoubleHandle 重复处置返回错误而非静默成功——
// 两人同时处理时值班需要知道。
func TestHandleEvent_RejectsDoubleHandle(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, _, err := s.IngestBreach(ctx, breachOf([]Sample{sampleOf(nil)}, nil), 2000)
	require.NoError(t, err)

	require.NoError(t, s.HandleEvent(ctx, id, StatusIgnored, "长文本正常", "bob", 3000))
	assert.Error(t, s.HandleEvent(ctx, id, StatusHandled, "再处置", "carol", 4000))
}

// TestReopenEvent_RejectsWhenOpenEventExists 已有未处理事件时拒绝改回，
// 否则会撞 (merge_key, status) 唯一索引。
func TestReopenEvent_RejectsWhenOpenEventExists(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id1, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1 })}, nil), 2000)
	require.NoError(t, err)
	require.NoError(t, s.HandleEvent(ctx, id1, StatusHandled, "已修", "bob", 3000))

	// 同组合再次超标 → 新建未处理事件。
	_, _, err = s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 2 })}, nil), 4000)
	require.NoError(t, err)

	assert.Error(t, s.ReopenEvent(ctx, id1), "已有未处理事件时不该允许改回")
}

// TestReopenEvent_ClearsResolution 改回未处理时清空处置痕迹。
func TestReopenEvent_ClearsResolution(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, _, err := s.IngestBreach(ctx, breachOf([]Sample{sampleOf(nil)}, nil), 2000)
	require.NoError(t, err)
	require.NoError(t, s.HandleEvent(ctx, id, StatusHandled, "已修", "bob", 3000))

	require.NoError(t, s.ReopenEvent(ctx, id))
	ev, err := s.GetEvent(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, StatusUnhandled, ev.Status)
	assert.Empty(t, ev.Resolution)
	assert.Empty(t, ev.HandledBy)
	assert.Zero(t, ev.HandledAt)
}

// TestListEvents_FiltersByStatusAndChannel 列表筛选生效。
func TestListEvents_FiltersByStatusAndChannel(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	idA, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1 })}, nil), 2000)
	require.NoError(t, err)
	_, _, err = s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 2; sp.ChannelID = 9 })},
			func(b *Breach) { b.ChannelID = 9 }), 2000)
	require.NoError(t, err)
	require.NoError(t, s.HandleEvent(ctx, idA, StatusHandled, "已修", "bob", 3000))

	open, total, err := s.ListEvents(ctx, EventFilter{Status: StatusUnhandled}, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, open, 1)
	assert.EqualValues(t, 9, open[0].ChannelID)

	byCh, total, err := s.ListEvents(ctx, EventFilter{ChannelID: 7}, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, byCh, 1)
	assert.Equal(t, idA, byCh[0].ID)
}

// TestListEvents_ModelNameIsFuzzy 模型名按子串模糊匹配，且大小写敏感前缀/后缀都能命中。
//
// 线上模型名常带厂商前缀与日期后缀（deepseek/deepseek-chat、gpt-4o-2024-08-06），
// 全等匹配等于要求使用者背全名，实际排查时只会记得「gpt-4o」这半截。
func TestListEvents_ModelNameIsFuzzy(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	for i, name := range []string{
		"gpt-4o-2024-08-06",
		"openai/gpt-4o-mini",
		"deepseek-chat",
	} {
		id := int64(i + 1)
		_, _, err := s.IngestBreach(ctx, breachOf(
			[]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = id; sp.ModelName = name })},
			func(b *Breach) { b.ChannelID = int64(10 + i); b.ModelName = name }), 2000)
		require.NoError(t, err)
	}

	// 中间子串命中带前缀与后缀的两条。
	got, total, err := s.ListEvents(ctx, EventFilter{ModelName: "gpt-4o"}, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total, "gpt-4o 应同时命中带日期后缀与带厂商前缀的两条")
	require.Len(t, got, 2)

	// 完整名仍然能精确定位到一条。
	got, total, err = s.ListEvents(ctx, EventFilter{ModelName: "deepseek-chat"}, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, got, 1)
	assert.Equal(t, "deepseek-chat", got[0].ModelName)

	// 不存在的子串不误命中。
	_, total, err = s.ListEvents(ctx, EventFilter{ModelName: "claude"}, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 0, total)
}

// TestListEvents_ModelNameEscapesLikeWildcards 用户输入的 LIKE 元字符按字面量处理。
//
// 若不转义，输入 "%" 会匹配全部事件、"_" 会匹配任意单字符，筛选范围失控且
// 看起来像「筛选没生效」，排查时极难反应过来是输入里的通配符导致的。
func TestListEvents_ModelNameEscapesLikeWildcards(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, _, err := s.IngestBreach(ctx, breachOf(
		[]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1; sp.ModelName = "gpt-4o" })},
		func(b *Breach) { b.ModelName = "gpt-4o" }), 2000)
	require.NoError(t, err)

	for _, pattern := range []string{"%", "_", "gpt%4o", "gpt_4o"} {
		t.Run(pattern, func(t *testing.T) {
			_, total, err := s.ListEvents(ctx, EventFilter{ModelName: pattern}, 1, 20)
			require.NoError(t, err)
			assert.EqualValues(t, 0, total,
				"%q 应按字面量匹配，不能当通配符命中 gpt-4o", pattern)
		})
	}
}

// TestListEvents_FiltersByMinLatency 按最慢延迟下限筛。
func TestListEvents_FiltersByMinLatency(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1; sp.LatencyMs = 35000 })}, nil), 2000)
	require.NoError(t, err)

	hit, _, err := s.ListEvents(ctx, EventFilter{MinLatencyMs: 30000}, 1, 20)
	require.NoError(t, err)
	assert.Len(t, hit, 1)

	miss, _, err := s.ListEvents(ctx, EventFilter{MinLatencyMs: 60000}, 1, 20)
	require.NoError(t, err)
	assert.Empty(t, miss)
}

// TestListEventSamples_OrdersByTimeDesc 样本按调用时间倒序，最新的在最前。
//
// 排序键必须是 created_at（主站调用时刻）而非 ingested_at（本地入库时刻）：
// 回溯补历史数据时两者顺序相反，用后者会把最老的样本排到页首。
func TestListEventSamples_OrdersByTimeDesc(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	// 故意让「延迟最大」与「时间最新」不是同一条，否则测不出排序键换没换。
	id, _, err := s.IngestBreach(ctx, breachOf([]Sample{
		sampleOf(func(sp *Sample) { sp.SrcLogID = 1; sp.CreatedAt = 1000; sp.LatencyMs = 99000 }),
		sampleOf(func(sp *Sample) { sp.SrcLogID = 2; sp.CreatedAt = 3000; sp.LatencyMs = 40000 }),
		sampleOf(func(sp *Sample) { sp.SrcLogID = 3; sp.CreatedAt = 2000; sp.LatencyMs = 55000 }),
	}, nil), 5000)
	require.NoError(t, err)

	items, total, err := s.ListEventSamples(ctx, id, 0, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, items, 3)
	assert.EqualValues(t, 3000, items[0].CreatedAt, "最新调用排最前")
	assert.EqualValues(t, 2000, items[1].CreatedAt)
	assert.EqualValues(t, 1000, items[2].CreatedAt)
	assert.EqualValues(t, 40000, items[0].LatencyMs, "排序键是时间，不是延迟")
}

// TestListEventSamples_SinceFiltersAndCountsWindow 传 sinceSec 时只返回窗口内样本，
// 且 total 是窗口内条数而非事件全量。
//
// total 若仍返回全量，抽屉「当前窗口」tab 的页数会按全量算，翻到后面全是空页。
func TestListEventSamples_SinceFiltersAndCountsWindow(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, _, err := s.IngestBreach(ctx, breachOf([]Sample{
		sampleOf(func(sp *Sample) { sp.SrcLogID = 1; sp.CreatedAt = 1000 }), // 窗口外
		sampleOf(func(sp *Sample) { sp.SrcLogID = 2; sp.CreatedAt = 5000 }), // 窗口内
		sampleOf(func(sp *Sample) { sp.SrcLogID = 3; sp.CreatedAt = 6000 }), // 窗口内
	}, nil), 7000)
	require.NoError(t, err)

	all, total, err := s.ListEventSamples(ctx, id, 0, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total, "sinceSec=0 表示不限时间")
	require.Len(t, all, 3)

	win, total, err := s.ListEventSamples(ctx, id, 4000, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total, "total 必须是窗口内条数，否则分页页数算错")
	require.Len(t, win, 2)
	assert.EqualValues(t, 6000, win[0].CreatedAt)
	assert.EqualValues(t, 5000, win[1].CreatedAt)
}

// TestListEventSamples_PaginatesWithinWindow 窗口筛选与分页同时生效。
//
// 两者叠加时 LIMIT/OFFSET 的参数顺序容易和 WHERE 的参数串错位，
// 一旦错位会静默返回错误的页，故显式钉住第二页内容。
func TestListEventSamples_PaginatesWithinWindow(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	var samples []Sample
	for i := 1; i <= 5; i++ {
		id := int64(i)
		samples = append(samples, sampleOf(func(sp *Sample) {
			sp.SrcLogID = id
			sp.CreatedAt = 1000 + id*100 // 1100..1500
		}))
	}
	eventID, _, err := s.IngestBreach(ctx, breachOf(samples, nil), 2000)
	require.NoError(t, err)

	// 窗口取 >=1200，命中 4 条（1200..1500），每页 2 条取第 2 页。
	got, total, err := s.ListEventSamples(ctx, eventID, 1200, 2, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 4, total)
	require.Len(t, got, 2)
	assert.EqualValues(t, 1300, got[0].CreatedAt, "第 2 页应接着第 1 页(1500,1400)")
	assert.EqualValues(t, 1200, got[1].CreatedAt)
}

// TestLoadOverview_CountsOnlyUnhandled KPI 只统计未处理事件，
// 已处置的历史数字会让「现在有多严重」失真。
func TestLoadOverview_CountsOnlyUnhandled(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	idA, _, err := s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) { sp.SrcLogID = 1; sp.LatencyMs = 99000 })}, nil), 2000)
	require.NoError(t, err)
	_, _, err = s.IngestBreach(ctx,
		breachOf([]Sample{sampleOf(func(sp *Sample) {
			sp.SrcLogID = 2
			sp.ChannelID = 9
			sp.LatencyMs = 44000
			sp.Username = "carol"
		})}, func(b *Breach) { b.ChannelID = 9 }), 2000)
	require.NoError(t, err)
	require.NoError(t, s.HandleEvent(ctx, idA, StatusHandled, "已修", "bob", 3000))

	ov, err := s.LoadOverview(ctx, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 1, ov.Unhandled)
	assert.EqualValues(t, 2, ov.TodayNew, "今日新增含已处置的")
	assert.EqualValues(t, 1, ov.HitCalls)
	assert.EqualValues(t, 44000, ov.MaxLatMs, "峰值不含已处置事件的 99s")
	assert.EqualValues(t, 1, ov.Users)
}

// TestAlertState_RoundTripAndReset 收敛状态读写与重置。
func TestAlertState_RoundTripAndReset(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	_, found, err := s.GetAlertState(ctx, 1)
	require.NoError(t, err)
	assert.False(t, found)

	require.NoError(t, s.UpsertAlertState(ctx,
		AlertState{EventID: 1, FirstAt: 100, LastAt: 200, SentCount: 2, Acked: true}))
	st, found, err := s.GetAlertState(ctx, 1)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 2, st.SentCount)
	assert.True(t, st.Acked)

	require.NoError(t, s.DeleteAlertState(ctx, 1))
	_, found, err = s.GetAlertState(ctx, 1)
	require.NoError(t, err)
	assert.False(t, found)
}

// TestSaveCursor_OnlyMovesForward 游标只前进不后退，避免重扫已处理区间。
func TestSaveCursor_OnlyMovesForward(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.SaveCursor(ctx, "main1", 5000, 1))
	require.NoError(t, s.SaveCursor(ctx, "main1", 3000, 2))

	got, err := s.Cursor(ctx, "main1")
	require.NoError(t, err)
	assert.EqualValues(t, 5000, got)
}

// TestApplyMigrations_Idempotent 重复执行迁移不报错（重启即触发）。
func TestApplyMigrations_Idempotent(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	require.NoError(t, ApplyMigrations(db))
}
