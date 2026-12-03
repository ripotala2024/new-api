package service

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type billingTokens struct {
	Input         int `json:"input_tokens"`
	Cache         int `json:"cache_tokens"`
	CacheCreation int `json:"cache_creation_tokens"`
	Output        int `json:"output_tokens"`
}

type UsageReconciliationResult struct {
	OriginalMultiModelBilling *dto.MultiModelBilling `json:"original_multi_model_billing,omitempty"`
	CorrectedMultiModelBilling *dto.MultiModelBilling `json:"corrected_multi_model_billing,omitempty"`
	CorrectedTokens  *billingTokens             `json:"corrected_tokens,omitempty"`
	OriginalTokens   *billingTokens             `json:"original_tokens,omitempty"`
	Receipt          *model.UsageReconciliation `json:"receipt"`
	AlreadyApplied   bool                       `json:"already_applied"`
	Status           string                     `json:"status"`
	RefundQuota      int                        `json:"refund_quota"`
	AdditionalQuota  int                        `json:"additional_quota"`
	FinancialApplied bool                       `json:"financial_applied"`
}

// ReconcileLogUsage recovers upstream usage before touching money. The durable
// receipt makes a client retry safe even if the HTTP response or log projection failed.
func ReconcileLogUsage(c *gin.Context, requestId string) (*UsageReconciliationResult, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil, errors.New("manual reconciliation requires a transactional SQL log database")
	}
	if receipt, err := model.GetUsageReconciliation(requestId); err == nil {
		return finishUsageReconciliation(receipt, true), nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	log, err := model.GetLocalConsumeLogByRequestId(requestId)
	if err != nil {
		return nil, err
	}
	var other map[string]any
	if err := common.UnmarshalJsonStr(log.Other, &other); err != nil {
		return nil, errors.New("consume log metadata is invalid; cannot safely reprice")
	}
	if dto.HasMultiModelBilling(other) {
		return reconcileClaudeMultiModelLog(c, log, other)
	}
	if admin, ok := other["admin_info"].(map[string]any); ok && admin["billing_settlement_status"] == "failed" {
		return nil, errors.New("original billing settlement is incomplete; audit required before reconciliation")
	}
	if other["is_task"] == true {
		return nil, errors.New("task logs do not support token usage reconciliation")
	}
	if log.TokenId <= 0 || log.UpstreamRequestId == "" {
		return nil, errors.New("consume log has no token or upstream request ID")
	}
	channel, err := model.GetChannelById(log.ChannelId, true)
	if err != nil {
		return nil, err
	}
	key, err := reconciliationChannelKey(channel, other)
	if err != nil {
		return nil, err
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelId: channel.Id, ChannelBaseUrl: channel.GetBaseURL(), ApiKey: key, ChannelSetting: channel.GetSetting(),
	}}
	usage := &dto.Usage{}
	if semantic, ok := other["usage_semantic"].(string); ok {
		usage.UsageSemantic = semantic
	}
	c.Set(common.UpstreamRequestIdKey, log.UpstreamRequestId)
	c.Set("manual_usage_backfill", true)
	if !TryBackfillUsageFromUpstream(c, info, usage) {
		recordUsageReconciliationFailure(c, log, "lookup_failed")
		return nil, errors.New("upstream usage lookup failed; quota and token counts unchanged")
	}
	backfillValue, _ := c.Get("usage_backfill")
	backfill, _ := backfillValue.(map[string]any)
	if backfill["upstream_stream_abnormal"] == true && backfill["usage_recovered_from_upstream"] != true {
		return nil, errors.New("upstream stream is abnormal; verify usage and adjust manually")
	}
	operatorID := c.GetInt("id")
	corrected, err := buildReconciledUsageLog(log, other, usage, backfill,
		common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens), operatorID)
	if err != nil {
		recordUsageReconciliationFailure(c, log, "pricing_failed")
		return nil, err
	}
	receipt, already, err := model.ApplyUsageReconciliation(log, corrected, operatorID)
	if err != nil {
		recordUsageReconciliationFailure(c, log, "settlement_failed")
		return nil, err
	}
	return finishUsageReconciliation(receipt, already), nil
}

func buildReconciledUsageLog(log *model.Log, other map[string]any, usage *dto.Usage, backfill map[string]any, localCount bool, operatorID int) (*model.Log, error) {
	newQuota, err := repriceReconciledUsage(log, other, usage)
	if err != nil {
		return nil, err
	}
	admin, _ := other["admin_info"].(map[string]any)
	if admin == nil {
		admin = map[string]any{}
		other["admin_info"] = admin
	}
	before := map[string]any{"quota": log.Quota, "prompt_tokens": log.PromptTokens, "completion_tokens": log.CompletionTokens,
		"cache_tokens": other["cache_tokens"], "cache_creation_tokens": other["cache_creation_tokens"]}
	admin["usage_backfilled_from_upstream"] = true
	admin["local_count_tokens"] = localCount
	admin["usage_backfill"] = backfill
	admin["usage_reconciliation"] = map[string]any{"status": "applied", "operator_id": operatorID, "applied_at": time.Now().Unix(),
		"original": before, "new_quota": newQuota, "delta": newQuota - log.Quota}
	other["upstream_input_usage"] = true
	other["usage_semantic"] = usage.UsageSemantic
	other["claude"] = usage.UsageSemantic == "anthropic"
	other["cache_tokens"] = usage.PromptTokensDetails.CachedTokens
	other["cache_creation_tokens"] = usage.PromptTokensDetails.CachedCreationTokens
	other["cache_creation_tokens_5m"] = usage.ClaudeCacheCreation5mTokens
	other["cache_creation_tokens_1h"] = usage.ClaudeCacheCreation1hTokens
	other["cache_write_tokens"] = max(usage.PromptTokensDetails.CachedCreationTokens, usage.ClaudeCacheCreation5mTokens+usage.ClaudeCacheCreation1hTokens)
	delete(other, "input_tokens_total")
	if usage.InputTokens > 0 {
		other["input_tokens_total"] = usage.InputTokens
	}
	if other["billing_source"] == "subscription" {
		other["subscription_consumed"] = newQuota
		other["subscription_post_delta"] = newQuota - reconciliationInt(other, "subscription_pre_consumed")
		// Account-wide used/remain snapshots would be stale after a historical correction.
		delete(other, "subscription_used")
		delete(other, "subscription_remain")
	}
	data, err := common.Marshal(other)
	if err != nil {
		return nil, err
	}
	corrected := *log
	corrected.Quota, corrected.PromptTokens, corrected.CompletionTokens = newQuota, usage.PromptTokens, usage.CompletionTokens
	corrected.Other, corrected.UsageBackfillStatus = string(data), "success"
	return &corrected, nil
}

func AdjustLogUsage(c *gin.Context, requestId, amountUSD string, inputTokens, cacheTokens int, cacheCreationTokens, outputTokens *int) (*UsageReconciliationResult, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil, errors.New("manual reconciliation requires a transactional SQL log database")
	}
	amount, err := decimal.NewFromString(amountUSD)
	if err != nil || amount.IsNegative() || amount.Exponent() < -6 || strings.ContainsAny(amountUSD, "eE") {
		return nil, errors.New("amount_usd must be a non-negative decimal with at most 6 decimal places")
	}
	if inputTokens < 0 || cacheTokens < 0 || (cacheCreationTokens != nil && *cacheCreationTokens < 0) || (outputTokens != nil && *outputTokens < 0) {
		return nil, errors.New("token counts must be non-negative")
	}
	quota := amount.Mul(decimal.NewFromFloat(common.QuotaPerUnit)).Round(0)
	if !quota.Equal(quota.Truncate(0)) || quota.GreaterThan(decimal.NewFromInt(math.MaxInt)) {
		return nil, errors.New("adjusted quota is out of range")
	}
	newQuota := int(quota.IntPart())
	if receipt, err := model.GetUsageReconciliation(requestId); err == nil {
		return finishUsageReconciliation(receipt, true), nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	log, err := model.GetLocalConsumeLogByRequestId(requestId)
	if err != nil {
		return nil, err
	}
	if log.TokenId <= 0 || log.UserId <= 0 {
		return nil, errors.New("consume log has no user or token")
	}
	var other map[string]any
	if err := common.UnmarshalJsonStr(log.Other, &other); err != nil {
		return nil, errors.New("consume log metadata is invalid; cannot safely adjust")
	}
	if dto.HasMultiModelBilling(other) {
		return nil, errors.New("multi_model_reconciliation_required: single-model adjustment is unsafe for this log")
	}
	if other["is_task"] == true {
		return nil, errors.New("task logs do not support usage adjustment")
	}
	admin, _ := other["admin_info"].(map[string]any)
	if admin["billing_settlement_status"] == "failed" {
		return nil, errors.New("original billing settlement is incomplete; audit required before adjustment")
	}
	if admin == nil {
		admin = map[string]any{}
		other["admin_info"] = admin
	}
	oldCache := intFromAnyMap(other, "cache_tokens")
	other["cache_tokens"] = cacheTokens
	adjustmentAudit := map[string]any{
		"operator_id": c.GetInt("id"), "applied_at": time.Now().Unix(), "amount_usd": amountUSD,
		"quota_per_unit": common.QuotaPerUnit, "old_quota": log.Quota, "new_quota": newQuota,
		"old_input_tokens": log.PromptTokens, "new_input_tokens": inputTokens,
		"old_cache_tokens": oldCache, "new_cache_tokens": cacheTokens,
	}
	if cacheCreationTokens != nil {
		oldCacheCreation := extractCacheCreationFromMap(other)
		newCacheCreation := *cacheCreationTokens
		other["cache_creation_tokens"] = newCacheCreation
		if newCacheCreation > 0 {
			other["cache_write_tokens"] = newCacheCreation
		} else {
			delete(other, "cache_write_tokens")
		}
		// Clear split TTL fields so log views and snapshots read the adjusted total.
		delete(other, "cache_creation_tokens_5m")
		delete(other, "cache_creation_tokens_1h")
		adjustmentAudit["old_cache_creation_tokens"] = oldCacheCreation
		adjustmentAudit["new_cache_creation_tokens"] = newCacheCreation
	}
	corrected := *log
	if outputTokens != nil {
		corrected.CompletionTokens = *outputTokens
		adjustmentAudit["old_output_tokens"] = log.CompletionTokens
		adjustmentAudit["new_output_tokens"] = *outputTokens
	}
	admin["usage_adjustment"] = adjustmentAudit
	data, err := common.Marshal(other)
	if err != nil {
		return nil, err
	}
	corrected.Quota, corrected.PromptTokens, corrected.Other = newQuota, inputTokens, string(data)
	receipt, already, err := model.ApplyUsageReconciliation(log, &corrected, c.GetInt("id"))
	if err != nil {
		return nil, err
	}
	return finishUsageReconciliation(receipt, already), nil
}

func recordUsageReconciliationFailure(c *gin.Context, log *model.Log, phase string) {
	// Always start from the original snapshot, not the candidate corrected usage.
	var other map[string]any
	if common.UnmarshalJsonStr(log.Other, &other) != nil {
		return
	}
	admin, _ := other["admin_info"].(map[string]any)
	if admin == nil {
		admin = map[string]any{}
		other["admin_info"] = admin
	}
	result, _ := c.Get("usage_backfill")
	details := map[string]any{"status": "failed", "source": "manual", "reason": phase,
		"operator_id": c.GetInt("id"), "checked_at": time.Now().Unix(), "lookup": result}
	admin["usage_backfill"], admin["manual_usage_backfill"] = details, details
	if raw, err := common.Marshal(other); err == nil {
		_ = model.LOG_DB.Model(&model.Log{}).Where("id = ? AND request_id = ? AND quota = ? AND other = ?", log.Id, log.RequestId, log.Quota, log.Other).
			Updates(map[string]any{"other": string(raw), "usage_backfill_status": "failed"}).Error
	}
}

func finishUsageReconciliation(receipt *model.UsageReconciliation, already bool) *UsageReconciliationResult {
	status := "applied"
	if model.ProjectUsageReconciliation(receipt) != nil {
		status = "applied_log_pending"
	}
	result := &UsageReconciliationResult{Receipt: receipt, AlreadyApplied: already, Status: status, FinancialApplied: true}
	result.OriginalTokens = billingTokensFromSnapshot(receipt.OriginalLog)
	result.CorrectedTokens = billingTokensFromSnapshot(receipt.CorrectedLog)
	result.OriginalMultiModelBilling = multiModelBillingFromLogSnapshot(receipt.OriginalLog)
	result.CorrectedMultiModelBilling = multiModelBillingFromLogSnapshot(receipt.CorrectedLog)
	if !already {
		result.RefundQuota, result.AdditionalQuota = max(0, -receipt.Delta), max(0, receipt.Delta)
	}
	return result
}

func intFromAnyMap(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	}
	return 0
}

func extractCacheCreationFromMap(other map[string]any) int {
	c5 := intFromAnyMap(other, "cache_creation_tokens_5m")
	c1 := intFromAnyMap(other, "cache_creation_tokens_1h")
	if c5 > 0 || c1 > 0 {
		return c5 + c1
	}
	return intFromAnyMap(other, "cache_creation_tokens")
}

func billingTokensFromSnapshot(snapshot string) *billingTokens {
	var entry model.Log
	var usage struct {
		Cache           int `json:"cache_tokens"`
		CacheCreation   int `json:"cache_creation_tokens"`
		CacheCreation5m int `json:"cache_creation_tokens_5m"`
		CacheCreation1h int `json:"cache_creation_tokens_1h"`
	}
	if common.UnmarshalJsonStr(snapshot, &entry) != nil || common.UnmarshalJsonStr(entry.Other, &usage) != nil {
		return nil
	}
	cacheCreation := usage.CacheCreation
	if usage.CacheCreation5m > 0 || usage.CacheCreation1h > 0 {
		cacheCreation = usage.CacheCreation5m + usage.CacheCreation1h
	}
	return &billingTokens{
		Input:         entry.PromptTokens,
		Cache:         usage.Cache,
		CacheCreation: cacheCreation,
		Output:        entry.CompletionTokens,
	}
}

func reconciliationChannelKey(channel *model.Channel, other map[string]any) (string, error) {
	admin, _ := other["admin_info"].(map[string]any)
	fingerprint, _ := admin["upstream_key_fingerprint"].(string)
	if fingerprint != "" {
		keys := []string{channel.Key}
		if channel.ChannelInfo.IsMultiKey {
			keys = channel.GetKeys()
		}
		for _, key := range keys {
			if common.Sha256([]byte(key)) == fingerprint {
				return key, nil
			}
		}
		return "", errors.New("the channel key used by this request is no longer available")
	}
	if !channel.ChannelInfo.IsMultiKey && channel.Key != "" {
		return channel.Key, nil
	}
	// A historical index alone cannot establish identity after keys were reordered.
	return "", errors.New("historical multi-key log has no key fingerprint")
}

func reconciliationInt(values map[string]any, key string) int {
	value, _ := values[key].(float64)
	return int(value)
}

func repriceReconciledUsage(log *model.Log, other map[string]any, recovered *dto.Usage) (int, error) {
	// Also protect internal callers of the old scalar repricing path.
	if dto.HasMultiModelBilling(other) {
		return 0, errors.New("multi_model_reconciliation_required: preserve all model charges")
	}
	// The upstream lookup contract currently supplies text/cache dimensions. Do not
	// silently reprice image/audio requests with missing dimensions.
	for _, key := range []string{"image", "image_output", "audio_input_token_count", "audio", "audio_input_seperate_price"} {
		if value, ok := other[key]; ok && value != false && value != float64(0) {
			return 0, errors.New("multimodal logs need a complete usage snapshot before reconciliation")
		}
	}
	if recovered.PromptTokensDetails.AudioTokens != 0 || recovered.CompletionTokenDetails.ImageTokens != 0 {
		return 0, errors.New("multimodal usage reconciliation requires complete billing dimensions")
	}
	admin, _ := other["admin_info"].(map[string]any)
	var price types.PriceData
	if snapshot, exists := admin["reconciliation_pricing"]; exists {
		data, err := common.Marshal(snapshot)
		if err != nil {
			return 0, err
		}
		if err := common.Unmarshal(data, &price); err != nil {
			return 0, err
		}
	} else {
		// Legacy logs may be replayed only when all prices needed by the new usage
		// are known. Never guess a TTL-specific cache price or use today's settings.
		for _, key := range []string{"model_ratio", "group_ratio", "completion_ratio", "model_price"} {
			if _, ok := other[key].(float64); !ok {
				return 0, fmt.Errorf("missing historical price: %s", key)
			}
		}
		price.ModelRatio = other["model_ratio"].(float64)
		price.GroupRatioInfo.GroupRatio = other["group_ratio"].(float64)
		price.CompletionRatio = other["completion_ratio"].(float64)
		price.ModelPrice = other["model_price"].(float64)
		price.UsePrice = price.ModelPrice >= 0
		price.CacheRatio, _ = other["cache_ratio"].(float64)
		price.CacheCreationRatio, _ = other["cache_creation_ratio"].(float64)
		price.CacheCreation5mRatio, _ = other["cache_creation_ratio_5m"].(float64)
		price.CacheCreation1hRatio, _ = other["cache_creation_ratio_1h"].(float64)
		for key, required := range map[string]bool{
			"cache_ratio":             recovered.PromptTokensDetails.CachedTokens > 0,
			"cache_creation_ratio":    recovered.PromptTokensDetails.CachedCreationTokens > 0,
			"cache_creation_ratio_5m": recovered.ClaudeCacheCreation5mTokens > 0,
			"cache_creation_ratio_1h": recovered.ClaudeCacheCreation1hTokens > 0,
		} {
			if _, exists := other[key]; required && !exists {
				return 0, fmt.Errorf("missing historical price: %s", key)
			}
		}
	}
	for _, value := range []float64{price.ModelRatio, price.GroupRatioInfo.GroupRatio, price.CompletionRatio, price.CacheRatio, price.CacheCreationRatio, price.CacheCreation5mRatio, price.CacheCreation1hRatio} {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return 0, errors.New("invalid historical pricing snapshot")
		}
	}
	original := &dto.Usage{PromptTokens: log.PromptTokens, CompletionTokens: log.CompletionTokens,
		ClaudeCacheCreation5mTokens: reconciliationInt(other, "cache_creation_tokens_5m"), ClaudeCacheCreation1hTokens: reconciliationInt(other, "cache_creation_tokens_1h")}
	original.PromptTokensDetails.CachedTokens = reconciliationInt(other, "cache_tokens")
	original.PromptTokensDetails.CachedCreationTokens = reconciliationInt(other, "cache_creation_tokens")
	original.UsageSemantic, _ = other["usage_semantic"].(string)
	if original.UsageSemantic == "" {
		if other["claude"] == true {
			original.UsageSemantic = "anthropic"
		} else {
			original.UsageSemantic = "openai"
		}
	}
	if recovered.UsageSemantic == "" {
		recovered.UsageSemantic = original.UsageSemantic
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, OriginModelName: log.ModelName, PriceData: price}
	ctx, _ := gin.CreateTestContext(nil)
	oldSummary := calculateTextQuotaSummary(ctx, info, original)
	newSummary := calculateTextQuotaSummary(ctx, info, recovered)
	for _, value := range []decimal.Decimal{oldSummary.CalculatedQuota, newSummary.CalculatedQuota} {
		if value.IsNegative() || value.GreaterThan(decimal.NewFromInt(int64(math.MaxInt))) {
			return 0, errors.New("reconciled quota out of range")
		}
	}
	oldBase, newBase := oldSummary.Quota, newSummary.Quota
	if other["billing_mode"] == "tiered_expr" {
		encoded, _ := other["expr_b64"].(string)
		expr, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(expr) == 0 {
			return 0, errors.New("missing historical billing expression")
		}
		if _, err := billingexpr.CompileFromCache(string(expr)); err != nil {
			return 0, err
		}
		used := billingexpr.UsedVars(string(expr))
		for _, name := range []string{"param", "header", "u", "hour", "minute", "weekday", "month", "day"} {
			if used[name] {
				return 0, errors.New("request-dependent billing expression cannot be replayed without frozen request facts")
			}
		}
		unit, ok := admin["reconciliation_quota_per_unit"].(float64)
		if !ok || unit <= 0 {
			return 0, errors.New("missing historical quota conversion snapshot")
		}
		snapshot := &billingexpr.BillingSnapshot{ExprString: string(expr), ExprHash: billingexpr.ExprHashString(string(expr)),
			GroupRatio: price.GroupRatioInfo.GroupRatio, QuotaPerUnit: unit, ExprVersion: billingexpr.ExprVersion(string(expr))}
		oldResult, err := billingexpr.ComputeTieredQuota(snapshot, BuildTieredTokenParams(original, original.UsageSemantic == "anthropic", used))
		if err != nil {
			return 0, err
		}
		newResult, err := billingexpr.ComputeTieredQuota(snapshot, BuildTieredTokenParams(recovered, recovered.UsageSemantic == "anthropic", used))
		if err != nil {
			return 0, err
		}
		oldBase, newBase = oldResult.ActualQuotaAfterGroup, newResult.ActualQuotaAfterGroup
	}
	// Preserve the previously settled non-token surcharge; do not charge tools again.
	if oldBase < 0 || newBase < 0 || oldBase > log.Quota {
		return 0, errors.New("historical bill does not match the pricing snapshot")
	}
	if newBase > math.MaxInt-(log.Quota-oldBase) {
		return 0, errors.New("reconciled quota out of range")
	}
	return log.Quota - oldBase + newBase, nil
}
