package service

import (
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/shopspring/decimal"
)

// ClaudeAdvisorPriceSnapshot is the request-time price rule, not a price tier
// selected from the executor's context. WireModel is private routing metadata.
// The final chosen group and model mapping must be checked before dispatch.
type ClaudeAdvisorPriceSnapshot struct {
	BillingModel string `json:"billing_model"`
	WireModel    string `json:"wire_model"`
	Price        types.PriceData `json:"price"`
	QuotaPerUnit float64 `json:"quota_per_unit"`
	DynamicTiers []ratio_setting.DynamicPricingTier `json:"dynamic_tiers,omitempty"`
	Tiered       *billingexpr.BillingSnapshot `json:"tiered,omitempty"`
}

// FreezeClaudeAdvisorPrice requires an explicit model price. In particular,
// GetModelRatio can report success for a default price in self-use mode, which
// is insufficient for an independently billed server-side model.
func FreezeClaudeAdvisorPrice(billingModel, wireModel string, group types.GroupRatioInfo, unit float64) (ClaudeAdvisorPriceSnapshot, error) {
	snap := ClaudeAdvisorPriceSnapshot{
		BillingModel: billingModel,
		WireModel: wireModel,
		QuotaPerUnit: unit,
		Price: types.PriceData{GroupRatioInfo: group},
	}
	if strings.TrimSpace(billingModel) == "" || strings.TrimSpace(wireModel) == "" ||
		!finiteNonnegative(group.GroupRatio) || !finiteNonnegative(unit) || unit == 0 {
		return ClaudeAdvisorPriceSnapshot{}, fmt.Errorf("invalid Advisor price identity or group")
	}
	if billing_setting.GetBillingMode(billingModel) == billing_setting.BillingModeTieredExpr {
		expr, ok := billing_setting.GetBillingExpr(billingModel)
		if !ok || strings.TrimSpace(expr) == "" {
			return ClaudeAdvisorPriceSnapshot{}, fmt.Errorf("Advisor has no billing expression")
		}
		if _, err := billingexpr.CompileFromCache(expr); err != nil {
			return ClaudeAdvisorPriceSnapshot{}, fmt.Errorf("invalid Advisor billing expression: %w", err)
		}
		// Request- and time-dependent expressions cannot yet be replayed
		// faithfully for the hosted sub-inference. Fail closed instead of
		// inheriting the executor's headers or using today's time on replay.
		vars := billingexpr.UsedVars(expr)
		for _, name := range []string{"header", "param", "u", "hour", "minute", "weekday", "month", "day"} {
			if vars[name] {
				return ClaudeAdvisorPriceSnapshot{}, fmt.Errorf("Advisor billing expression requires unsupported context: %s", name)
			}
		}
		snap.Tiered = &billingexpr.BillingSnapshot{
			BillingMode: billing_setting.BillingModeTieredExpr,
			ModelName: billingModel,
			ExprString: expr,
			ExprHash: billingexpr.ExprHashString(expr),
			ExprVersion: billingexpr.ExprVersion(expr),
			GroupRatio: group.GroupRatio,
			QuotaPerUnit: unit,
		}
		return snap, nil
	}
	if price, ok := ratio_setting.GetModelPrice(billingModel, false); ok {
		if !finiteNonnegative(price) {
			return ClaudeAdvisorPriceSnapshot{}, fmt.Errorf("invalid Advisor fixed price")
		}
		snap.Price.ModelPrice = price
		snap.Price.UsePrice = true
		return snap, nil
	}
	matchName := ratio_setting.FormatMatchingModelName(billingModel)
	ratio, ok := ratio_setting.GetModelRatioCopy()[matchName]
	if !ok {
		return ClaudeAdvisorPriceSnapshot{}, fmt.Errorf("Advisor model has no configured price")
	}
	snap.Price.ModelRatio = ratio
	snap.Price.CompletionRatio = ratio_setting.GetCompletionRatio(billingModel)
	snap.Price.CacheRatio, _ = ratio_setting.GetCacheRatio(billingModel)
	snap.Price.CacheCreationRatio, _ = ratio_setting.GetCreateCacheRatio(billingModel)
	snap.Price.CacheCreation5mRatio = snap.Price.CacheCreationRatio
	snap.Price.CacheCreation1hRatio = snap.Price.CacheCreationRatio * (6.0 / 3.75)
	for _, v := range []float64{snap.Price.ModelRatio, snap.Price.CompletionRatio, snap.Price.CacheRatio,
		snap.Price.CacheCreationRatio, snap.Price.CacheCreation5mRatio, snap.Price.CacheCreation1hRatio} {
		if !finiteNonnegative(v) {
			return ClaudeAdvisorPriceSnapshot{}, fmt.Errorf("invalid Advisor token price")
		}
	}
	if rule, exists := ratio_setting.GetDynamicPricingCopy()[matchName]; exists {
		snap.DynamicTiers = append([]ratio_setting.DynamicPricingTier(nil), rule.Tiers...)
		for _, tier := range snap.DynamicTiers {
			if !finiteNonnegative(tier.InputRatio) || tier.InputRatio == 0 || !finiteNonnegative(tier.OutputRatio) {
				return ClaudeAdvisorPriceSnapshot{}, fmt.Errorf("invalid Advisor dynamic pricing tier")
			}
		}
	}
	return snap, nil
}

func finiteNonnegative(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

type ClaudeAdvisorTokens struct {
	Input         int64 `json:"input_tokens"`
	Output        int64 `json:"output_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheWrite    int64 `json:"cache_creation_input_tokens"`
	CacheWrite5m  int64 `json:"cache_creation_5m_input_tokens"`
	CacheWrite1h  int64 `json:"cache_creation_1h_input_tokens"`
}

// normalizeAdvisorTokens keeps the cache total and split separate. Missing
// dimensions are not silently treated as a zero-cost Advisor call.
func normalizeAdvisorTokens(it dto.ClaudeUsageIteration) (ClaudeAdvisorTokens, error) {
	var t ClaudeAdvisorTokens
	if it.Type != "advisor_message" || it.InputTokens == nil || it.OutputTokens == nil ||
		it.CacheReadInputTokens == nil || (it.CacheCreationInputTokens == nil && it.CacheCreation == nil) {
		return t, fmt.Errorf("incomplete Advisor token dimensions")
	}
	t.Input, t.Output, t.CacheRead = *it.InputTokens, *it.OutputTokens, *it.CacheReadInputTokens
	if it.CacheCreation != nil {
		t.CacheWrite5m = int64(it.CacheCreation.Ephemeral5mInputTokens)
		t.CacheWrite1h = int64(it.CacheCreation.Ephemeral1hInputTokens)
	}
	if it.CacheCreationInputTokens == nil {
		t.CacheWrite = t.CacheWrite5m + t.CacheWrite1h
	} else {
		t.CacheWrite = *it.CacheCreationInputTokens
	}
	for _, count := range []int64{t.Input, t.Output, t.CacheRead, t.CacheWrite, t.CacheWrite5m, t.CacheWrite1h} {
		if count < 0 || count > 1_000_000_000 {
			return ClaudeAdvisorTokens{}, fmt.Errorf("invalid Advisor token dimensions")
		}
	}
	if t.CacheWrite5m+t.CacheWrite1h > t.CacheWrite {
		return ClaudeAdvisorTokens{}, fmt.Errorf("Advisor cache split exceeds total")
	}
	return t, nil
}

// ClaudeAdvisorCharge is a customer-facing calculation result. It excludes
// the wire model and raw pricing snapshot (which belong in admin evidence).
type ClaudeAdvisorCharge struct {
	IterationIndex int                      `json:"iteration_index"`
	Model          string                   `json:"model"`
	Tokens         ClaudeAdvisorTokens      `json:"tokens"`
	BillingMode    string                   `json:"billing_mode"`
	MatchedTier    string                   `json:"matched_tier,omitempty"`
	DynamicPricing *types.DynamicPricingHit `json:"dynamic_pricing,omitempty"`
	Quota          int                      `json:"quota"`
	UnroundedQuota decimal.Decimal          `json:"-"`
}

// PriceClaudeAdvisorIteration evaluates one known Advisor call. Do not call
// ModelPriceHelper again at settlement: it would read the current price table.
// The only model accepted here is the authorized wire identity.
func PriceClaudeAdvisorIteration(index int, it dto.ClaudeUsageIteration, snap ClaudeAdvisorPriceSnapshot) (ClaudeAdvisorCharge, error) {
	out := ClaudeAdvisorCharge{IterationIndex: index, Model: snap.BillingModel}
	if it.Model == "" || it.Model != snap.WireModel || snap.BillingModel == "" {
		return out, fmt.Errorf("Advisor model is not covered by frozen pricing")
	}
	tokens, err := normalizeAdvisorTokens(it)
	if err != nil {
		return out, err
	}
	out.Tokens = tokens
	p := snap.Price
	if !finiteNonnegative(p.GroupRatioInfo.GroupRatio) || !finiteNonnegative(snap.QuotaPerUnit) || snap.QuotaPerUnit == 0 {
		return out, fmt.Errorf("invalid frozen Advisor price")
	}
	group := decimal.NewFromFloat(p.GroupRatioInfo.GroupRatio)
	totalInput := tokens.Input + tokens.CacheRead + tokens.CacheWrite
	if snap.Tiered != nil {
		s := *snap.Tiered
		if s.ExprHash != billingexpr.ExprHashString(s.ExprString) || s.ModelName != snap.BillingModel ||
			s.TaskUsageBilling || s.GroupRatio != p.GroupRatioInfo.GroupRatio || s.QuotaPerUnit != snap.QuotaPerUnit {
			return out, fmt.Errorf("inconsistent Advisor billing expression snapshot")
		}
		// Use the existing Anthropic normalization contract. Any unclassified
		// cache creation follows its established default 5m expression bucket.
		params := billingexpr.TokenParams{
			P: float64(tokens.Input), C: float64(tokens.Output),
			Len: float64(totalInput), CR: float64(tokens.CacheRead),
			CC: float64(tokens.CacheWrite - tokens.CacheWrite1h),
			CC1h: float64(tokens.CacheWrite1h),
		}
		res, err := billingexpr.ComputeTieredQuota(&s, params)
		if err != nil {
			return out, fmt.Errorf("Advisor expression settlement failed: %w", err)
		}
		if !finiteNonnegative(res.ActualQuotaBeforeGroup) {
			return out, fmt.Errorf("invalid Advisor expression amount")
		}
		out.BillingMode = "tiered_expr"
		out.MatchedTier = res.MatchedTier
		out.UnroundedQuota = decimal.NewFromFloat(res.ActualQuotaBeforeGroup).Mul(group)
	} else if p.UsePrice {
		if !finiteNonnegative(p.ModelPrice) {
			return out, fmt.Errorf("invalid Advisor fixed price")
		}
		out.BillingMode = "fixed"
		// A zero-token report does not establish that a separately billed
		// call occurred. Leave the charge at zero rather than inventing usage.
		if totalInput+tokens.Output > 0 {
			out.UnroundedQuota = decimal.NewFromFloat(p.ModelPrice).
				Mul(decimal.NewFromFloat(snap.QuotaPerUnit)).Mul(group)
		}
	} else {
		out.BillingMode = "ratio"
		for _, v := range []float64{p.ModelRatio, p.CompletionRatio, p.CacheRatio, p.CacheCreationRatio,
			p.CacheCreation5mRatio, p.CacheCreation1hRatio} {
			if !finiteNonnegative(v) {
				return out, fmt.Errorf("invalid frozen Advisor token price")
			}
		}
		inputTier, outputTier := decimal.NewFromInt(1), decimal.NewFromInt(1)
		if len(snap.DynamicTiers) > 0 {
			index := len(snap.DynamicTiers) - 1
			overflow := true
			for i, tier := range snap.DynamicTiers {
				if totalInput >= int64(tier.MinInputTokens) &&
					(tier.MaxInputTokens == -1 || totalInput <= int64(tier.MaxInputTokens)) {
					index, overflow = i, false
					break
				}
			}
			tier := snap.DynamicTiers[index]
			if !finiteNonnegative(tier.InputRatio) || tier.InputRatio == 0 || !finiteNonnegative(tier.OutputRatio) {
				return out, fmt.Errorf("invalid frozen Advisor dynamic tier")
			}
			inputTier, outputTier = decimal.NewFromFloat(tier.InputRatio), decimal.NewFromFloat(tier.OutputRatio)
			out.DynamicPricing = &types.DynamicPricingHit{
				TierIndex: index, LowerBound: tier.MinInputTokens, UpperBound: tier.MaxInputTokens,
				InputRatio: tier.InputRatio, OutputRatio: tier.OutputRatio, Overflow: overflow,
			}
		}
		remaining := tokens.CacheWrite - tokens.CacheWrite5m - tokens.CacheWrite1h
		input := decimal.NewFromInt(tokens.Input).
			Add(decimal.NewFromInt(tokens.CacheRead).Mul(decimal.NewFromFloat(p.CacheRatio))).
			Add(decimal.NewFromInt(tokens.CacheWrite5m).Mul(decimal.NewFromFloat(p.CacheCreation5mRatio))).
			Add(decimal.NewFromInt(tokens.CacheWrite1h).Mul(decimal.NewFromFloat(p.CacheCreation1hRatio))).
			Add(decimal.NewFromInt(remaining).Mul(decimal.NewFromFloat(p.CacheCreationRatio))).
			Mul(inputTier)
		output := decimal.NewFromInt(tokens.Output).Mul(decimal.NewFromFloat(p.CompletionRatio)).Mul(outputTier)
		out.UnroundedQuota = input.Add(output).Mul(decimal.NewFromFloat(p.ModelRatio)).Mul(group)
	}
	if snap.Tiered == nil {
		for _, ratio := range p.OtherRatios {
			if !finiteNonnegative(ratio) {
				return out, fmt.Errorf("invalid Advisor-specific additional ratio")
			}
			out.UnroundedQuota = out.UnroundedQuota.Mul(decimal.NewFromFloat(ratio))
		}
	}
	if _, err := checkedAdvisorQuota(out.UnroundedQuota); err != nil {
		return out, err
	}
	return out, nil
}

func checkedAdvisorQuota(value decimal.Decimal) (int, error) {
	rounded := value.Round(0)
	if value.IsNegative() || rounded.GreaterThan(decimal.NewFromInt(int64(^uint(0)>>1))) {
		return 0, fmt.Errorf("Advisor quota exceeds supported range")
	}
	return int(rounded.IntPart()), nil
}

// ClaudeAdvisorSettlement preserves the legacy executor/tool subtotal while
// rounding the aggregate additional charge once. Individual display rows
// have an explicit rounding adjustment so the integer amounts reconcile.
type ClaudeAdvisorSettlement struct {
	Charges                 []ClaudeAdvisorCharge
	AdvisorQuota            int
	RoundingAdjustmentQuota int
	TotalQuota              int
}

func CombineClaudeAdvisorQuota(executorAndOtherQuota int, charges []ClaudeAdvisorCharge) (ClaudeAdvisorSettlement, error) {
	if executorAndOtherQuota < 0 {
		return ClaudeAdvisorSettlement{}, fmt.Errorf("invalid executor quota")
	}
	result := ClaudeAdvisorSettlement{Charges: append([]ClaudeAdvisorCharge(nil), charges...)}
	additional := decimal.Zero
	individualRounded := decimal.Zero
	for i := range result.Charges {
		charge := &result.Charges[i]
		q, err := checkedAdvisorQuota(charge.UnroundedQuota)
		if err != nil {
			return ClaudeAdvisorSettlement{}, err
		}
		charge.Quota = q
		additional = additional.Add(charge.UnroundedQuota)
		individualRounded = individualRounded.Add(decimal.NewFromInt(int64(q)))
	}
	extra, err := checkedAdvisorQuota(additional)
	if err != nil {
		return ClaudeAdvisorSettlement{}, err
	}
	total, err := checkedAdvisorQuota(decimal.NewFromInt(int64(executorAndOtherQuota)).Add(decimal.NewFromInt(int64(extra))))
	if err != nil {
		return ClaudeAdvisorSettlement{}, err
	}
	detailSum, err := checkedAdvisorQuota(individualRounded)
	if err != nil {
		return ClaudeAdvisorSettlement{}, err
	}
	// The JSON contract records AdvisorQuota as the sum of the individual
	// rows; rounding_adjustment_quota bridges that sum to the charged total.
	result.AdvisorQuota = detailSum
	result.RoundingAdjustmentQuota = extra - detailSum
	result.TotalQuota = total
	return result, nil
}
