package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// archivedItem 构造一条不带 source_id 的归档条目，用于覆盖
// 「源站 ID 不可信（ClickHouse 展示序号）→ 回落 (site, request_id) 去重」的路径。
func archivedItem(site, requestId string) dto.LogBatchItem {
	return dto.LogBatchItem{
		UserId:    7,
		CreatedAt: 1700000000,
		Type:      LogTypeConsume,
		Username:  "alice",
		ModelName: "gpt-4o",
		Quota:     120,
		RequestId: requestId,
		Site:      site,
	}
}

// sourcedItem 构造带 source_id 的归档条目，走 (site, source_id) 主路径。
func sourcedItem(site string, sourceId int64, requestId string) dto.LogBatchItem {
	item := archivedItem(site, requestId)
	item.SourceId = sourceId
	return item
}

// retryChainItems 复刻真实场景：一次客户端请求打到三个渠道都失败，
// 源站为每次尝试各落一行错误日志，四行共用同一 request_id（取自 gin context，
// 请求生命周期内固定），仅 source_id / channel_id / upstream_request_id 不同。
func retryChainItems(site, requestId string, sourceIds ...int64) []dto.LogBatchItem {
	out := make([]dto.LogBatchItem, 0, len(sourceIds))
	for i, sid := range sourceIds {
		item := sourcedItem(site, sid, requestId)
		item.Type = LogTypeError
		item.ChannelId = 101 + i
		item.UpstreamRequestId = fmt.Sprintf("up-%d", sid)
		item.Content = fmt.Sprintf("upstream error: 503 (attempt %d)", i+1)
		out = append(out, item)
	}
	return out
}

func TestBatchInsertLogs_WritesAllFields(t *testing.T) {
	setupLogTestDB(t)

	item := dto.LogBatchItem{
		UserId:            7,
		CreatedAt:         1700000123,
		Type:              LogTypeConsume,
		Content:           "consume detail",
		Username:          "alice",
		TokenName:         "sk-token",
		ModelName:         "gpt-4o",
		Quota:             450,
		PromptTokens:      100,
		CompletionTokens:  200,
		UseTime:           3,
		IsStream:          true,
		ChannelId:         12,
		TokenId:           88,
		Group:             "vip",
		Ip:                "1.2.3.4",
		RequestId:         "req-full",
		UpstreamRequestId: "up-req-full",
		Other:             `{"model_ratio":2.5}`,
		Site:              "zy-cn",
	}

	inserted, skipped, err := BatchInsertLogs([]dto.LogBatchItem{item})
	require.NoError(t, err)
	require.Equal(t, 1, inserted)
	require.Equal(t, 0, skipped)

	var got Log
	require.NoError(t, LOG_DB.Where("request_id = ?", "req-full").First(&got).Error)
	assert.Equal(t, item.UserId, got.UserId)
	assert.Equal(t, item.CreatedAt, got.CreatedAt)
	assert.Equal(t, item.Type, got.Type)
	assert.Equal(t, item.Content, got.Content)
	assert.Equal(t, item.Username, got.Username)
	assert.Equal(t, item.TokenName, got.TokenName)
	assert.Equal(t, item.ModelName, got.ModelName)
	assert.Equal(t, item.Quota, got.Quota)
	assert.Equal(t, item.PromptTokens, got.PromptTokens)
	assert.Equal(t, item.CompletionTokens, got.CompletionTokens)
	assert.Equal(t, item.UseTime, got.UseTime)
	assert.Equal(t, item.IsStream, got.IsStream)
	assert.Equal(t, item.ChannelId, got.ChannelId)
	assert.Equal(t, item.TokenId, got.TokenId)
	assert.Equal(t, item.Group, got.Group)
	assert.Equal(t, item.Ip, got.Ip)
	assert.Equal(t, item.UpstreamRequestId, got.UpstreamRequestId)
	assert.Equal(t, item.Other, got.Other)
	assert.Equal(t, item.Site, got.Site)
	// 主键由目标库自增而非沿用源站，故必然为正且与源站主键无关。
	assert.Positive(t, got.Id)
}

// 一次请求在重试链上产生的多行日志共用同一 request_id，必须全部落地。
//
// 这是幂等键从 (site, request_id) 改为 (site, source_id) 的核心动因：
// request_id 标识一次「客户端请求」而非一行日志，用它去重会让三渠道降级产生的
// 4 行错误日志只剩 1 行，永久丢失「依次试了哪些渠道、各自如何失败」。
func TestBatchInsertLogs_PreservesRetryChain(t *testing.T) {
	setupLogTestDB(t)

	batch := retryChainItems("zy-cn", "req-503-chain", 9001, 9002, 9003, 9004)
	inserted, skipped, err := BatchInsertLogs(batch)
	require.NoError(t, err)
	assert.Equal(t, 4, inserted, "重试链四行须全部写入")
	assert.Zero(t, skipped)

	var got []Log
	require.NoError(t, LOG_DB.Where("request_id = ?", "req-503-chain").
		Order("source_id").Find(&got).Error)
	require.Len(t, got, 4)

	// 每行的渠道与上游请求 ID 各不相同，正是降级链的轨迹。
	assert.Equal(t, []int{101, 102, 103, 104},
		[]int{got[0].ChannelId, got[1].ChannelId, got[2].ChannelId, got[3].ChannelId})
	assert.Equal(t, "up-9001", got[0].UpstreamRequestId)
	assert.Equal(t, "up-9004", got[3].UpstreamRequestId)
}

// 重试链重复投递（重叠窗口）时按 source_id 逐行去重，不重复写入也不误吞。
func TestBatchInsertLogs_RetryChainIsIdempotent(t *testing.T) {
	setupLogTestDB(t)

	batch := retryChainItems("zy-cn", "req-503-chain", 9001, 9002, 9003, 9004)
	inserted, _, err := BatchInsertLogs(batch)
	require.NoError(t, err)
	require.Equal(t, 4, inserted)

	inserted, skipped, err := BatchInsertLogs(batch)
	require.NoError(t, err)
	assert.Zero(t, inserted)
	assert.Equal(t, 4, skipped)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&total).Error)
	assert.EqualValues(t, 4, total)
}

// 重试链分两批投递（跨分页边界）时，第二批不得被首批的 request_id 误判为重复。
// 去重查询必须限定 source_id=0 才不会误吞——这是本次修改最易回退的一处。
func TestBatchInsertLogs_RetryChainAcrossBatches(t *testing.T) {
	setupLogTestDB(t)

	first := retryChainItems("zy-cn", "req-split", 8001, 8002)
	inserted, _, err := BatchInsertLogs(first)
	require.NoError(t, err)
	require.Equal(t, 2, inserted)

	// 同一 request_id 的后续两行，source_id 不同故应全部写入。
	second := retryChainItems("zy-cn", "req-split", 8003, 8004)
	inserted, skipped, err := BatchInsertLogs(second)
	require.NoError(t, err)
	assert.Equal(t, 2, inserted, "同 request_id 但 source_id 不同的行不得被误吞")
	assert.Zero(t, skipped)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).
		Where("request_id = ?", "req-split").Count(&total).Error)
	assert.EqualValues(t, 4, total)
}

// source_id 相同但来源站不同：属不同站的不同日志，不可相互去重。
func TestBatchInsertLogs_SameSourceIdAcrossSitesBothStored(t *testing.T) {
	setupLogTestDB(t)

	inserted, skipped, err := BatchInsertLogs([]dto.LogBatchItem{
		sourcedItem("zy-cn", 555, "req-a"),
		sourcedItem("zy-intl", 555, "req-b"),
	})
	require.NoError(t, err)
	assert.Equal(t, 2, inserted)
	assert.Zero(t, skipped)
}

// source_id 缺失时回落 request_id 去重，与带 source_id 的行互不干扰：
// 前者是 ClickHouse 源站的降级路径，后者是主路径，同一目标站可能并存两类来源。
func TestBatchInsertLogs_FallbackAndSourcedCoexist(t *testing.T) {
	setupLogTestDB(t)

	// 无 source_id 的行按 request_id 去重
	inserted, _, err := BatchInsertLogs([]dto.LogBatchItem{archivedItem("ch-site", "req-x")})
	require.NoError(t, err)
	require.Equal(t, 1, inserted)

	inserted, skipped, err := BatchInsertLogs([]dto.LogBatchItem{archivedItem("ch-site", "req-x")})
	require.NoError(t, err)
	assert.Zero(t, inserted)
	assert.Equal(t, 1, skipped, "无 source_id 的行仍按 request_id 幂等")

	// 带 source_id 的行不受上面那条无 source_id 记录的影响
	inserted, skipped, err = BatchInsertLogs([]dto.LogBatchItem{
		sourcedItem("ch-site", 777, "req-x"),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, inserted, "带 source_id 的行应按 source_id 判定，不被 request_id 挡住")
	assert.Zero(t, skipped)
}

// 既无 source_id 又无 request_id 的条目无法参与幂等，必须整批拒绝。
func TestBatchInsertLogs_RejectsMissingIdentity(t *testing.T) {
	setupLogTestDB(t)

	_, _, err := BatchInsertLogs([]dto.LogBatchItem{archivedItem("zy-cn", "")})
	require.ErrorIs(t, err, ErrLogBatchIdentityRequired)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&total).Error)
	assert.Zero(t, total)
}

// 只有 source_id、无 request_id 的条目应正常写入（request_id 非必填）。
func TestBatchInsertLogs_AcceptsSourceIdWithoutRequestId(t *testing.T) {
	setupLogTestDB(t)

	inserted, _, err := BatchInsertLogs([]dto.LogBatchItem{sourcedItem("zy-cn", 6001, "")})
	require.NoError(t, err)
	assert.Equal(t, 1, inserted)
}

// 重叠窗口会重复投递已同步过的日志，第二次必须全部跳过而非写重复行。
func TestBatchInsertLogs_SkipsAlreadyStored(t *testing.T) {
	setupLogTestDB(t)

	batch := []dto.LogBatchItem{
		archivedItem("zy-cn", "req-1"),
		archivedItem("zy-cn", "req-2"),
	}
	inserted, skipped, err := BatchInsertLogs(batch)
	require.NoError(t, err)
	require.Equal(t, 2, inserted)
	require.Equal(t, 0, skipped)

	// 第二批含 1 条已存在 + 1 条新增，只应写入新增那条。
	inserted, skipped, err = BatchInsertLogs([]dto.LogBatchItem{
		archivedItem("zy-cn", "req-2"),
		archivedItem("zy-cn", "req-3"),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, inserted)
	assert.Equal(t, 1, skipped)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&total).Error)
	assert.EqualValues(t, 3, total, "重复投递不应产生重复行")
}

// 同一 request_id 在同批出现多次时只写第一条：
// 去重查库时它尚不存在，若不在批内登记会被整批写入。
func TestBatchInsertLogs_DedupesWithinSameBatch(t *testing.T) {
	setupLogTestDB(t)

	inserted, skipped, err := BatchInsertLogs([]dto.LogBatchItem{
		archivedItem("zy-cn", "req-dup"),
		archivedItem("zy-cn", "req-dup"),
		archivedItem("zy-cn", "req-uniq"),
	})
	require.NoError(t, err)
	assert.Equal(t, 2, inserted)
	assert.Equal(t, 1, skipped)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&total).Error)
	assert.EqualValues(t, 2, total)
}

// 幂等键是 (site, request_id) 组合：不同来源站的相同 request_id 是两条不同日志，
// 不可相互去重，否则多站同步时会互相吞掉对方的数据。
func TestBatchInsertLogs_SameRequestIdAcrossSitesBothStored(t *testing.T) {
	setupLogTestDB(t)

	inserted, skipped, err := BatchInsertLogs([]dto.LogBatchItem{
		archivedItem("zy-cn", "req-shared"),
		archivedItem("zy-intl", "req-shared"),
	})
	require.NoError(t, err)
	assert.Equal(t, 2, inserted)
	assert.Equal(t, 0, skipped)

	var sites []string
	require.NoError(t, LOG_DB.Model(&Log{}).
		Where("request_id = ?", "req-shared").
		Order("site").Pluck("site", &sites).Error)
	assert.Equal(t, []string{"zy-cn", "zy-intl"}, sites)
}

// site 为空是本站自产日志的标记，归档写入必须带来源站标识，
// 否则归档数据与目标站自产日志混为一体，无法区分也无法回滚。
func TestBatchInsertLogs_RejectsEmptySite(t *testing.T) {
	setupLogTestDB(t)

	_, _, err := BatchInsertLogs([]dto.LogBatchItem{
		archivedItem("zy-cn", "req-ok"),
		archivedItem("", "req-no-site"),
	})
	require.ErrorIs(t, err, ErrLogBatchSiteRequired)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&total).Error)
	assert.EqualValues(t, 0, total, "校验失败必须整批拒绝，不得部分写入")
}

func TestBatchInsertLogs_RejectsOversizedBatch(t *testing.T) {
	setupLogTestDB(t)

	batch := make([]dto.LogBatchItem, LogBatchMaxSize+1)
	for i := range batch {
		batch[i] = archivedItem("zy-cn", fmt.Sprintf("req-%d", i))
	}
	_, _, err := BatchInsertLogs(batch)
	require.Error(t, err)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&total).Error)
	assert.EqualValues(t, 0, total)
}

func TestBatchInsertLogs_EmptyBatchIsNoop(t *testing.T) {
	setupLogTestDB(t)

	inserted, skipped, err := BatchInsertLogs(nil)
	require.NoError(t, err)
	assert.Zero(t, inserted)
	assert.Zero(t, skipped)
}

// 去重查询按 logBatchDedupChunk 分块，块边界处不能漏判已存在项，
// 否则超过单块大小的批次会在重复投递时写出重复行。
func TestBatchInsertLogs_DedupAcrossChunkBoundary(t *testing.T) {
	setupLogTestDB(t)

	size := logBatchDedupChunk + 10
	require.LessOrEqual(t, size, LogBatchMaxSize)
	batch := make([]dto.LogBatchItem, size)
	for i := range batch {
		batch[i] = archivedItem("zy-cn", fmt.Sprintf("req-chunk-%d", i))
	}

	inserted, _, err := BatchInsertLogs(batch)
	require.NoError(t, err)
	require.Equal(t, size, inserted)

	// 整批重投：跨块的每一条都应判定为已存在。
	inserted, skipped, err := BatchInsertLogs(batch)
	require.NoError(t, err)
	assert.Zero(t, inserted)
	assert.Equal(t, size, skipped)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&total).Error)
	assert.EqualValues(t, size, total)
}
