package model

import (
	"context"
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 回查接口的核心契约:
//  1. 只返回指定令牌自己产生的日志(越权隔离)
//  2. 缓存拆分必须从 other 还原(缓存读单价约为输入价的 1/10,丢了就会算贵)
//  3. 本身是本地估算产物的日志不能被当作真值回填
func TestGetConsumeUsageByRequestId(t *testing.T) {
	setupLogTestDB(t)

	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeConsume,
		RequestId: "req-real", PromptTokens: 18296, CompletionTokens: 198,
		Other: `{"cache_tokens":50728,"cache_creation_tokens":17041,` +
			`"cache_creation_tokens_5m":17041,"usage_semantic":"anthropic",` +
			`"input_tokens_total":69024}`,
	}).Error)

	t.Run("返回真实用量并还原缓存拆分", func(t *testing.T) {
		got, err := GetConsumeUsageByRequestId("req-real", 10)
		require.NoError(t, err)
		assert.Equal(t, 18296, got.PromptTokens)
		assert.Equal(t, 198, got.CompletionTokens)
		assert.Equal(t, 50728, got.CacheReadTokens)
		assert.Equal(t, 17041, got.CacheCreationTokens)
		assert.Equal(t, 17041, got.CacheCreationTokens5m)
		assert.Equal(t, "anthropic", got.UsageSemantic)
		assert.Equal(t, 69024, got.InputTokensTotal)
	})

	t.Run("换成别的令牌查不到同一条", func(t *testing.T) {
		_, err := GetConsumeUsageByRequestId("req-real", 99)
		assert.ErrorIs(t, err, ErrUsageLookupNotFound)
	})

	t.Run("tokenId为0时不限定令牌", func(t *testing.T) {
		got, err := GetConsumeUsageByRequestId("req-real", 0)
		require.NoError(t, err)
		assert.Equal(t, 18296, got.PromptTokens)
	})

	t.Run("request_id为空直接视为未找到", func(t *testing.T) {
		_, err := GetConsumeUsageByRequestId("", 10)
		assert.ErrorIs(t, err, ErrUsageLookupNotFound)
	})

	t.Run("不存在的request_id", func(t *testing.T) {
		_, err := GetConsumeUsageByRequestId("req-missing", 10)
		assert.ErrorIs(t, err, ErrUsageLookupNotFound)
	})
}

// 本地估算产生的日志不能被回填使用,否则等于把估算值再传一手
func TestGetConsumeUsageByRequestId_RejectsLocallyEstimatedLog(t *testing.T) {
	setupLogTestDB(t)

	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeConsume,
		RequestId: "req-estimated", PromptTokens: 2951734, CompletionTokens: 0,
		Other: `{"admin_info":{"local_count_tokens":true},"cache_tokens":0}`,
	}).Error)

	_, err := GetConsumeUsageByRequestId("req-estimated", 10)
	assert.ErrorIs(t, err, ErrUsageLookupNotFound)
}

func TestGetConsumeUsageByRequestId_PreservesConfirmedInputOnInterruptedStream(t *testing.T) {
	setupLogTestDB(t)
	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeConsume,
		RequestId: "req-partial", PromptTokens: 96, CompletionTokens: 16,
		Other: `{"admin_info":{"local_count_tokens": true},"upstream_input_usage":true,"cache_tokens":896854,"cache_creation_tokens":655,"cache_creation_tokens_5m":655,"usage_semantic":"anthropic"}`,
	}).Error)
	got, err := GetConsumeUsageByRequestId("req-partial", 10)
	require.NoError(t, err)
	assert.Equal(t, 96, got.PromptTokens)
	assert.Equal(t, 16, got.CompletionTokens)
	assert.Equal(t, 896854, got.CacheReadTokens)
	assert.Equal(t, 655, got.CacheCreationTokens5m)
	assert.True(t, got.LocalCountTokens)
	_, err = GetConsumeUsageByRequestId("req-partial", 99)
	assert.ErrorIs(t, err, ErrUsageLookupNotFound)
}

// 非消费类型的日志(充值/管理等)不应被当作用量来源
func TestGetConsumeUsageByRequestId_IgnoresNonConsumeLog(t *testing.T) {
	setupLogTestDB(t)

	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeTopup,
		RequestId: "req-topup", PromptTokens: 123,
	}).Error)

	_, err := GetConsumeUsageByRequestId("req-topup", 10)
	assert.ErrorIs(t, err, ErrUsageLookupNotFound)
}

// 空 other 兼容旧无缓存日志；损坏 JSON 必须拒绝，不能把丢失缓存误当成 0。
func TestGetConsumeUsageByRequestId_TolerantToOther(t *testing.T) {
	setupLogTestDB(t)

	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeConsume,
		RequestId: "req-no-other", PromptTokens: 800000, CompletionTokens: 5,
	}).Error)
	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeConsume,
		RequestId: "req-bad-other", PromptTokens: 700000, CompletionTokens: 7,
		Other: `{not json`,
	}).Error)

	got, err := GetConsumeUsageByRequestId("req-no-other", 10)
	require.NoError(t, err)
	assert.Equal(t, 800000, got.PromptTokens)
	assert.Equal(t, 0, got.CacheReadTokens)

	got, err = GetConsumeUsageByRequestId("req-bad-other", 10)
	require.ErrorIs(t, err, ErrUsageLookupInvalidMetadata)
	assert.Nil(t, got)
}

func TestGetConsumeUsageByRequestId_ReportsUpstreamStreamStatus(t *testing.T) {
	setupLogTestDB(t)
	cases := []struct {
		name      string
		other     string
		wantNil   bool
		wantState string
		wantEnd   string
	}{
		{"abnormal stream", `{"stream_status":{"status":"error","end_reason":"client_gone"}}`, false, "error", "client_gone"},
		{"normal stream", `{"stream_status":{"status":"ok","end_reason":"done"}}`, false, "ok", "done"},
		{"legacy log without stream status", `{"cache_tokens":0}`, true, "", ""},
	}
	for i, tc := range cases {
		requestID := fmt.Sprintf("req-stream-%d", i)
		require.NoError(t, LOG_DB.Create(&Log{
			UserId: 1, TokenId: 10, Type: LogTypeConsume, RequestId: requestID,
			PromptTokens: 10, CompletionTokens: 2, Other: tc.other,
		}).Error)
		got, err := GetConsumeUsageByRequestId(requestID, 10)
		require.NoError(t, err)
		if tc.wantNil {
			assert.Nil(t, got.StreamStatus)
			continue
		}
		require.NotNil(t, got.StreamStatus)
		assert.Equal(t, tc.wantState, got.StreamStatus.Status)
		assert.Equal(t, tc.wantEnd, got.StreamStatus.EndReason)
	}
}

func TestGetConsumeUsageByRequestId_MultipleRowsAndContextCancel(t *testing.T) {
	setupLogTestDB(t)

	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeError,
		RequestId: "req-multi", PromptTokens: 1, CompletionTokens: 1,
	}).Error)
	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeConsume,
		RequestId: "req-multi", PromptTokens: 100, CompletionTokens: 10,
	}).Error)
	require.NoError(t, LOG_DB.Create(&Log{
		UserId: 1, TokenId: 10, Type: LogTypeConsume,
		RequestId: "req-multi", PromptTokens: 200, CompletionTokens: 20,
		Other: `{"stream_status":{"status":"error","end_reason":"client_gone"}}`,
	}).Error)

	got, err := GetConsumeUsageByRequestId("req-multi", 10)
	require.NoError(t, err)
	assert.Equal(t, 200, got.PromptTokens)
	assert.Equal(t, 20, got.CompletionTokens)
	require.NotNil(t, got.StreamStatus)
	assert.Equal(t, "error", got.StreamStatus.Status)

	_, err = GetConsumeUsageByRequestId("req-multi", 99)
	assert.ErrorIs(t, err, ErrUsageLookupNotFound)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = GetConsumeUsageByRequestIdWithContext(ctx, "req-multi", 10)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestGetConsumeUsageByRequestId_RejectsArchivedLogsForLocalToken(t *testing.T) {
	setupLogTestDB(t)
	previousSite := common.SiteName
	common.SiteName = "local-station"
	t.Cleanup(func() { common.SiteName = previousSite })
	require.NoError(t, LOG_DB.Create(&[]Log{
		{RequestId: "shared-request", TokenId: 10, Type: LogTypeConsume, Site: common.SiteName, PromptTokens: 20},
		{RequestId: "legacy-local-request", TokenId: 10, Type: LogTypeConsume, PromptTokens: 40},
	}).Error)
	inserted, skipped, err := BatchInsertLogs([]dto.LogBatchItem{
		{RequestId: "shared-request", TokenId: 10, Site: "remote-station", SourceId: 1, Type: LogTypeConsume, PromptTokens: 99},
		{RequestId: "archived-with-source-id", TokenId: 10, Site: common.SiteName, SourceId: 2, Type: LogTypeConsume, PromptTokens: 99},
		{RequestId: "archived-without-source-id", TokenId: 10, Site: "clickhouse-station", Type: LogTypeConsume, PromptTokens: 99},
	})
	require.NoError(t, err)
	require.Equal(t, 3, inserted)
	require.Zero(t, skipped)

	for requestID, want := range map[string]int{"shared-request": 20, "legacy-local-request": 40} {
		got, err := GetConsumeUsageByRequestId(requestID, 10)
		require.NoError(t, err)
		assert.Equal(t, want, got.PromptTokens)
	}
	for _, requestID := range []string{"archived-with-source-id", "archived-without-source-id"} {
		_, err := GetConsumeUsageByRequestId(requestID, 10)
		assert.ErrorIs(t, err, ErrUsageLookupNotFound)
	}
}
