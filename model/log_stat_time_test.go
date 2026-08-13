package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildFrtOther 构造带 frt(首字，毫秒)的 Other JSON 文本。
func buildFrtOther(t *testing.T, frtMs float64) string {
	t.Helper()
	return common.MapToJsonStr(map[string]interface{}{
		"frt": frtMs,
	})
}

// TestSumUsedQuota_UseTimeAndFrtStats 验证统计接口返回的用时/首字聚合。
//
// 数据布局（均为消费日志 type=2）：
//   - 流式 A：use_time=10s，frt=500ms
//   - 流式 B：use_time=20s，frt=1500ms
//   - 流式 C：use_time=30s，frt=2500ms
//   - 非流式 D：use_time=40s，无 frt（is_stream=false）
//
// 期望：
//   - 用时覆盖全部 4 条：avg=25, min=10, max=40
//   - 首字仅覆盖流式 A/B/C：avg=1500, min=500, max=2500
func TestSumUsedQuota_UseTimeAndFrtStats(t *testing.T) {
	setupLogTestDB(t)

	// 首字取值只认物化列 frt_ms（见 buildFrtExprs），故与生产写入路径一致地同时填列。
	frtA, frtB, frtC := 500.0, 1500.0, 2500.0
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 10, Other: buildFrtOther(t, frtA), FrtMs: &frtA},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 20, Other: buildFrtOther(t, frtB), FrtMs: &frtB},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 30, Other: buildFrtOther(t, frtC), FrtMs: &frtC},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: false, UseTime: 40, Other: ""},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)

	// 用时：全部 4 条消费日志。
	assert.InDelta(t, 25.0, stat.UseTimeAvg, 0.001, "用时平均应覆盖全部消费日志")
	assert.Equal(t, 10, stat.UseTimeMin, "用时最小")
	assert.Equal(t, 40, stat.UseTimeMax, "用时最大")

	// 首字：仅流式且有 frt 的 3 条。
	assert.InDelta(t, 1500.0, stat.FrtAvg, 0.001, "首字平均应仅覆盖流式日志")
	assert.Equal(t, 500, stat.FrtMin, "首字最小")
	assert.Equal(t, 2500, stat.FrtMax, "首字最大")
}

// TestSumUsedQuota_TimeStatsEmptySafe 验证无数据时聚合返回 0 而非报错。
func TestSumUsedQuota_TimeStatsEmptySafe(t *testing.T) {
	setupLogTestDB(t)

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Zero(t, stat.UseTimeAvg)
	assert.Zero(t, stat.UseTimeMin)
	assert.Zero(t, stat.UseTimeMax)
	assert.Zero(t, stat.FrtAvg)
	assert.Zero(t, stat.FrtMin)
	assert.Zero(t, stat.FrtMax)
}

// TestSumUsedQuota_FrtRespectsStreamErrorFilter 验证首字统计遵循流异常筛选。
func TestSumUsedQuota_FrtRespectsStreamErrorFilter(t *testing.T) {
	setupLogTestDB(t)

	// 流异常 + frt=800；正常流 + frt=200。
	errOther := common.MapToJsonStr(map[string]interface{}{
		"frt":           float64(800),
		"stream_status": map[string]interface{}{"status": "error", "end_reason": "scanner_error"},
	})
	okOther := common.MapToJsonStr(map[string]interface{}{
		"frt":           float64(200),
		"stream_status": map[string]interface{}{"status": "ok", "end_reason": "done"},
	})
	// frt_ms 与 stream_error 两个物化列都按生产写入口径填充：首字取值只认 frt_ms
	// （见 buildFrtExprs），流异常筛选只认 stream_error（见 streamErrorCond）。
	errFrt, okFrt := 800.0, 200.0
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 5,
		Other: errOther, FrtMs: &errFrt, StreamError: StreamErrorFromOther(errOther)}))
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, UseTime: 7,
		Other: okOther, FrtMs: &okFrt, StreamError: StreamErrorFromOther(okOther)}))

	// 选中流异常：首字只应统计到 800 那条。
	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "error")
	require.NoError(t, err)
	assert.Equal(t, 800, stat.FrtMin)
	assert.Equal(t, 800, stat.FrtMax)
	assert.InDelta(t, 800.0, stat.FrtAvg, 0.001)
	assert.Equal(t, 5, stat.UseTimeMax, "用时也应只覆盖流异常那条")
}
