package service

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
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
	usage = effectiveBillingUsage(usage)
	replay, err := replayReconciledUsage(log, other, usage)
	if err != nil {
		return nil, err
	}
	newQuota := replay.quota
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
	delete(other, "cache_creation_tokens_12h")
	if replay.tierResult != nil {
		clearReconciliationTierResult(other)
		fields := model.NewLogOther()
		InjectTieredBillingInfo(fields, &relaycommon.RelayInfo{TieredBillingSnapshot: replay.tierSnapshot}, replay.tierResult)
		for key, value := range fields.Snapshot() {
			other[key] = value
		}
	}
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
	if inputTokens < 0 || inputTokens > common.MaxQuota || cacheTokens < 0 || cacheTokens > common.MaxQuota || (cacheCreationTokens != nil && (*cacheCreationTokens < 0 || *cacheCreationTokens > common.MaxQuota)) || (outputTokens != nil && (*outputTokens < 0 || *outputTokens > common.MaxQuota)) {
		return nil, errors.New("token counts must be non-negative")
	}
	quota := amount.Mul(decimal.NewFromFloat(common.QuotaPerUnit)).Round(0)
	if !quota.Equal(quota.Truncate(0)) || quota.GreaterThan(decimal.NewFromInt(common.MaxQuota)) {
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
		delete(other, "cache_creation_tokens_12h")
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
	// A manually entered final amount is not an expression replay. Keep the
	// historical expression in the original receipt, not stale computed inputs.
	clearReconciliationTierResult(other)
	delete(other, "input_tokens_total")
	if other["billing_source"] == "subscription" {
		other["subscription_consumed"] = newQuota
		other["subscription_post_delta"] = newQuota - reconciliationInt(other, "subscription_pre_consumed")
		delete(other, "subscription_used")
		delete(other, "subscription_remain")
	}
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
	if receipt != nil && (receipt.CacheSyncStatus == model.UsageReconciliationCacheSyncPending ||
		receipt.CacheSyncStatus == model.UsageReconciliationCacheSyncFailed) {
		// The financial receipt is committed; only the Redis projection is
		// waiting for retry and must never cause a second money operation.
		status = "applied_cache_pending"
	}
	result := &UsageReconciliationResult{Receipt: receipt, AlreadyApplied: already, Status: status, FinancialApplied: true}
	result.OriginalTokens = billingTokensFromSnapshot(receipt.OriginalLog)
	result.CorrectedTokens = billingTokensFromSnapshot(receipt.CorrectedLog)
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
	return max(intFromAnyMap(other, "cache_creation_tokens"), intFromAnyMap(other, "cache_write_tokens"), c5+c1+intFromAnyMap(other, "cache_creation_tokens_12h"))
}

func billingTokensFromSnapshot(snapshot string) *billingTokens {
	var entry model.Log
	var usage struct {
		Cache           int `json:"cache_tokens"`
		CacheCreation   int `json:"cache_creation_tokens"`
		CacheCreation5m int `json:"cache_creation_tokens_5m"`
		CacheCreation1h int `json:"cache_creation_tokens_1h"`
		CacheCreation12h int `json:"cache_creation_tokens_12h"`
		CacheWrite int `json:"cache_write_tokens"`
	}
	if common.UnmarshalJsonStr(snapshot, &entry) != nil || common.UnmarshalJsonStr(entry.Other, &usage) != nil {
		return nil
	}
	cacheCreation := max(usage.CacheCreation, usage.CacheWrite, usage.CacheCreation5m+usage.CacheCreation1h+usage.CacheCreation12h)
	return &billingTokens{
		Input:         entry.PromptTokens,
		Cache:         usage.Cache,
		CacheCreation: cacheCreation,
		Output:        entry.CompletionTokens,
	}
}

func reconciliationKeyFingerprint(key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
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
			if reconciliationKeyFingerprint(key) == fingerprint {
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

type reconciliationReplay struct {
	quota int
	tierSnapshot *billingexpr.BillingSnapshot
	tierResult *billingexpr.TieredResult
}

func clearReconciliationTierResult(other map[string]any) {
	for _, key := range []string{"billing_tokens", "image_cache_tokens", "matched_tier", "billing_unit", "fixed_price", "request_rules", "image_count"} {
		delete(other, key)
	}
}

func repriceReconciledUsage(log *model.Log, other map[string]any, recovered *dto.Usage) (int, error) {
	result, err := replayReconciledUsage(log, other, effectiveBillingUsage(recovered))
	if err != nil {
		return 0, err
	}
	return result.quota, nil
}

func replayReconciledUsage(log *model.Log, other map[string]any, recovered *dto.Usage) (reconciliationReplay, error) {
	var result reconciliationReplay
	if log == nil || recovered == nil || log.Quota < 0 || log.Quota > common.MaxQuota {
		return result, errors.New("invalid historical usage or quota")
	}
	// Never guess missing modality/TTL dimensions from a legacy lookup.
	for _, key := range []string{"image", "image_output", "audio_input_token_count", "audio", "audio_input_seperate_price", "image_cache_tokens", "cache_creation_tokens_12h"} {
		if value, ok := other[key]; ok && value != false && value != float64(0) && value != nil {
			return result, errors.New("multimodal or extended-cache logs need a complete usage snapshot before reconciliation")
		}
	}
	if recovered.PromptTokensDetails.AudioTokens != 0 || recovered.PromptTokensDetails.ImageTokens != 0 ||
		recovered.CompletionTokenDetails.AudioTokens != 0 || recovered.CompletionTokenDetails.ImageTokens != 0 ||
		recovered.PromptTokensDetails.CacheWrite12hTokens() != 0 {
		return result, errors.New("multimodal usage reconciliation requires complete billing dimensions")
	}
	admin, _ := other["admin_info"].(map[string]any)
	if admin["quota_saturation"] != nil || admin["reconciliation_replay_block"] != nil {
		return result, errors.New("historical billing snapshot requires manual audit")
	}
	var price types.PriceData
	if snapshot, exists := admin["reconciliation_pricing"]; exists {
		data, err := common.Marshal(snapshot)
		if err != nil { return result, err }
		if err := common.Unmarshal(data, &price); err != nil { return result, err }
		// Old PriceData exported OtherRatios; the new version deliberately does not.
		var old struct { OtherRatios map[string]float64 }
		if err := common.Unmarshal(data, &old); err != nil { return result, err }
		ratios := old.OtherRatios
		if saved, ok := admin["reconciliation_other_ratios"]; ok {
			data, err := common.Marshal(saved)
			if err != nil { return result, err }
			if err := common.Unmarshal(data, &ratios); err != nil { return result, err }
		}
		for _, ratio := range ratios {
			if ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
				return result, errors.New("invalid historical additional multiplier")
			}
		}
		price.ReplaceOtherRatios(ratios)
	} else {
		for _, key := range []string{"model_ratio", "group_ratio", "completion_ratio", "model_price"} {
			if _, ok := other[key].(float64); !ok { return result, fmt.Errorf("missing historical price: %s", key) }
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
		for _, field := range []struct { key string; needed bool }{
			{"cache_ratio", recovered.PromptTokensDetails.CachedTokens > 0 || reconciliationInt(other, "cache_tokens") > 0},
			{"cache_creation_ratio", recovered.PromptTokensDetails.CachedCreationTokens > 0 || reconciliationInt(other, "cache_creation_tokens") > 0},
			{"cache_creation_ratio_5m", recovered.ClaudeCacheCreation5mTokens > 0 || reconciliationInt(other, "cache_creation_tokens_5m") > 0},
			{"cache_creation_ratio_1h", recovered.ClaudeCacheCreation1hTokens > 0 || reconciliationInt(other, "cache_creation_tokens_1h") > 0},
		} {
			if _, exists := other[field.key]; field.needed && !exists { return result, fmt.Errorf("missing historical price: %s", field.key) }
		}
	}
	for _, value := range []float64{price.ModelRatio, price.GroupRatioInfo.GroupRatio, price.CompletionRatio, price.CacheRatio, price.CacheCreationRatio, price.CacheCreation5mRatio, price.CacheCreation1hRatio, price.CacheCreation12hRatio, price.ImageRatio, price.AudioRatio, price.AudioCompletionRatio} {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 { return result, errors.New("invalid historical pricing snapshot") }
	}
	if math.IsNaN(price.ModelPrice) || math.IsInf(price.ModelPrice, 0) || (price.UsePrice && price.ModelPrice < 0) {
		return result, errors.New("invalid historical fixed price")
	}
	unit, hasUnit := admin["reconciliation_quota_per_unit"].(float64)
	if !hasUnit {
		// Ratio-based text pricing does not depend on the quota conversion unit.
		// Historical fixed and expression prices must have the frozen unit.
		if price.UsePrice || other["billing_mode"] == "tiered_expr" { return result, errors.New("missing historical quota conversion snapshot") }
		unit = common.QuotaPerUnit
	}
	if unit <= 0 || math.IsNaN(unit) || math.IsInf(unit, 0) { return result, errors.New("invalid historical quota conversion snapshot") }
	original := &dto.Usage{PromptTokens: log.PromptTokens, CompletionTokens: log.CompletionTokens,
		ClaudeCacheCreation5mTokens: reconciliationInt(other, "cache_creation_tokens_5m"), ClaudeCacheCreation1hTokens: reconciliationInt(other, "cache_creation_tokens_1h")}
	original.PromptTokensDetails.CachedTokens = reconciliationInt(other, "cache_tokens")
	original.PromptTokensDetails.CachedCreationTokens = extractCacheCreationFromMap(other)
	original.UsageSemantic, _ = other["usage_semantic"].(string)
	if original.UsageSemantic == "" {
		if other["claude"] == true { original.UsageSemantic = "anthropic" } else { original.UsageSemantic = "openai" }
	}
	if recovered.UsageSemantic == "" { recovered.UsageSemantic = original.UsageSemantic }
	if original.UsageSemantic != recovered.UsageSemantic || (original.UsageSemantic != "anthropic" && original.UsageSemantic != "openai") {
		return result, errors.New("historical and recovered usage semantics differ or are unsupported")
	}
	for _, usage := range []*dto.Usage{original, recovered} {
		for _, count := range []int{usage.PromptTokens, usage.CompletionTokens, usage.PromptTokensDetails.CachedTokens, usage.PromptTokensDetails.CachedCreationTokens, usage.ClaudeCacheCreation5mTokens, usage.ClaudeCacheCreation1hTokens} {
			if count < 0 || count > common.MaxQuota { return result, errors.New("invalid historical or recovered token counts") }
		}
	}
	// New snapshots include the exact decimal surcharge before rounding. Older
	// private-main logs preserve their previously settled non-token residual.
	surcharge := decimal.Zero
	frozenSurcharge, hasSurcharge := admin["reconciliation_tool_surcharge_quota"].(string)
	if hasSurcharge {
		var err error
		surcharge, err = decimal.NewFromString(frozenSurcharge)
		if err != nil || surcharge.IsNegative() || surcharge.GreaterThan(decimal.NewFromInt(common.MaxQuota)) { return result, errors.New("invalid historical tool surcharge") }
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, OriginModelName: log.ModelName, PriceData: price}
	ctx, _ := gin.CreateTestContext(nil)
	oldSummary := calculateTextQuotaSummaryWithReplay(ctx, info, original, unit, &surcharge)
	newSummary := calculateTextQuotaSummaryWithReplay(ctx, info, recovered, unit, &surcharge)
	oldBase, newBase := oldSummary.Quota, newSummary.Quota
	if other["billing_mode"] == "tiered_expr" {
		encoded, _ := other["expr_b64"].(string)
		expr, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(expr) == 0 { return result, errors.New("missing historical billing expression") }
		if _, err := billingexpr.CompileFromCache(string(expr)); err != nil { return result, err }
		used := billingexpr.UsedVars(string(expr))
		for _, name := range []string{"param", "header", "u", "hour", "minute", "weekday", "month", "day", "image_count", "now", "date", "duration"} {
			if used[name] { return result, errors.New("request-dependent billing expression cannot be replayed without frozen request facts") }
		}
		for _, name := range []string{"img", "img_cr", "img_o", "ao", "ai", "cc12h"} {
			if used[name] { return result, errors.New("billing expression requires usage dimensions unavailable in legacy lookup") }
		}
		group := price.GroupRatioInfo.GroupRatio
		if frozenGroup, ok := admin["reconciliation_tier_group_ratio"].(float64); ok { group = frozenGroup }
		if math.IsNaN(group) || math.IsInf(group, 0) || group < 0 { return result, errors.New("invalid historical expression group ratio") }
		snapshot := &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", ExprString: string(expr), ExprHash: billingexpr.ExprHashString(string(expr)), GroupRatio: group, QuotaPerUnit: unit, ExprVersion: billingexpr.ExprVersion(string(expr))}
		info.TieredBillingSnapshot = snapshot
		oldResult, err := billingexpr.ComputeTieredQuota(snapshot, BuildTieredTokenParams(original, original.UsageSemantic == "anthropic", used))
		if err != nil { return result, err }
		newResult, err := billingexpr.ComputeTieredQuota(snapshot, BuildTieredTokenParams(recovered, recovered.UsageSemantic == "anthropic", used))
		if err != nil { return result, err }
		if oldResult.Clamp != nil || newResult.Clamp != nil { return result, errors.New("reconciled quota out of range") }
		oldBase = composeTieredTextQuota(info, oldSummary, oldResult.ActualQuotaAfterGroup, &oldResult)
		newBase = composeTieredTextQuota(info, newSummary, newResult.ActualQuotaAfterGroup, &newResult)
		result.tierSnapshot, result.tierResult = snapshot, &newResult
	}
	if info.QuotaClamp != nil || oldBase < 0 || newBase < 0 || oldBase > log.Quota || (hasSurcharge && oldBase != log.Quota) {
		return result, errors.New("historical bill does not match the pricing snapshot or quota is out of range")
	}
	if newBase > common.MaxQuota-(log.Quota-oldBase) { return result, errors.New("reconciled quota out of range") }
	result.quota = log.Quota-oldBase+newBase
	return result, nil
}
