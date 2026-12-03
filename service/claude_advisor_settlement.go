package service

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

const claudeAdvisorPlanKey = "claude_advisor_billing_plan"

// ClaudeAdvisorBillingPlan is request-scoped and must be created before any
// upstream dispatch. It is not reconstructed from an upstream response.
// The runtime admission layer will populate the plan after verifying the
// channel capability, access rules and reservation budget.
type ClaudeAdvisorBillingPlan struct {
	Prices map[string]ClaudeAdvisorPriceSnapshot
	RequestedModel string
	ReservedQuota int
	ChannelID int
	Group string
	AuthorizedCalls int64
	MaxInputTokens int64
	MaxOutputTokens int64
	UsageRecovered bool
	ExecutorWireModel string
	AdvisorWireModel string
	CapabilityFingerprint string
	TotalReservation int
	GroupRatio float64
}

func CurrentClaudeAdvisorPlan(c *gin.Context) *ClaudeAdvisorBillingPlan {
	value, _ := c.Get(claudeAdvisorPlanKey)
	plan, _ := value.(*ClaudeAdvisorBillingPlan)
	return plan
}

func setClaudeAdvisorPlan(c *gin.Context, plan *ClaudeAdvisorBillingPlan) {
	c.Set(claudeAdvisorPlanKey, plan)
}

func int64Ptr(v int64) *int64 { return &v }
func quotaPtr(v int) *int { return &v }

func publicModelPricing(p types.PriceData) *dto.MultiModelPublicPricing {
	return &dto.MultiModelPublicPricing{
		ModelRatio: p.ModelRatio, CompletionRatio: p.CompletionRatio,
		CacheRatio: p.CacheRatio, CacheCreationRatio: p.CacheCreationRatio,
		CacheCreation5mRatio: p.CacheCreation5mRatio, CacheCreation1hRatio: p.CacheCreation1hRatio,
		ModelPrice: p.ModelPrice, GroupRatio: p.GroupRatioInfo.GroupRatio,
		OtherRatios: p.OtherRatios,
	}
}

func markAdvisorIncomplete(b *dto.MultiModelBilling, status, reason string) {
	// Invalid evidence wins over partial and pending. Keep reason codes
	// deterministic and avoid emitting private upstream identifiers.
	switch {
	case status == dto.MultiModelInvalid:
		b.Status = status
	case b.Status != dto.MultiModelInvalid && status == dto.MultiModelPending:
		b.Status = status
	case b.Status == dto.MultiModelComplete:
		b.Status = status
	}
	for _, old := range b.ReasonCodes {
		if old == reason { return }
	}
	b.ReasonCodes = append(b.ReasonCodes, reason)
}

func hasAdvisorEvidence(s dto.ClaudeIterationSnapshot) bool {
	if s.AdvisorToolSeen { return true }
	for _, it := range s.Items {
		if it.Type == "advisor_message" { return true }
	}
	return false
}

// buildClaudeMultiModelBilling runs after the existing executor price has
// been finalized. It adds only independently priced advisor_message rows,
// never the message rows already represented by the top-level usage.
func buildClaudeMultiModelBilling(c *gin.Context, info *relaycommon.RelayInfo, summary textQuotaSummary, executorTier *TieredResultWrapper, tieredApplied bool) *dto.MultiModelBilling {
	plan := CurrentClaudeAdvisorPlan(c)
	evidence := info.ClaudeIterations
	if plan == nil && !hasAdvisorEvidence(evidence) {
		return nil
	}

	b := &dto.MultiModelBilling{
		Version: dto.MultiModelBillingVersion, Status: dto.MultiModelComplete,
		SettlementStatus: "pending", TotalQuota: summary.Quota, QuotaPerUnit: common.QuotaPerUnit,
	}
	// The legacy summary is authoritative for the executor + existing tools.
	// Attribute its existing surcharge to a separate bucket without
	// recomputing or changing that subtotal. For unusual legacy pricing
	// combinations whose tool amount cannot be separated, keep the whole
	// amount on executor and mark the evidence as pending.
	other := summary.ToolCallSurchargeQuota
	if !tieredApplied {
		for _, r := range info.PriceData.OtherRatios {
			if !finiteNonnegative(r) {
				markAdvisorIncomplete(b, dto.MultiModelInvalid, "invalid_executor_ratio")
				other = decimal.Zero
				break
			}
			other = other.Mul(decimal.NewFromFloat(r))
		}
	}
	otherQuota, err := checkedAdvisorQuota(other)
	if err != nil || otherQuota > summary.Quota || summary.AudioInputPrice > 0 {
		otherQuota = 0
		markAdvisorIncomplete(b, dto.MultiModelPending, "executor_surcharge_unseparated")
	}
	b.OtherQuota = otherQuota
	b.ExecutorQuota = summary.Quota - otherQuota
	main := dto.MultiModelBillingItem{
		Type: "executor", ItemID: "executor", Model: summary.ModelName,
		InputTokens: int64Ptr(int64(summary.PromptTokens)), OutputTokens: int64Ptr(int64(summary.CompletionTokens)),
		CacheReadInputTokens: int64Ptr(int64(summary.CacheTokens)),
		CacheCreationInputTokens: int64Ptr(int64(cacheWriteTokensTotal(summary))),
		CacheCreation5mInputTokens: int64Ptr(int64(summary.CacheCreationTokens5m)),
		CacheCreation1hInputTokens: int64Ptr(int64(summary.CacheCreationTokens1h)),
		Quota: quotaPtr(b.ExecutorQuota), PricingStatus: "priced", BillingMode: "ratio",
		Pricing: publicModelPricing(info.PriceData), DynamicPricing: info.PriceData.DynamicPricing,
		UsageSource: "upstream",
	}
	if preModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); preModel != "" {
		main.Model = normalizeDisplayModel(preModel)
		main.Pricing, main.DynamicPricing = nil, nil
	}
	if common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens) {
		main.UsageSource = "estimated"
		markAdvisorIncomplete(b, dto.MultiModelPending, "executor_usage_estimated")
	} else if common.GetContextKeyBool(c, constant.ContextKeyUsageBackfilledFromUpstream) {
		main.UsageSource = "upstream_backfill"
	}
	if info.PriceData.UsePrice {
		main.BillingMode = "fixed"
	}
	if tieredApplied {
		main.BillingMode = "tiered_expr"
		if executorTier == nil {
			markAdvisorIncomplete(b, dto.MultiModelPending, "executor_expression_fallback")
		} else {
			main.MatchedTier = executorTier.MatchedTier
		}
		if info.TieredBillingSnapshot != nil && main.Pricing != nil {
			main.Pricing.Expression = info.TieredBillingSnapshot.ExprString
		}
	}
	b.Items = append(b.Items, main)
	if otherQuota != 0 {
		b.Items = append(b.Items, dto.MultiModelBillingItem{Type: "other", ItemID: "other", Quota: quotaPtr(otherQuota), PricingStatus: "priced"})
	}

	if plan == nil {
		markAdvisorIncomplete(b, dto.MultiModelPending, "advisor_without_admission")
	}
	if evidence.Invalid || evidence.Conflict {
		markAdvisorIncomplete(b, dto.MultiModelInvalid, "invalid_iteration_evidence")
	}
	if evidence.UnrecognizedType {
		markAdvisorIncomplete(b, dto.MultiModelPending, "unsupported_iteration_type")
	}
	if !evidence.Terminal {
		markAdvisorIncomplete(b, dto.MultiModelPending, "missing_terminal_usage")
	}
	if hasAdvisorEvidence(evidence) && !evidence.TerminalReported {
		markAdvisorIncomplete(b, dto.MultiModelPending, "missing_terminal_iterations")
	}
	if evidence.AdvisorToolSeen {
		// A tool result is not sufficient proof of its token bill; the
		// absence of advisor_message requires reconciliation, not a zero row.
		found := false
		for _, it := range evidence.Items {
			if it.Type == "advisor_message" { found = true; break }
		}
		if !found { markAdvisorIncomplete(b, dto.MultiModelPending, "advisor_usage_missing") }
	}

	var charges []ClaudeAdvisorCharge
	var chargeRows []int
	for i, it := range evidence.Items {
		if it.Type != "advisor_message" { continue }
		b.AdvisorCalls++
		index := evidence.IterationPosition(i)
		item := dto.MultiModelBillingItem{
			Type: "advisor", ItemID: fmt.Sprintf("iteration:%d", index), IterationIndex: &index,
			InputTokens: it.InputTokens, OutputTokens: it.OutputTokens,
			CacheReadInputTokens: it.CacheReadInputTokens, CacheCreationInputTokens: it.CacheCreationInputTokens,
			PricingStatus: "pending", UsageSource: "upstream",
		}
		if plan != nil && plan.UsageRecovered { item.UsageSource = "upstream_backfill" }
		if it.CacheCreation != nil {
			item.CacheCreation5mInputTokens = int64Ptr(int64(it.CacheCreation.Ephemeral5mInputTokens))
			item.CacheCreation1hInputTokens = int64Ptr(int64(it.CacheCreation.Ephemeral1hInputTokens))
		}
		var snap ClaudeAdvisorPriceSnapshot
		var admitted bool
		if plan != nil { snap, admitted = plan.Prices[it.Model] }
		if !admitted {
			// The wire identity is sensitive; keep it only in admin evidence.
			markAdvisorIncomplete(b, dto.MultiModelPending, "advisor_model_unpriced")
			b.Items = append(b.Items, item)
			continue
		}
		item.Model = snap.BillingModel
		charge, err := PriceClaudeAdvisorIteration(index, it, snap)
		if err != nil {
			markAdvisorIncomplete(b, dto.MultiModelPending, "advisor_pricing_failed")
			b.Items = append(b.Items, item)
			continue
		}
		item.InputTokens, item.OutputTokens = int64Ptr(charge.Tokens.Input), int64Ptr(charge.Tokens.Output)
		item.CacheReadInputTokens, item.CacheCreationInputTokens = int64Ptr(charge.Tokens.CacheRead), int64Ptr(charge.Tokens.CacheWrite)
		item.CacheCreation5mInputTokens, item.CacheCreation1hInputTokens = int64Ptr(charge.Tokens.CacheWrite5m), int64Ptr(charge.Tokens.CacheWrite1h)
		item.BillingMode, item.MatchedTier, item.DynamicPricing = charge.BillingMode, charge.MatchedTier, charge.DynamicPricing
		item.Pricing = publicModelPricing(snap.Price)
		if snap.Tiered != nil { item.Pricing.Expression = snap.Tiered.ExprString }
		if (plan.MaxInputTokens > 0 && charge.Tokens.Input+charge.Tokens.CacheRead+charge.Tokens.CacheWrite > plan.MaxInputTokens) ||
			(plan.MaxOutputTokens > 0 && charge.Tokens.Output > plan.MaxOutputTokens) {
			markAdvisorIncomplete(b, dto.MultiModelPending, "advisor_budget_exceeded")
		}
		charges = append(charges, charge)
		chargeRows = append(chargeRows, len(b.Items))
		b.Items = append(b.Items, item)
	}
	if len(evidence.AdvisorResultIDs) > b.AdvisorCalls {
		markAdvisorIncomplete(b, dto.MultiModelPending, "advisor_result_usage_missing")
	}
	if plan != nil && plan.AuthorizedCalls > 0 && int64(b.AdvisorCalls) > plan.AuthorizedCalls {
		markAdvisorIncomplete(b, dto.MultiModelPending, "advisor_call_limit_exceeded")
	}

	settlement, err := CombineClaudeAdvisorQuota(summary.Quota, charges)
	if err != nil {
		markAdvisorIncomplete(b, dto.MultiModelInvalid, "advisor_quota_overflow")
		return b
	}
	for j, charge := range settlement.Charges {
		b.Items[chargeRows[j]].Quota = quotaPtr(charge.Quota)
		b.Items[chargeRows[j]].PricingStatus = "priced"
	}
	b.AdvisorQuota = settlement.AdvisorQuota
	b.RoundingAdjustmentQuota = settlement.RoundingAdjustmentQuota
	b.TotalQuota = settlement.TotalQuota
	if plan != nil && b.AdvisorQuota+b.RoundingAdjustmentQuota > plan.ReservedQuota {
		markAdvisorIncomplete(b, dto.MultiModelPending, "advisor_reservation_exceeded")
	}
	return b
}

func attachClaudeMultiModelBilling(c *gin.Context, info *relaycommon.RelayInfo, other map[string]any, b *dto.MultiModelBilling) {
	if b == nil { return }
	b.SettlementStatus = c.GetString("billing_settlement_status")
	other[dto.MultiModelBillingKey] = b
	admin, _ := other["admin_info"].(map[string]any)
	if admin == nil {
		admin = map[string]any{}
		other["admin_info"] = admin
	}
	evidence := map[string]any{
		"iterations": info.ClaudeIterations.Items,
		"positions": info.ClaudeIterations.Positions,
		"successful_result_count": len(info.ClaudeIterations.AdvisorResultIDs),
		"terminal": info.ClaudeIterations.Terminal,
		"terminal_reported": info.ClaudeIterations.TerminalReported,
		"advisor_tool_seen": info.ClaudeIterations.AdvisorToolSeen,
		"invalid": info.ClaudeIterations.Invalid,
		"conflict": info.ClaudeIterations.Conflict,
	}
	if plan := CurrentClaudeAdvisorPlan(c); plan != nil {
		evidence["pricing_snapshots"] = plan.Prices
		evidence["reserved_quota"] = plan.ReservedQuota
		evidence["authorized_calls"] = plan.AuthorizedCalls
		evidence["max_input_tokens"] = plan.MaxInputTokens
		evidence["max_output_tokens"] = plan.MaxOutputTokens
		evidence["requested_model"] = plan.RequestedModel
		evidence["advisor_wire_model"] = plan.AdvisorWireModel
		evidence["executor_wire_model"] = plan.ExecutorWireModel
	}
	admin["multi_model_billing_evidence"] = evidence
	if b.Status != dto.MultiModelComplete || b.SettlementStatus != "settled" {
		logger.LogWarn(c, fmt.Sprintf("multi-model billing requires audit: channel=%d usage_status=%s settlement_status=%s reason=%v",
			info.ChannelId, b.Status, b.SettlementStatus, b.ReasonCodes))
	}
}
