package service

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"time"
)

func reconciliationTestJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := common.Marshal(value)
	require.NoError(t, err)
	return string(data)
}

func reconciliationProductionPricing() types.PriceData {
	return types.PriceData{ModelPrice: -1, ModelRatio: 4, CompletionRatio: 5, CacheRatio: 0.025,
		CacheCreationRatio: 1.25, CacheCreation5mRatio: 1.25, CacheCreation1hRatio: 2,
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 0.88}}
}

func TestRepriceReconciledUsageUsesHistoricalPrices(t *testing.T) {
	price := reconciliationProductionPricing()
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(reconciliationTestJSON(t, map[string]any{
		"usage_semantic": "anthropic", "admin_info": map[string]any{"reconciliation_pricing": price},
	}), &other))
	log := &model.Log{PromptTokens: 2035250, Quota: 7164080, ModelName: "claude-fable-5-2"}
	usage := &dto.Usage{PromptTokens: 47, CompletionTokens: 4, UsageSemantic: "anthropic", ClaudeCacheCreation5mTokens: 193874}
	usage.PromptTokensDetails.CachedTokens, usage.PromptTokensDetails.CachedCreationTokens = 34056, 193874
	quota, err := repriceReconciledUsage(log, other, usage)
	require.NoError(t, err)
	assert.Equal(t, 856278, quota)
	log.Quota += 1000
	quota, err = repriceReconciledUsage(log, other, usage)
	require.NoError(t, err)
	assert.Equal(t, 857278, quota, "fixed tool surcharges must be preserved, not charged twice")
	delete(other["admin_info"].(map[string]any), "reconciliation_pricing")
	other["model_ratio"], other["group_ratio"], other["completion_ratio"], other["model_price"] = float64(4), 0.88, float64(5), float64(-1)
	other["cache_ratio"], other["cache_creation_ratio"] = 0.025, 1.25
	_, err = repriceReconciledUsage(log, other, usage)
	require.ErrorContains(t, err, "cache_creation_ratio_5m")
}

func TestRepriceReconciledUsageExpressionAndUnsafeReplay(t *testing.T) {
	price := types.PriceData{ModelPrice: -1, ModelRatio: 1, CompletionRatio: 1, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	var other map[string]any
	expr := `p * 2 + c * 10 + cr * 0.2 + cc * 2.5`
	require.NoError(t, common.UnmarshalJsonStr(reconciliationTestJSON(t, map[string]any{
		"billing_mode": "tiered_expr", "expr_b64": base64.StdEncoding.EncodeToString([]byte(expr)), "usage_semantic": "anthropic",
		"admin_info": map[string]any{"reconciliation_pricing": price, "reconciliation_quota_per_unit": 500000},
	}), &other))
	log := &model.Log{PromptTokens: 1000, Quota: 1000}
	usage := &dto.Usage{PromptTokens: 10, CompletionTokens: 2, UsageSemantic: "anthropic", ClaudeCacheCreation5mTokens: 100}
	usage.PromptTokensDetails.CachedTokens, usage.PromptTokensDetails.CachedCreationTokens = 900, 100
	quota, err := repriceReconciledUsage(log, other, usage)
	require.NoError(t, err)
	assert.Equal(t, 235, quota)
	other["expr_b64"] = base64.StdEncoding.EncodeToString([]byte(`param("service_tier") == "fast" ? p * 4 : p * 2`))
	_, err = repriceReconciledUsage(log, other, usage)
	require.ErrorContains(t, err, "request-dependent")
	other["image"] = true
	_, err = repriceReconciledUsage(log, other, usage)
	require.ErrorContains(t, err, "multimodal")
}

func TestReconcileLogUsageRecoveryFailureAndRetry(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.UsageReconciliation{}, &model.User{}, &model.Token{}, &model.Channel{}))
	oldDB, oldLogs, oldClient, oldWaits, oldRedis := model.DB, model.LOG_DB, httpClient, upstreamUsageBackfillWaits, common.RedisEnabled
	model.DB, model.LOG_DB, httpClient, upstreamUsageBackfillWaits, common.RedisEnabled = db, db, &http.Client{Timeout: time.Second}, []time.Duration{0, 0, 0}, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB, httpClient, upstreamUsageBackfillWaits, common.RedisEnabled = oldDB, oldLogs, oldClient, oldWaits, oldRedis
	})
	available, abnormal, recovered, calls := false, false, false, 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		assert.Equal(t, "upstream-original", r.URL.Query().Get("request_id"))
		assert.Equal(t, "Bearer original-key", r.Header.Get("Authorization"))
		if !available {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if abnormal && !recovered {
			_, _ = fmt.Fprint(w, `{"success":true,"data":{"prompt_tokens":47,"stream_status":{"status":"error","end_reason":"client_gone"}}}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"success":true,"data":{"prompt_tokens":47,"completion_tokens":4,"cache_read_tokens":34056,"cache_creation_tokens":193874,"cache_creation_tokens_5m":193874,"usage_semantic":"anthropic","usage_recovered_from_upstream":true,"stream_status":{"status":"error","end_reason":"client_gone"}}}`)
	}))
	t.Cleanup(upstream.Close)
	url := upstream.URL
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: 14, Name: "upstream", Key: "original-key", BaseURL: &url, UsedQuota: 7164080}).Error)
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "billed", Quota: 92835920, UsedQuota: 7164080, RequestCount: 1}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 1, UserId: 1, Key: "local-token", RemainQuota: 92835920, UsedQuota: 7164080}).Error)
	other := map[string]any{"usage_semantic": "anthropic", "billing_source": "wallet", "cache_tokens": 0,
		"admin_info": map[string]any{"token_dept_id": 0, "local_count_tokens": true, "reconciliation_pricing": reconciliationProductionPricing(),
			"upstream_key_fingerprint": reconciliationKeyFingerprint("original-key"), "usage_backfill": map[string]any{"status": "failed"}}}
	entry := &model.Log{UserId: 1, TokenId: 1, ChannelId: 1, RequestId: "billed-original", UpstreamRequestId: "upstream-original", Type: model.LogTypeConsume,
		PromptTokens: 2035250, Quota: 7164080, IsStream: true, Other: reconciliationTestJSON(t, other), UsageBackfillStatus: "failed"}
	require.NoError(t, db.Create(entry).Error)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/api/log/usage_backfill/reconcile", nil)
	c.Set("id", 9)
	_, err = ReconcileLogUsage(c, entry.RequestId)
	require.ErrorContains(t, err, "unchanged")
	assert.Equal(t, 1, calls, "manual lookup does not use automatic retry schedule")
	var user model.User
	require.NoError(t, db.First(&user, 1).Error)
	assert.Equal(t, 92835920, user.Quota)
	var failed model.Log
	require.NoError(t, db.First(&failed, entry.Id).Error)
	assert.Equal(t, 2035250, failed.PromptTokens)
	assert.Equal(t, "failed", failed.UsageBackfillStatus)
	assert.Contains(t, failed.Other, "lookup_failed")
	available, abnormal = true, true
	_, err = ReconcileLogUsage(c, entry.RequestId)
	require.ErrorContains(t, err, "upstream stream is abnormal")
	_, err = model.GetUsageReconciliation(entry.RequestId)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	require.NoError(t, db.First(&user, 1).Error)
	assert.Equal(t, 92835920, user.Quota)
	recovered = true
	result, err := ReconcileLogUsage(c, entry.RequestId)
	require.NoError(t, err)
	assert.Equal(t, 6307802, result.RefundQuota)
	assert.Equal(t, 856278, result.Receipt.NewQuota)
	assert.Equal(t, "applied", result.Status)
	assert.False(t, result.AlreadyApplied)
	upstream.Close()
	second, err := ReconcileLogUsage(c, entry.RequestId)
	require.NoError(t, err)
	assert.True(t, second.AlreadyApplied)
	assert.Zero(t, second.RefundQuota)
	assert.Zero(t, second.AdditionalQuota)
	assert.Equal(t, 3, calls, "duplicate does not perform another lookup")
	require.NotNil(t, second.CorrectedTokens)
	assert.Equal(t, 47, second.CorrectedTokens.Input)
	assert.Equal(t, 34056, second.CorrectedTokens.Cache)
	assert.Equal(t, 4, second.CorrectedTokens.Output)
	require.NotNil(t, second.OriginalTokens)
	assert.Equal(t, 2035250, second.OriginalTokens.Input)
	assert.Zero(t, second.OriginalTokens.Output)
	require.NoError(t, db.First(&user, 1).Error)
	assert.Equal(t, 99143722, user.Quota)
	assert.Equal(t, 856278, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)
	var token model.Token
	require.NoError(t, db.First(&token, 1).Error)
	assert.Equal(t, 99143722, token.RemainQuota)
	var corrected model.Log
	require.NoError(t, db.First(&corrected, entry.Id).Error)
	assert.Equal(t, 47, corrected.PromptTokens)
	assert.Equal(t, 4, corrected.CompletionTokens)
	assert.Equal(t, "success", corrected.UsageBackfillStatus)
	assert.Contains(t, corrected.Other, `"cache_tokens":34056`)
	assert.Contains(t, corrected.Other, `"usage_reconciliation"`)
	assert.Contains(t, corrected.Other, `"usage_recovered_from_upstream":true`)
}

func TestAdjustLogUsageAppliesFinalDollarAmount(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.UsageReconciliation{}, &model.User{}, &model.Token{}, &model.Channel{}, &model.TokenDept{}))
	oldDB, oldLogs, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	model.DB, model.LOG_DB, common.RedisEnabled = db, db, false
	t.Cleanup(func() { model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLogs, oldRedis })
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "billed", Quota: 9000, UsedQuota: 1000, RequestCount: 1}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 1, UserId: 1, Key: "token", RemainQuota: 9000, UsedQuota: 1000, DeptId: 1}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 1, Name: "upstream", UsedQuota: 1000}).Error)
	require.NoError(t, db.Create(&model.TokenDept{Id: 1, UserId: 1, Name: "dept", UsedQuota: 1000}).Error)
	admin := map[string]any{"token_dept_id": 1, "billing_settlement_status": "failed"}
	other := map[string]any{"billing_source": "wallet", "cache_tokens": 12, "cache_creation_tokens_5m": 40, "cache_creation_tokens_1h": 10, "admin_info": admin}
	entry := &model.Log{UserId: 1, TokenId: 1, ChannelId: 1, RequestId: "adjust-one", Type: model.LogTypeConsume,
		PromptTokens: 1000, CompletionTokens: 8, Quota: 1000, Other: reconciliationTestJSON(t, other)}
	require.NoError(t, db.Create(entry).Error)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("id", 9)
	cacheCreation, output := 25, 16
	_, err = AdjustLogUsage(c, entry.RequestId, "0.001000", 20, 3, &cacheCreation, &output)
	require.ErrorContains(t, err, "original billing settlement is incomplete")
	_, err = model.GetUsageReconciliation(entry.RequestId)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	var unchanged model.Log
	require.NoError(t, db.First(&unchanged, entry.Id).Error)
	assert.Equal(t, entry.Quota, unchanged.Quota)
	assert.Equal(t, entry.Other, unchanged.Other)

	admin["billing_settlement_status"] = "settled"
	require.NoError(t, db.Model(entry).Update("other", reconciliationTestJSON(t, other)).Error)
	result, err := AdjustLogUsage(c, entry.RequestId, "0.001000", 20, 3, &cacheCreation, &output)
	require.NoError(t, err)
	assert.Equal(t, 500, result.Receipt.NewQuota)
	assert.Equal(t, 500, result.RefundQuota)
	require.NotNil(t, result.OriginalTokens)
	require.NotNil(t, result.CorrectedTokens)
	assert.Equal(t, 50, result.OriginalTokens.CacheCreation)
	assert.Equal(t, 25, result.CorrectedTokens.CacheCreation)
	assert.Equal(t, 8, result.OriginalTokens.Output)
	assert.Equal(t, 16, result.CorrectedTokens.Output)
	var user model.User
	require.NoError(t, db.First(&user, 1).Error)
	assert.Equal(t, 9500, user.Quota)
	assert.Equal(t, 500, user.UsedQuota)
	var dept model.TokenDept
	require.NoError(t, db.First(&dept, 1).Error)
	assert.Equal(t, 500, dept.UsedQuota)
	var stored model.Log
	require.NoError(t, db.First(&stored, entry.Id).Error)
	assert.Equal(t, 20, stored.PromptTokens)
	assert.Equal(t, 16, stored.CompletionTokens)
	assert.Contains(t, stored.Other, `"old_output_tokens":8`)
	assert.Contains(t, stored.Other, `"new_output_tokens":16`)
	assert.Contains(t, stored.Other, `"cache_tokens":3`)
	assert.Contains(t, stored.Other, `"cache_creation_tokens":25`)
	assert.Contains(t, stored.Other, `"cache_write_tokens":25`)
	assert.NotContains(t, stored.Other, `"cache_creation_tokens_5m"`)
	assert.NotContains(t, stored.Other, `"cache_creation_tokens_1h"`)
	second, err := AdjustLogUsage(c, entry.RequestId, "9.000000", 1, 1, nil, new(int))
	require.NoError(t, err)
	assert.True(t, second.AlreadyApplied)
	require.NotNil(t, second.CorrectedTokens)
	assert.Equal(t, 16, second.CorrectedTokens.Output)
	require.NoError(t, db.First(&user, 1).Error)
	assert.Equal(t, 9500, user.Quota)

	legacy := *entry
	legacy.Id, legacy.RequestId, legacy.Quota, legacy.Other = 0, "adjust-legacy", 0, reconciliationTestJSON(t, other)
	require.NoError(t, db.Create(&legacy).Error)
	result, err = AdjustLogUsage(c, legacy.RequestId, "0", 20, 3, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, result.CorrectedTokens)
	assert.Equal(t, 8, result.CorrectedTokens.Output)
	assert.Equal(t, 50, result.CorrectedTokens.CacheCreation)
}

func TestReconciliationChannelKeyIdentity(t *testing.T) {
	channel := &model.Channel{Key: "replacement\noriginal", ChannelInfo: model.ChannelInfo{IsMultiKey: true}}
	key, err := reconciliationChannelKey(channel, map[string]any{"admin_info": map[string]any{"upstream_key_fingerprint": reconciliationKeyFingerprint("original")}})
	require.NoError(t, err)
	assert.Equal(t, "original", key)
	_, err = reconciliationChannelKey(channel, map[string]any{"admin_info": map[string]any{"multi_key_index": float64(0)}})
	require.ErrorContains(t, err, "fingerprint")
}

func TestReconciliationFrozenRatiosAndSurcharge(t *testing.T) {
	price := types.PriceData{ModelPrice: -1, ModelRatio: 1, CompletionRatio: 2, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	other := map[string]any{}
	require.NoError(t, common.UnmarshalJsonStr(reconciliationTestJSON(t, map[string]any{
		"usage_semantic": "openai", "admin_info": map[string]any{
			"reconciliation_pricing": price, "reconciliation_other_ratios": map[string]float64{"factor": 1.5},
			"reconciliation_quota_per_unit": 500000, "reconciliation_tool_surcharge_quota": "0.6",
		},
	}), &other))
	log := &model.Log{PromptTokens: 100, CompletionTokens: 10, Quota: 181}
	recovered := &dto.Usage{PromptTokens: 50, CompletionTokens: 5, UsageSemantic: "openai"}
	got, err := repriceReconciledUsage(log, other, recovered)
	require.NoError(t, err)
	assert.Equal(t, 91, got)
	log.Quota++
	_, err = repriceReconciledUsage(log, other, recovered)
	require.ErrorContains(t, err, "historical bill does not match")
}
