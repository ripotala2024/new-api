package service

import (
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

func multiModelBillingFromLogSnapshot(raw string) *dto.MultiModelBilling {
	var log model.Log
	if common.UnmarshalJsonStr(raw, &log) != nil { return nil }
	var other map[string]any
	if common.UnmarshalJsonStr(log.Other, &other) != nil { return nil }
	b, err := dto.DecodeMultiModelBilling(other)
	if err != nil { return nil }
	return b
}

type storedAdvisorEvidence struct {
	Iterations []dto.ClaudeUsageIteration `json:"iterations"`
	Positions []int `json:"positions"`
	SuccessfulResultCount int `json:"successful_result_count"`
	Terminal bool `json:"terminal"`
	TerminalReported bool `json:"terminal_reported"`
	AdvisorToolSeen bool `json:"advisor_tool_seen"`
	Invalid bool `json:"invalid"`
	Conflict bool `json:"conflict"`
	Prices map[string]ClaudeAdvisorPriceSnapshot `json:"pricing_snapshots"`
	ReservedQuota int `json:"reserved_quota"`
	AuthorizedCalls int64 `json:"authorized_calls"`
	MaxInputTokens int64 `json:"max_input_tokens"`
	MaxOutputTokens int64 `json:"max_output_tokens"`
	RequestedModel string `json:"requested_model"`
	AdvisorWireModel string `json:"advisor_wire_model"`
	ExecutorWireModel string `json:"executor_wire_model"`
}

// validateStoredMultiModelBill prevents a malformed/partially projected
// log from becoming the basis for a new financial correction.
func validateStoredMultiModelBill(log *model.Log, b *dto.MultiModelBilling) error {
	if b == nil || b.Version != dto.MultiModelBillingVersion || b.SettlementStatus != "settled" ||
		b.ExecutorQuota < 0 || b.AdvisorQuota < 0 || b.OtherQuota < 0 || b.TotalQuota != log.Quota ||
		b.AdvisorCalls < 0 || b.AdvisorCalls > 128 || len(b.Items) > 130 {
		return errors.New("multi-model log is not eligible for reconciliation")
	}
	total := decimal.NewFromInt(int64(b.ExecutorQuota)).Add(decimal.NewFromInt(int64(b.AdvisorQuota))).
		Add(decimal.NewFromInt(int64(b.OtherQuota))).Add(decimal.NewFromInt(int64(b.RoundingAdjustmentQuota)))
	if !total.Equal(decimal.NewFromInt(int64(log.Quota))) {
		return errors.New("multi-model log amount does not reconcile")
	}
	advisorCount, executorCount, otherCount := 0, 0, 0
	advisorSum := decimal.Zero
	seen := map[string]bool{}
	for _, item := range b.Items {
		if item.ItemID == "" || seen[item.ItemID] {
			return errors.New("invalid multi-model item identity")
		}
		seen[item.ItemID] = true
		if item.Quota != nil && *item.Quota < 0 {
			return errors.New("negative multi-model item amount")
		}
		switch item.Type {
		case "executor":
			executorCount++
			if item.Quota == nil || *item.Quota != b.ExecutorQuota {
				return errors.New("executor amount does not reconcile")
			}
		case "other":
			otherCount++
			if item.Quota == nil || *item.Quota != b.OtherQuota {
				return errors.New("other amount does not reconcile")
			}
		case "advisor":
			advisorCount++
			if item.Quota != nil {
				advisorSum = advisorSum.Add(decimal.NewFromInt(int64(*item.Quota)))
			}
		default:
			return errors.New("unknown multi-model charge type")
		}
	}
	if executorCount != 1 || advisorCount != b.AdvisorCalls || otherCount > 1 ||
		(b.OtherQuota != 0 && otherCount != 1) ||
		!advisorSum.Equal(decimal.NewFromInt(int64(b.AdvisorQuota))) {
		return errors.New("multi-model detail amounts do not reconcile")
	}
	return nil
}

func storedAdvisorPlan(log *model.Log, other map[string]any, b *dto.MultiModelBilling) (*ClaudeAdvisorBillingPlan, dto.ClaudeIterationSnapshot, types.PriceData, error) {
	var evidence storedAdvisorEvidence
	var price types.PriceData
	var observed dto.ClaudeIterationSnapshot
	if err := validateStoredMultiModelBill(log, b); err != nil { return nil, observed, price, err }
	admin, _ := other["admin_info"].(map[string]any)
	if admin["billing_settlement_status"] != "settled" || other["is_task"] == true ||
		log.TokenId <= 0 || log.UserId <= 0 || log.UpstreamRequestId == "" {
		return nil, observed, price, errors.New("original settlement or upstream identity is incomplete")
	}
	// The old scalar repricer uses the current quota conversion in fixed
	// pricing. Until it can accept an explicit frozen unit, reject a changed
	// unit instead of applying today's monetary conversion to an old bill.
	if !finiteNonnegative(b.QuotaPerUnit) || b.QuotaPerUnit <= 0 || b.QuotaPerUnit != common.QuotaPerUnit {
		return nil, observed, price, errors.New("historical quota conversion cannot be safely replayed")
	}
	if raw, ok := admin["multi_model_billing_evidence"]; !ok {
		return nil, observed, price, errors.New("missing original Advisor price/evidence snapshot")
	} else {
		data, err := common.Marshal(raw)
		if err != nil || common.Unmarshal(data, &evidence) != nil {
			return nil, observed, price, errors.New("invalid original Advisor price/evidence snapshot")
		}
	}
	if len(evidence.Prices) == 0 || len(evidence.Prices) > 33 || len(evidence.Iterations) > 128 ||
		evidence.SuccessfulResultCount < 0 || evidence.SuccessfulResultCount > 128 ||
		(len(evidence.Positions) != 0 && len(evidence.Positions) != len(evidence.Iterations)) ||
		evidence.ReservedQuota < 0 || evidence.RequestedModel == "" || evidence.AdvisorWireModel == "" {
		return nil, observed, price, errors.New("incomplete original Advisor price/evidence snapshot")
	}
	for wire, snap := range evidence.Prices {
		if wire != snap.WireModel || snap.BillingModel != evidence.RequestedModel ||
			snap.QuotaPerUnit != b.QuotaPerUnit {
			return nil, observed, price, errors.New("inconsistent frozen Advisor model identity")
		}
	}
	rawPrice, exists := admin["reconciliation_pricing"]
	if !exists { return nil, observed, price, errors.New("missing executor price snapshot") }
	data, err := common.Marshal(rawPrice)
	if err != nil || common.Unmarshal(data, &price) != nil {
		return nil, observed, price, errors.New("invalid executor price snapshot")
	}
	if price.DynamicPricing != nil || other["billing_mode"] == "tiered_expr" {
		return nil, observed, price, errors.New("executor non-linear price requires per-pass reconciliation")
	}
	// Preserve successful result count, never content/ciphertext.
	observed = dto.ClaudeIterationSnapshot{Items: evidence.Iterations, Positions: evidence.Positions,
		Terminal: evidence.Terminal, TerminalReported: evidence.TerminalReported, AdvisorToolSeen: evidence.AdvisorToolSeen,
		Invalid: evidence.Invalid, Conflict: evidence.Conflict, AdvisorResultIDs: map[string]bool{}}
	for i := 0; i < evidence.SuccessfulResultCount; i++ {
		observed.AdvisorResultIDs[fmt.Sprintf("observed:%d", i)] = true
	}
	for _, it := range observed.Items {
		if it.Type != "message" && it.Type != "advisor_message" {
			return nil, observed, price, errors.New("unsupported historical hosted inference type")
		}
	}
	plan := &ClaudeAdvisorBillingPlan{
		Prices: evidence.Prices, RequestedModel: evidence.RequestedModel, AdvisorWireModel: evidence.AdvisorWireModel,
		ExecutorWireModel: evidence.ExecutorWireModel, ReservedQuota: evidence.ReservedQuota,
		AuthorizedCalls: evidence.AuthorizedCalls, MaxInputTokens: evidence.MaxInputTokens, MaxOutputTokens: evidence.MaxOutputTokens,
		ChannelID: log.ChannelId, Group: log.Group, GroupRatio: price.GroupRatioInfo.GroupRatio,
	}
	return plan, observed, price, nil
}

// buildReconciledMultiModelLog reconstructs the entire charge before any
// durable receipt is written. The old scalar helper runs on an executor-only
// copy of the original log, with the previously settled tool fee preserved.
// It never sees the old Advisor amount as a scalar surcharge.
func buildReconciledMultiModelLog(c *gin.Context, log *model.Log, other map[string]any, b *dto.MultiModelBilling, info *relaycommon.RelayInfo, usage *dto.Usage, backfill map[string]any, operatorID int) (*model.Log, error) {
	if err := validateStoredMultiModelBill(log, b); err != nil { return nil, err }
	if usage == nil || usage.UsageSemantic != "anthropic" || advisorUsageNeedsBackfill(CurrentClaudeAdvisorPlan(c), info.ClaudeIterations) ||
		CurrentClaudeAdvisorPlan(c) == nil {
		return nil, errors.New("complete recovered multi-model usage is required")
	}
	// Deep-copy the JSON metadata; a rejected correction must not mutate
	// the original evidence which is stored in the receipt.
	raw, err := common.Marshal(other)
	if err != nil { return nil, err }
	var correctedOther map[string]any
	if err := common.Unmarshal(raw, &correctedOther); err != nil { return nil, err }
	delete(correctedOther, dto.MultiModelBillingKey)
	scalar := *log
	scalar.Quota = b.ExecutorQuota + b.OtherQuota
	corrected, err := buildReconciledUsageLog(&scalar, correctedOther, usage, backfill, false, operatorID)
	if err != nil { return nil, err }
	if corrected.Quota < b.OtherQuota {
		return nil, errors.New("recovered executor amount cannot preserve original tool charges")
	}
	priceContext, _ := gin.CreateTestContext(nil)
	summary := calculateTextQuotaSummary(priceContext, info, usage)
	// The scalar helper has already preserved the authoritative tool
	// charge, including original rounding. Do not read current tool prices.
	summary.Quota = corrected.Quota
	summary.ToolCallSurchargeQuota = decimal.Zero
	newBill := buildClaudeMultiModelBilling(c, info, summary, nil, false)
	if newBill == nil || newBill.Status != dto.MultiModelComplete {
		return nil, errors.New("recovered Advisor bill is still incomplete or outside verified pricing budget")
	}
	newBill.OtherQuota = b.OtherQuota
	newBill.ExecutorQuota -= b.OtherQuota
	if len(newBill.Items) == 0 || newBill.Items[0].Type != "executor" {
		return nil, errors.New("missing recovered executor charge")
	}
	newBill.Items[0].Quota = quotaPtr(newBill.ExecutorQuota)
	if b.OtherQuota != 0 {
		newBill.Items = append(newBill.Items, dto.MultiModelBillingItem{
			Type: "other", ItemID: "other", Quota: quotaPtr(b.OtherQuota), PricingStatus: "priced",
		})
	}
	// The corrected projection will only be installed by the existing
	// transactional receipt after financial application succeeds.
	c.Set("billing_settlement_status", "settled")
	attachClaudeMultiModelBilling(c, info, correctedOther, newBill)
	corrected.Quota = newBill.TotalQuota
	if err := validateStoredMultiModelBill(corrected, newBill); err != nil { return nil, err }
	admin, _ := correctedOther["admin_info"].(map[string]any)
	admin["usage_reconciliation"] = map[string]any{
		"status": "applied", "operator_id": operatorID, "applied_at": time.Now().Unix(),
		"original": map[string]any{"quota": log.Quota, "prompt_tokens": log.PromptTokens,
			"completion_tokens": log.CompletionTokens, "advisor_quota": b.AdvisorQuota},
		"new_quota": corrected.Quota, "delta": corrected.Quota - log.Quota,
		"multi_model": true,
	}
	if correctedOther["billing_source"] == "subscription" {
		correctedOther["subscription_consumed"] = corrected.Quota
		correctedOther["subscription_post_delta"] = corrected.Quota - reconciliationInt(correctedOther, "subscription_pre_consumed")
	}
	encoded, err := common.Marshal(correctedOther)
	if err != nil { return nil, err }
	corrected.Other = string(encoded)
	return corrected, nil
}

// reconcileClaudeMultiModelLog is an administrator-initiated correction
// of an already settled v1 log. The original receipt mechanism owns
// transactionality and idempotence; this function never directly changes
// balances. Historic logs without v1 evidence are not swept or repriced.
func reconcileClaudeMultiModelLog(c *gin.Context, log *model.Log, other map[string]any) (*UsageReconciliationResult, error) {
	b, err := dto.DecodeMultiModelBilling(other)
	if err != nil { return nil, err }
	plan, observed, price, err := storedAdvisorPlan(log, other, b)
	if err != nil { return nil, err }
	channel, err := model.GetChannelById(log.ChannelId, true)
	if err != nil { return nil, err }
	key, err := reconciliationChannelKey(channel, other)
	if err != nil { return nil, err }
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id, ChannelType: channel.Type,
			ChannelBaseUrl: channel.GetBaseURL(), ApiKey: key, ChannelSetting: channel.GetSetting()},
		OriginModelName: log.ModelName, PriceData: price, ClaudeIterations: observed,
	}
	setClaudeAdvisorPlan(c, plan)
	c.Set(common.UpstreamRequestIdKey, log.UpstreamRequestId)
	c.Set("manual_usage_backfill", true)
	usage := &dto.Usage{}
	if !TryBackfillUsageFromUpstream(c, info, usage) {
		recordUsageReconciliationFailure(c, log, "multi_model_lookup_failed")
		return nil, errors.New("complete upstream multi-model usage unavailable; amount unchanged")
	}
	backfillValue, _ := c.Get("usage_backfill")
	backfill, _ := backfillValue.(map[string]any)
	operatorID := c.GetInt("id")
	corrected, err := buildReconciledMultiModelLog(c, log, other, b, info, usage, backfill, operatorID)
	if err != nil {
		recordUsageReconciliationFailure(c, log, "multi_model_pricing_failed")
		return nil, err
	}
	receipt, already, err := model.ApplyUsageReconciliation(log, corrected, operatorID)
	if err != nil {
		recordUsageReconciliationFailure(c, log, "multi_model_settlement_failed")
		return nil, err
	}
	return finishUsageReconciliation(receipt, already), nil
}
