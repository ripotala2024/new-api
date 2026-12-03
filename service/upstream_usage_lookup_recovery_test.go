package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestResolveConsumeUsageLookupExtraHop(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Log{}, &model.User{}, &model.Token{}, &model.UsageReconciliation{}))
	oldDB, oldLogs, oldClient, oldRedis, oldBatch := model.DB, model.LOG_DB, httpClient, common.RedisEnabled, common.BatchUpdateEnabled
	common.BatchUpdateEnabled = false
	model.DB, model.LOG_DB, httpClient, common.RedisEnabled = db, db, &http.Client{Timeout: time.Second}, false
	t.Cleanup(func() { model.DB, model.LOG_DB, httpClient, common.RedisEnabled = oldDB, oldLogs, oldClient, oldRedis; common.BatchUpdateEnabled = oldBatch })

	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "cch-request", r.URL.Query().Get("request_id"))
		assert.Equal(t, "Bearer original-key", r.Header.Get("Authorization"))
		assert.Equal(t, "1", r.Header.Get(UsageLookupDirectHeader))
		fmt.Fprint(w, `{"success":true,"data":{"prompt_tokens":96,"completion_tokens":16,"cache_read_tokens":896854,"usage_semantic":"anthropic","stream_status":{"status":"ok"}}}`)
	}))
	t.Cleanup(upstream.Close)
	base := upstream.URL
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: 14, Key: "original-key", BaseURL: &base, UsedQuota: 500}).Error)
	entry := model.Log{RequestId: "main-request", UpstreamRequestId: "cch-request", ChannelId: 1, TokenId: 3,
		Type: model.LogTypeConsume, PromptTokens: 500, Other: reconciliationTestJSON(t, map[string]any{
			"usage_semantic": "anthropic", "stream_status": map[string]any{"status": "error", "end_reason": "scanner_error"},
			"admin_info": map[string]any{"local_count_tokens": true, "upstream_key_fingerprint": reconciliationKeyFingerprint("original-key")},
		})}
	require.NoError(t, db.Create(&entry).Error)
	ctx := context.Background()
	_, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 4, true)
	require.ErrorIs(t, err, model.ErrUsageLookupNotFound)
	_, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, false)
	require.ErrorIs(t, err, model.ErrUsageLookupNotFound)
	assert.Zero(t, calls.Load())

	got, err := ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, calls.Load())
	assert.True(t, got.UsageRecoveredFromUpstream)
	assert.Equal(t, 96, got.PromptTokens)
	assert.Equal(t, 896854, got.CacheReadTokens)
	assert.Equal(t, "scanner_error", got.StreamStatus.EndReason)
	assert.Equal(t, "error", got.StreamStatus.Status)
	var stored model.Log
	require.NoError(t, db.First(&stored, entry.Id).Error)
	assert.Equal(t, entry.Quota, stored.Quota)
	assert.Equal(t, entry.PromptTokens, stored.PromptTokens)
	assert.Equal(t, entry.UsageBackfillStatus, stored.UsageBackfillStatus)
	assert.Contains(t, stored.Other, `"usage_lookup_recovery"`)
	assert.Contains(t, stored.Other, `"upstream_request_id":"cch-request"`)
	assert.Contains(t, stored.Other, `"cache_read_tokens":896854`)
	assert.Contains(t, stored.Other, `"stream_status":{"status":"ok"}`)

	unavailable := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(unavailable.Close)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 1).Update("base_url", unavailable.URL).Error)
	_, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, true)
	require.ErrorIs(t, err, model.ErrUsageLookupNotFound)
	require.NoError(t, db.Model(&entry).Update("other", `{"usage_semantic":"anthropic","stream_status":{"status":"error"}}`).Error)
	got, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, true)
	require.NoError(t, err)
	assert.False(t, got.UsageRecoveredFromUpstream)
	assert.Equal(t, 500, got.PromptTokens)
	assert.Equal(t, "error", got.StreamStatus.Status)

	require.NoError(t, db.Create(&model.User{Id: 7, Username: "billed", Quota: 200000, UsedQuota: 500, RequestCount: 1}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 3, UserId: 7, Key: "local", RemainQuota: 200000, UsedQuota: 500}).Error)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 1).Update("base_url", base).Error)
	eligible := reconciliationTestJSON(t, map[string]any{
		"usage_semantic": "anthropic", "stream_status": map[string]any{"status": "error", "end_reason": "scanner_error"},
		"admin_info": map[string]any{
			"billing_settlement_status": "settled", "token_dept_id": 0, "local_count_tokens": true,
			"reconciliation_pricing": types.PriceData{ModelPrice: -1, ModelRatio: 1, CompletionRatio: 1, CacheRatio: 0.1,
				GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
		},
	})
	require.NoError(t, db.Model(&entry).Updates(map[string]any{
		"user_id": 7, "quota": 500, "other": eligible, "usage_backfill_status": "failed",
	}).Error)
	for range 2 {
		got, err = ResolveConsumeUsageLookup(ctx, entry.RequestId, 3, true)
		require.NoError(t, err)
		assert.True(t, got.UsageRecoveredFromUpstream)
		require.EqualValues(t, 2, calls.Load(), "after settlement the stored usage serves repeated lookups")
	}
	require.NoError(t, db.First(&stored, entry.Id).Error)
	assert.Equal(t, 89797, stored.Quota)
	assert.Equal(t, 96, stored.PromptTokens)
	assert.Equal(t, 16, stored.CompletionTokens)
	assert.Equal(t, "success", stored.UsageBackfillStatus)
	assert.Contains(t, stored.Other, `"usage_lookup_recovery"`)
	assert.Contains(t, stored.Other, `"status":"error"`)
	receipt, err := model.GetUsageReconciliation(entry.RequestId)
	require.NoError(t, err)
	assert.Equal(t, 89297, receipt.Delta)
	var user model.User
	require.NoError(t, db.First(&user, 7).Error)
	assert.Equal(t, 110703, user.Quota)
	assert.Equal(t, 89797, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)
}
