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
	// total 仅统计 API 请求（type 2/5，按 request_id 去重；此处 request_id 均为空，逐条计数），
	// 排除充值/管理等非请求日志（如 topup），故为 3 成功 + 2 失败 = 5，不含 topup 那条。
	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Equal(t, 5, stat.Total, "总数=API请求(type2/5)，排除topup")
	assert.Equal(t, 3, stat.SuccessCount, "成功=type2")
	assert.Equal(t, 2, stat.FailedCount, "失败=type5")
	assert.Equal(t, 1, stat.UnknownCount, "未知=其余")

	// 传错误类型，计数口径不变（脱钩 type）。
	stat2, err := SumUsedQuota(LogTypeError, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Equal(t, 5, stat2.Total)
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

// TestSumUsedQuota_VisitCountsEmptySafe 无数据时计数全 0、错误码空、直方图桶全 0。
func TestSumUsedQuota_VisitCountsEmptySafe(t *testing.T) {
	setupLogTestDB(t)
	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Zero(t, stat.Total)
	assert.Zero(t, stat.SuccessCount)
	assert.Empty(t, stat.ErrorCodes)
	require.Len(t, stat.UseTimeHist, len(statHistUpperBoundsSec)+1, "桶数=边界数+1")
	for _, v := range stat.UseTimeHist {
		assert.Zero(t, v, "空数据桶应为 0")
	}
}

// TestSumUsedQuota_UseTimeHistogram 验证耗时直方图分桶：跨库通用（此处 SQLite）。
// 桶：<1 / 1-2 / 2-4 / 4-8 / 8-16 / 16-32 / 32-64 / ≥64（左闭右开）。
func TestSumUsedQuota_UseTimeHistogram(t *testing.T) {
	setupLogTestDB(t)

	// 每个用时精心落入不同桶：0(b0),1(b1),3(b2),5(b3),10(b4),20(b5),40(b6),100(b7),再补一个 1(b1)。
	useTimes := []int{0, 1, 3, 5, 10, 20, 40, 100, 1}
	for _, ut := range useTimes {
		require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeConsume, ModelName: "m", UseTime: ut}))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	require.Len(t, stat.UseTimeHist, 8)
	want := []int{1, 2, 1, 1, 1, 1, 1, 1} // b1 有两条(用时=1 两次)
	assert.Equal(t, want, stat.UseTimeHist, "各桶计数应精确匹配")
	// 桶计数之和 == 总消费日志数。
	sum := 0
	for _, v := range stat.UseTimeHist {
		sum += v
	}
	assert.Equal(t, len(useTimes), sum, "桶计数之和=样本数")
}

// TestBuildHistBucketExprs 验证桶表达式数量与边界条件（纯字符串构造，无 DB）。
func TestBuildHistBucketExprs(t *testing.T) {
	exprs := buildHistBucketExprs("use_time")
	require.Len(t, exprs, len(statHistUpperBoundsSec)+1)
	assert.Contains(t, exprs[0], "use_time < 1", "首桶为 <1")
	assert.Contains(t, exprs[len(exprs)-1], "use_time >= 64", "末桶为 ≥64")
}

// TestToInt 验证 map scan 数值归一化覆盖各驱动返回类型。
func TestToInt(t *testing.T) {
	assert.Equal(t, 5, toInt(int64(5)))
	assert.Equal(t, 5, toInt(5))
	assert.Equal(t, 5, toInt(float64(5)))
	assert.Equal(t, 5, toInt([]byte("5")))
	assert.Equal(t, 5, toInt("5"))
	assert.Equal(t, 0, toInt(nil))
}

// TestSumUsedQuota_StreamErrorCount 验证流异常计数：仅 type=2 且 Other.stream_status.status=error，
// 不影响成功/失败归类（流异常本身计入 success）。
func TestSumUsedQuota_StreamErrorCount(t *testing.T) {
	setupLogTestDB(t)

	streamErrOther := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{"status": "error"},
	})
	streamOKOther := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{"status": "ok"},
	})
	// 物化列与生产写入路径一致地由 StreamErrorFromOther 推导：统计只认物化列。
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamErrOther,
			StreamError: StreamErrorFromOther(streamErrOther)},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamErrOther,
			StreamError: StreamErrorFromOther(streamErrOther)},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamOKOther,
			StreamError: StreamErrorFromOther(streamOKOther)},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m"},
		{UserId: 1, Type: LogTypeError, ModelName: "m", Other: buildStatusOther(t, 500)},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Equal(t, 2, stat.StreamErrorCount, "只数流异常那两条")
	assert.Equal(t, 4, stat.SuccessCount, "流异常仍计入成功=type2 共4条")
	assert.Equal(t, 1, stat.FailedCount, "失败=type5")
}

// TestStreamErrorFromOther 锁定物化列 stream_error 的取值口径。
// 该函数是自产日志、跨站归档、历史回填三条写入路径的唯一真源，
// 口径漂移会让同一份数据在不同写入路径下统计结果不同。
func TestStreamErrorFromOther(t *testing.T) {
	streamStatusOther := func(status string) string {
		return common.MapToJsonStr(map[string]interface{}{
			"stream_status": map[string]interface{}{"status": status},
		})
	}
	trueVal, falseVal := true, false
	cases := []struct {
		name  string
		other string
		want  *bool
	}{
		{"流异常判为 true", streamStatusOther("error"), &trueVal},
		{"流正常判为 false", streamStatusOther("ok"), &falseVal},
		{"无 stream_status 保持 NULL", common.MapToJsonStr(map[string]interface{}{"frt": 100}), nil},
		{"空 other 保持 NULL", "", nil},
		{"空 JSON 保持 NULL", "{}", nil},
		{"非法 JSON 保持 NULL 而非报错", "{not json", nil},
		{"stream_status 非对象保持 NULL", `{"stream_status":"error"}`, nil},
		{"status 缺失保持 NULL", `{"stream_status":{"end_reason":"eof"}}`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := StreamErrorFromOther(tc.other)
			if tc.want == nil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, *tc.want, *got)
		})
	}
}

// TestSumUsedQuota_StreamErrorCountOnlyMaterialized 锁定流异常统计只认物化列。
//
// 兜底 other LIKE 已移除（会让查询无法走 idx_logs_stream_error_created）。
// 这里固定三条契约：物化 true 计入；物化 false 即便 other 含 error 子串也不计入；
// stream_error IS NULL 一律不计入，NULL 不得被当作异常。
// 契约的前提是回填已完成——若未回填完就升级，历史异常行会漏统计。
func TestSumUsedQuota_StreamErrorCountOnlyMaterialized(t *testing.T) {
	setupLogTestDB(t)

	streamErrOther := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{"status": "error"},
	})
	streamOKOther := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{"status": "ok"},
	})
	trueVal, falseVal := true, false
	logs := []*Log{
		// 已物化 true：命中，不依赖 other。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamErrOther, StreamError: &trueVal},
		// 已物化 false 但 other 含 error 子串：物化列是唯一真源，不得命中。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamOKOther, StreamError: &falseVal},
		// 物化列 NULL 且 other 含 error 子串：不再 LIKE 兜底，不计入。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamErrOther},
		// 物化列 NULL 且 other 正常：不计入。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamOKOther},
		// 非流式：不参与流异常统计。
		{UserId: 1, Type: LogTypeConsume, ModelName: "m"},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Equal(t, 1, stat.StreamErrorCount, "只数 stream_error=true 那一条，NULL 行不兜底")
	assert.Equal(t, 5, stat.SuccessCount, "流异常仍计入成功=type2")
}

// TestSumErrorDetailByIP_ByStatusCode 普通错误码：按 IP 分组，错误=该码 type5，成功=该IP全部 type2。
func TestSumErrorDetailByIP_ByStatusCode(t *testing.T) {
	setupLogTestDB(t)
	logs := []*Log{
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", Other: buildStatusOther(t, 500)},
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", Other: buildStatusOther(t, 500)},
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1"},
		{UserId: 1, Type: LogTypeError, Ip: "2.2.2.2", Other: buildStatusOther(t, 500)},
		{UserId: 1, Type: LogTypeError, Ip: "2.2.2.2", Other: buildStatusOther(t, 503)}, // 别的码不计入 500
		{UserId: 1, Type: LogTypeConsume, Ip: "2.2.2.2"},
		{UserId: 1, Type: LogTypeConsume, Ip: "2.2.2.2"},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	rows, err := SumErrorDetailByIP("500", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 2, "两个 IP 命中 500")
	assert.Equal(t, "1.1.1.1", rows[0].Ip, "错误多的排前面")
	assert.Equal(t, 2, rows[0].ErrorCount)
	assert.Equal(t, 1, rows[0].SuccessCount)
	assert.Equal(t, "2.2.2.2", rows[1].Ip)
	assert.Equal(t, 1, rows[1].ErrorCount, "只数 500，不含 503")
	assert.Equal(t, 2, rows[1].SuccessCount)
}

// TestSumErrorDetailByIP_StreamError 流异常：错误=该IP type2且 stream_error=true，成功=该IP全部type2。
// 明细页与 stat 卡片的 stream_error_count 必须同口径（都只认物化列），
// 否则点开卡片看到的行数会多于卡片数字。
func TestSumErrorDetailByIP_StreamError(t *testing.T) {
	setupLogTestDB(t)
	serr := common.MapToJsonStr(map[string]interface{}{"stream_status": map[string]interface{}{"status": "error"}})
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1", IsStream: true, Other: serr,
			StreamError: StreamErrorFromOther(serr)},
		// 物化列 NULL 但 other 含 error 子串：与 stat 卡片同口径，不计入。
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1", IsStream: true, Other: serr},
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1"},
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", Other: buildStatusOther(t, 500)}, // 非流异常不计
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}
	rows, err := SumErrorDetailByIP("stream_error", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 1, rows[0].ErrorCount, "只数物化为 true 的那条，NULL 行不兜底")
	assert.Equal(t, 3, rows[0].SuccessCount, "该IP全部type2=3条")
}

// TestSumErrorDetailByIP_EmptyIP 空 IP 归为一行，不报错。
func TestSumErrorDetailByIP_EmptyIP(t *testing.T) {
	setupLogTestDB(t)
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeError, Ip: "", Other: buildStatusOther(t, 500)}))
	rows, err := SumErrorDetailByIP("500", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "", rows[0].Ip)
	assert.Equal(t, 1, rows[0].ErrorCount)
}

// TestListErrorDetailLogs_ByStatusCode 下钻明细：只返回指定 IP + 指定错误码的 type5，按时间升序；
// 且与 SumErrorDetailByIP 的 error_count 口径一致（同 IP 同码，下钻条数 == 聚合错误数）。
func TestListErrorDetailLogs_ByStatusCode(t *testing.T) {
	setupLogTestDB(t)
	logs := []*Log{
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", CreatedAt: 300, ModelName: "m", Other: buildStatusOther(t, 500), Content: "err-c"},
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", CreatedAt: 100, ModelName: "m", Other: buildStatusOther(t, 500), Content: "err-a"},
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", CreatedAt: 200, ModelName: "m", Other: buildStatusOther(t, 500), Content: "err-b"},
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", CreatedAt: 150, ModelName: "m", Other: buildStatusOther(t, 503)}, // 别的码不返回
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1", CreatedAt: 120},                                               // 成功不返回
		{UserId: 1, Type: LogTypeError, Ip: "2.2.2.2", CreatedAt: 110, ModelName: "m", Other: buildStatusOther(t, 500)}, // 别的 IP 不返回
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	rows, err := ListErrorDetailLogs("500", "1.1.1.1", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 3, "只含 1.1.1.1 的 500 错误")
	// 时间升序：100 -> 200 -> 300
	assert.Equal(t, int64(100), rows[0].CreatedAt)
	assert.Equal(t, int64(200), rows[1].CreatedAt)
	assert.Equal(t, int64(300), rows[2].CreatedAt)
	assert.Equal(t, "err-a", rows[0].Content, "content 列即错误详情")
	assert.Equal(t, 500, rows[0].StatusCode)

	// 口径一致：下钻条数 == 聚合 error_count。
	agg, err := SumErrorDetailByIP("500", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	var aggCount int
	for _, r := range agg {
		if r.Ip == "1.1.1.1" {
			aggCount = r.ErrorCount
		}
	}
	assert.Equal(t, aggCount, len(rows), "下钻条数与聚合错误数口径一致")
}

// TestListErrorDetailLogs_StreamError 流异常下钻：只返回该 IP 的 type2+stream_error=true，status_code 归 0。
// 下钻条数须与 SumErrorDetailByIP 的 error_count 一致（共用 buildErrorDetailCond）。
func TestListErrorDetailLogs_StreamError(t *testing.T) {
	setupLogTestDB(t)
	serr := common.MapToJsonStr(map[string]interface{}{"stream_status": map[string]interface{}{"status": "error"}})
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1", CreatedAt: 100, IsStream: true, Other: serr,
			StreamError: StreamErrorFromOther(serr), Content: "s-err"},
		// 物化列 NULL 但 other 含 error 子串：不再兜底，不返回。
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1", CreatedAt: 110, IsStream: true, Other: serr, Content: "s-err-nullcol"},
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1", CreatedAt: 120}, // 正常消费不返回
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", CreatedAt: 130, Other: buildStatusOther(t, 500)}, // 非流异常不返回
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}
	rows, err := ListErrorDetailLogs("stream_error", "1.1.1.1", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, int64(100), rows[0].CreatedAt)
	assert.Equal(t, 0, rows[0].StatusCode, "流异常无 status_code")
	assert.Equal(t, "s-err", rows[0].Content)

	// 与聚合口径对齐：同 IP 下钻条数 == 聚合 error_count。
	agg, err := SumErrorDetailByIP("stream_error", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, agg, 1)
	assert.Equal(t, len(rows), agg[0].ErrorCount, "下钻条数须与聚合错误数一致")
}

// TestListErrorDetailLogs_Errors 参数校验：空 IP 与非法错误码返回错误。
func TestListErrorDetailLogs_Errors(t *testing.T) {
	setupLogTestDB(t)
	_, err := ListErrorDetailLogs("500", "", 0, 0, "", "", "", 0, "")
	require.Error(t, err, "空 IP 应报错")
	_, err = ListErrorDetailLogs("not-a-code", "1.1.1.1", 0, 0, "", "", "", 0, "")
	require.Error(t, err, "非法错误码应报错")
}
