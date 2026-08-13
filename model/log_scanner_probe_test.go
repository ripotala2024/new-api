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
	// 物化列由 StreamErrorFromOther 推导，与生产写入路径一致：流异常筛选只认物化列，
	// 故此处必须同时填列，否则本用例退化为「零命中也算通过」。
	errorReasons := []string{"scanner_error", "client_gone", "timeout", "panic", "ping_fail"}
	for _, r := range errorReasons {
		other := common.MapToJsonStr(map[string]interface{}{
			"stream_status": map[string]interface{}{"status": "error", "end_reason": r},
		})
		require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true,
			Content: r, Other: other, StreamError: StreamErrorFromOther(other)}))
	}
	// 一条正常流，不应命中。
	okOther := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{"status": "ok", "end_reason": "done"},
	})
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true,
		Content: "ok", Other: okOther, StreamError: StreamErrorFromOther(okOther)}))

	_, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", "", "", 0, 100, 0, "", "", "", "error", "")
	require.NoError(t, err)
	assert.EqualValues(t, len(errorReasons), total, "全部异常 end_reason（含 scanner_error）应被命中，正常流排除")
}
