package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildStreamStatusOther 构造带 stream_status 的 Other JSON 文本。
func buildStreamStatusOther(t *testing.T, status, endReason string) string {
	t.Helper()
	return common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{
			"status":     status,
			"end_reason": endReason,
		},
	})
}

// seedStreamFilterLogs 写入三条日志：
//   - 流异常的消费日志（应被流异常过滤命中）
//   - 正常流的消费日志（不应命中）
//   - 非消费类型但 Other 恰好含相同标记（用于验证 type=2 约束由调用方保证，
//     applyStreamStatusFilter 本身只负责 Other LIKE，不越权限制 type）
func seedStreamFilterLogs(t *testing.T) {
	t.Helper()
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, ModelName: "gpt-4o", Content: "err-stream",
			Other: buildStreamStatusOther(t, "error", "client_gone")},
		{UserId: 1, Type: LogTypeConsume, ModelName: "gpt-4o", Content: "ok-stream",
			Other: buildStreamStatusOther(t, "ok", "done")},
		{UserId: 1, Type: LogTypeConsume, ModelName: "gpt-4o", Content: "no-stream",
			Other: ""},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}
}

func TestGetAllLogs_StreamStatusErrorFilter(t *testing.T) {
	setupLogTestDB(t)
	seedStreamFilterLogs(t)

	// streamStatus="error"：只返回流异常那条。
	got, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", "", "", 0, 100, 0, "", "", "", "error", "")
	require.NoError(t, err)
	assert.EqualValues(t, 1, total, "流异常过滤应只命中 1 条")
	require.Len(t, got, 1)
	assert.Equal(t, "err-stream", got[0].Content)

	// streamStatus="" ：不过滤，返回全部 3 条消费日志。
	got, total, err = GetAllLogs(LogTypeConsume, 0, 0, "", "", "", 0, 100, 0, "", "", "", "", "")
	require.NoError(t, err)
	assert.EqualValues(t, 3, total, "无流异常过滤应返回全部消费日志")
	assert.Len(t, got, 3)
}

func TestGetUserLogs_StreamStatusErrorFilter(t *testing.T) {
	setupLogTestDB(t)
	seedStreamFilterLogs(t)

	got, total, err := GetUserLogs(1, LogTypeConsume, 0, 0, "", "", 0, 100, "", "", "", "error")
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, got, 1)
	assert.Equal(t, "err-stream", got[0].Content)

	// 普通用户视图会剥离 stream_status，但过滤发生在 SQL 层，命中结果不受影响。
	got, _, err = GetUserLogs(1, LogTypeConsume, 0, 0, "", "", 0, 100, "", "", "", "")
	require.NoError(t, err)
	assert.Len(t, got, 3)
}

func TestGetAllLogs_StreamStatusFilterDoesNotMatchOkOrEmpty(t *testing.T) {
	setupLogTestDB(t)
	// 仅写入正常流 + 无 Other，确认流异常过滤零命中，避免误伤。
	require.NoError(t, createLog(&Log{UserId: 2, Type: LogTypeConsume, ModelName: "m",
		Other: buildStreamStatusOther(t, "ok", "done")}))
	require.NoError(t, createLog(&Log{UserId: 2, Type: LogTypeConsume, ModelName: "m", Other: ""}))

	_, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", "", "", 0, 100, 0, "", "", "", "error", "")
	require.NoError(t, err)
	assert.EqualValues(t, 0, total, "正常流与空 Other 不应被流异常过滤命中")
}
