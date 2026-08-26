package latmon

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// TestLatencyOf_StreamUsesFrt 流式取首字延迟（frt）而非总耗时。
//
// 这是本功能最核心的口径：流式请求的 use_time 含整段生成时间，用它判定
// 会把「正常生成长回答」误报成延迟故障。
//
// frt 单位是毫秒，与主站写入侧一致（service/log_info_generate.go:46
// 写的是 FirstResponseTime.UnixMilli() - StartTime.UnixMilli()），
// 故不做秒→毫秒换算；而 use_time 是秒，需要 ×1000。两者单位不同是
// 上游既有事实，此测试把它钉住。
func TestLatencyOf_StreamUsesFrt(t *testing.T) {
	row := upstream.LogRow{
		IsStream: true, UseTime: 120, Other: `{"frt":3500}`,
	}
	got, ok := latencyOf(row)
	require.True(t, ok)
	assert.EqualValues(t, 3500, got, "流式应取 frt=3500ms，而非 use_time=120s")
}

// TestLatencyOf_NonStreamUsesUseTime 非流式取整个请求耗时。
func TestLatencyOf_NonStreamUsesUseTime(t *testing.T) {
	row := upstream.LogRow{IsStream: false, UseTime: 42}
	got, ok := latencyOf(row)
	require.True(t, ok)
	assert.EqualValues(t, 42000, got)
}

// TestLatencyOf_StreamWithoutFrtIsSkipped 流式但无 frt 时必须跳过而非回落 use_time。
//
// 回落会造成系统性误报：断流的请求 use_time 往往很大，但那是断流问题
// （errmon 的职责），不是首字慢。计入分子会凭空抬高超标占比。
func TestLatencyOf_StreamWithoutFrtIsSkipped(t *testing.T) {
	for name, other := range map[string]string{
		"other 为空":     "",
		"other 无 frt 键": `{"admin_info":{}}`,
		"frt 为 0":      `{"frt":0}`,
		// -1000 是上游标记「断流未测到首字」的实际哨兵值，
		// 见 model/log.go:844 与 migration_test.go:102。
		"frt 为断流哨兵 -1000": `{"frt":-1000}`,
		"other 非法 JSON": `{broken`,
	} {
		t.Run(name, func(t *testing.T) {
			row := upstream.LogRow{IsStream: true, UseTime: 300, Other: other}
			_, ok := latencyOf(row)
			assert.False(t, ok, "流式无有效 frt 必须跳过，不得回落 use_time")
		})
	}
}

// TestLatencyOf_NonStreamZeroUseTimeIsSkipped 非流式 use_time 为 0 视为无观测值。
func TestLatencyOf_NonStreamZeroUseTimeIsSkipped(t *testing.T) {
	_, ok := latencyOf(upstream.LogRow{IsStream: false, UseTime: 0})
	assert.False(t, ok)
}

// TestFrtFromOther_ParsesFloatAndInt frt 可能是浮点也可能是整数，两者都要认。
func TestFrtFromOther_ParsesFloatAndInt(t *testing.T) {
	cases := map[string]float64{
		`{"frt":1250.5}`:              1250.5,
		`{"frt":2000}`:                2000,
		`{"frt":800,"model_ratio":15}`: 800,
	}
	for raw, want := range cases {
		got, ok := frtFromOther(raw)
		require.True(t, ok, raw)
		assert.InDelta(t, want, got, 0.0001, raw)
	}
}

// TestGroupStat_RatioAndBreach 占比计算与越线判定。
func TestGroupStat_RatioAndBreach(t *testing.T) {
	g := GroupStat{Total: 100, Hit: 62, StreamHit: 40}
	assert.Equal(t, 62, g.RatioPct())
	assert.EqualValues(t, 22, g.NonStreamHit())
	assert.True(t, g.Breached(20, 50))
}

// TestGroupStat_MinSamplesGuardsAgainstNoise 样本不足时不判定。
//
// 这是防误报的关键：窗口里只有 1 次调用且恰好超阈值，占比就是 100%，
// 据此报警是纯噪声。
func TestGroupStat_MinSamplesGuardsAgainstNoise(t *testing.T) {
	g := GroupStat{Total: 1, Hit: 1}
	assert.Equal(t, 100, g.RatioPct())
	assert.False(t, g.Breached(20, 50), "样本数 1 < minSamples 20，不该判定越线")
	assert.True(t, g.Breached(1, 50), "minSamples 放到 1 才允许判定")
}

// TestGroupStat_RatioIsStrictlyGreater 占比等于门槛时不建事件。
// 阈值语义统一为「严格大于」，避免配 50% 时把恰好一半的情况也算故障。
func TestGroupStat_RatioIsStrictlyGreater(t *testing.T) {
	g := GroupStat{Total: 10, Hit: 5}
	assert.Equal(t, 50, g.RatioPct())
	assert.False(t, g.Breached(1, 50), "占比 == 门槛不越线")
	assert.True(t, g.Breached(1, 49))
}

// TestGroupStat_ZeroTotalNoDivideByZero 空窗口不得除零 panic。
func TestGroupStat_ZeroTotalNoDivideByZero(t *testing.T) {
	g := GroupStat{}
	assert.Equal(t, 0, g.RatioPct())
	assert.False(t, g.Breached(1, 1))
}

// TestMergeKeyOf_IgnoresStatusCodeAndUser 合并键只含站点+渠道+模型。
// 不含用户/令牌：同一渠道模型慢是渠道的问题，按用户拆会把一次故障
// 炸成几十个事件。
func TestMergeKeyOf_IgnoresStatusCodeAndUser(t *testing.T) {
	a := mergeKeyOf("main1", 7, "gpt-4")
	b := mergeKeyOf("main1", 7, "gpt-4")
	assert.Equal(t, a, b)

	assert.NotEqual(t, a, mergeKeyOf("main2", 7, "gpt-4"), "站点不同应分开")
	assert.NotEqual(t, a, mergeKeyOf("main1", 8, "gpt-4"), "渠道不同应分开")
	assert.NotEqual(t, a, mergeKeyOf("main1", 7, "gpt-4o"), "模型不同应分开")
}

// TestValidateConfig 边界校验。
func TestValidateConfig(t *testing.T) {
	ok := Config{ThresholdMs: 30000, RatioPct: 50, WindowSec: 300, PollSec: 60, MinSamples: 20}
	require.NoError(t, ValidateConfig(ok))

	bad := map[string]Config{
		"阈值为 0":        {ThresholdMs: 0, RatioPct: 50, WindowSec: 300, PollSec: 60, MinSamples: 20},
		"占比 0":         {ThresholdMs: 1000, RatioPct: 0, WindowSec: 300, PollSec: 60, MinSamples: 20},
		"占比超 100":      {ThresholdMs: 1000, RatioPct: 101, WindowSec: 300, PollSec: 60, MinSamples: 20},
		"窗口为 0":        {ThresholdMs: 1000, RatioPct: 50, WindowSec: 0, PollSec: 60, MinSamples: 20},
		"轮询周期为 0":      {ThresholdMs: 1000, RatioPct: 50, WindowSec: 300, PollSec: 0, MinSamples: 20},
		"最小样本为 0":      {ThresholdMs: 1000, RatioPct: 50, WindowSec: 300, PollSec: 60, MinSamples: 0},
	}
	for name, c := range bad {
		t.Run(name, func(t *testing.T) {
			assert.Error(t, ValidateConfig(c))
		})
	}
}

// TestNextSend_ConvergenceSchedule 告警收敛节奏 1 报立即 → +5min → +30min → 静默。
// 与 errmon / userbalance 必须完全一致（三处推同一个钉钉群）。
func TestNextSend_ConvergenceSchedule(t *testing.T) {
	const t0 = int64(10_000)

	ok, seq := NextSend(AlertState{}, false, t0)
	require.True(t, ok)
	assert.Equal(t, 1, seq, "首次必发")

	st := AlertState{EventID: 1, FirstAt: t0, LastAt: t0, SentCount: 1}
	ok, _ = NextSend(st, true, t0+299)
	assert.False(t, ok, "第 1 报后 5 分钟内静默")

	ok, seq = NextSend(st, true, t0+300)
	require.True(t, ok)
	assert.Equal(t, 2, seq)

	st.SentCount, st.LastAt = 2, t0+300
	ok, _ = NextSend(st, true, t0+300+1799)
	assert.False(t, ok, "第 2 报后 30 分钟内静默")

	ok, seq = NextSend(st, true, t0+300+1800)
	require.True(t, ok)
	assert.Equal(t, 3, seq)

	st.SentCount, st.LastAt = 3, t0+300+1800
	ok, _ = NextSend(st, true, t0+999_999)
	assert.False(t, ok, "第 3 报后永久静默直至人工处置")
}

// TestNextSend_AckedStaysSilent 已确认的事件不再推送。
func TestNextSend_AckedStaysSilent(t *testing.T) {
	st := AlertState{EventID: 1, FirstAt: 100, LastAt: 100, SentCount: 1, Acked: true}
	ok, _ := NextSend(st, true, 100+99999)
	assert.False(t, ok)
}
