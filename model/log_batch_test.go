package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// archivedItem 构造一条最小可用的归档条目，site/request_id 为幂等键必填项。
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

// request_id 是幂等键的一半，缺失则该条无法去重，重叠窗口会导致重复写入。
func TestBatchInsertLogs_RejectsEmptyRequestId(t *testing.T) {
	setupLogTestDB(t)

	_, _, err := BatchInsertLogs([]dto.LogBatchItem{archivedItem("zy-cn", "")})
	require.ErrorIs(t, err, ErrLogBatchRequestIdRequired)

	var total int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&total).Error)
	assert.EqualValues(t, 0, total)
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
