package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 验证 scanner_error 等各类异常 end_reason 均被 status=error 过滤命中。
func TestGetAllLogs_StreamStatusCoversAllErrorReasons(t *testing.T) {
	setupLogTestDB(t)

	// 各异常结束原因，后端 appendStreamStatus 都会写成 status=error。
	errorReasons := []string{"scanner_error", "client_gone", "timeout", "panic", "ping_fail"}
	for _, r := range errorReasons {
		other := common.MapToJsonStr(map[string]interface{}{
			"stream_status": map[string]interface{}{"status": "error", "end_reason": r},
		})
		require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", Content: r, Other: other}))
	}
	// 一条正常流，不应命中。
	okOther := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{"status": "ok", "end_reason": "done"},
	})
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", Content: "ok", Other: okOther}))

	_, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", "", "", 0, 100, 0, "", "", "", "error", "")
	require.NoError(t, err)
	assert.EqualValues(t, len(errorReasons), total, "全部异常 end_reason（含 scanner_error）应被命中，正常流排除")
}
