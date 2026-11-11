package model

import (
	"testing"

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

// other 为空或非法 JSON 时,prompt/completion 仍要可用,缓存拆分退化为 0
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
	require.NoError(t, err)
	assert.Equal(t, 700000, got.PromptTokens)
	assert.Equal(t, 0, got.CacheReadTokens)
}
