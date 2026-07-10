package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildStatusOther 构造带 status_code 的错误日志 Other JSON。
func buildStatusOther(t *testing.T, code int) string {
	t.Helper()
	return common.MapToJsonStr(map[string]interface{}{
		"status_code": code,
	})
}

// TestSumUsedQuota_VisitCounts 验证访问计数全量合算：成功=type2/失败=type5/未知=其余，
// 且脱钩 type 下拉（无论传入哪个 logType，计数口径不变）。
func TestSumUsedQuota_VisitCounts(t *testing.T) {
	setupLogTestDB(t)

	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", UseTime: 1},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", UseTime: 2},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", UseTime: 3},
		{UserId: 1, Type: LogTypeError, ModelName: "m", Other: buildStatusOther(t, 499)},
		{UserId: 1, Type: LogTypeError, ModelName: "m", Other: buildStatusOther(t, 503)},
		{UserId: 1, Type: LogTypeTopup, ModelName: "m"}, // 未知
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	// 传消费类型，计数仍应全量合算。
	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Equal(t, 6, stat.Total, "总数=全部行")
	assert.Equal(t, 3, stat.SuccessCount, "成功=type2")
	assert.Equal(t, 2, stat.FailedCount, "失败=type5")
	assert.Equal(t, 1, stat.UnknownCount, "未知=其余")

	// 传错误类型，计数口径不变（脱钩 type）。
	stat2, err := SumUsedQuota(LogTypeError, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Equal(t, 6, stat2.Total)
	assert.Equal(t, 3, stat2.SuccessCount)
	assert.Equal(t, 2, stat2.FailedCount)
	assert.Equal(t, 1, stat2.UnknownCount)
}

// TestSumUsedQuota_ErrorCodes 验证错误码分布：仅 type=5，按 status_code 分组降序。
func TestSumUsedQuota_ErrorCodes(t *testing.T) {
	setupLogTestDB(t)

	logs := []*Log{
		{UserId: 1, Type: LogTypeError, ModelName: "m", Other: buildStatusOther(t, 499)},
		{UserId: 1, Type: LogTypeError, ModelName: "m", Other: buildStatusOther(t, 499)},
		{UserId: 1, Type: LogTypeError, ModelName: "m", Other: buildStatusOther(t, 499)},
		{UserId: 1, Type: LogTypeError, ModelName: "m", Other: buildStatusOther(t, 503)},
		// 消费日志不计入错误码分布。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", UseTime: 1},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	require.Len(t, stat.ErrorCodes, 2, "两种错误码")
	assert.Equal(t, 499, stat.ErrorCodes[0].Code, "最多的排前面")
	assert.Equal(t, 3, stat.ErrorCodes[0].Count)
	assert.Equal(t, 503, stat.ErrorCodes[1].Code)
	assert.Equal(t, 1, stat.ErrorCodes[1].Count)
}

// TestSumUsedQuota_PercentileDegradeNonPG 验证非 PG（此处 SQLite）百分位降级为 0。
func TestSumUsedQuota_PercentileDegradeNonPG(t *testing.T) {
	setupLogTestDB(t)
	require.False(t, common.UsingLogDatabase(common.DatabaseTypePostgreSQL), "测试库应为 SQLite")

	for i := 0; i < 5; i++ {
		require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", UseTime: i + 1}))
	}
	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Zero(t, stat.UseTimeP50, "非 PG 降级")
	assert.Zero(t, stat.UseTimeP95)
	assert.Zero(t, stat.UseTimeP99)
	assert.Zero(t, stat.FrtP50)
}

// TestSumUsedQuota_VisitCountsEmptySafe 无数据时计数全 0、错误码空。
func TestSumUsedQuota_VisitCountsEmptySafe(t *testing.T) {
	setupLogTestDB(t)
	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Zero(t, stat.Total)
	assert.Zero(t, stat.SuccessCount)
	assert.Empty(t, stat.ErrorCodes)
}
