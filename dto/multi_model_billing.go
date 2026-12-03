package dto

import "github.com/QuantumNous/new-api/types"

const MultiModelBillingVersion = 1

const (
	MultiModelBillingKey = "multi_model_billing"
	MultiModelComplete = "complete"
	MultiModelPartial = "partial"
	MultiModelPending = "pending_reconciliation"
	MultiModelInvalid = "invalid"
)

// MultiModelBilling is the public consumption-log contract. Quota is an
// integer in the same units as logs.quota, never an upstream invoice amount.
// An unknown usage or price is represented by an omitted field, not zero.
type MultiModelBilling struct {
	Version int `json:"version"`
	Status string `json:"status"`
	SettlementStatus string `json:"settlement_status"`
	AdvisorCalls int `json:"advisor_calls"`
	ExecutorQuota int `json:"executor_quota"`
	AdvisorQuota int `json:"advisor_quota"`
	OtherQuota int `json:"other_quota"`
	RoundingAdjustmentQuota int `json:"rounding_adjustment_quota"`
	TotalQuota int `json:"total_quota"`
	QuotaPerUnit float64 `json:"quota_per_unit"`
	Items []MultiModelBillingItem `json:"items"`
	ReasonCodes []string `json:"reason_codes,omitempty"`
}

// MultiModelBillingItem.Model is the customer's authorized billing model,
// never the provider's private mapped model identifier.
type MultiModelBillingItem struct {
	Type string `json:"type"`
	ItemID string `json:"item_id"`
	IterationIndex *int `json:"iteration_index,omitempty"`
	Model string `json:"model,omitempty"`
	InputTokens *int64 `json:"input_tokens,omitempty"`
	OutputTokens *int64 `json:"output_tokens,omitempty"`
	CacheReadInputTokens *int64 `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens,omitempty"`
	CacheCreation5mInputTokens *int64 `json:"cache_creation_5m_input_tokens,omitempty"`
	CacheCreation1hInputTokens *int64 `json:"cache_creation_1h_input_tokens,omitempty"`
	Quota *int `json:"quota,omitempty"`
	BillingMode string `json:"billing_mode,omitempty"`
	MatchedTier string `json:"matched_tier,omitempty"`
	DynamicPricing *types.DynamicPricingHit `json:"dynamic_pricing,omitempty"`
	Pricing *MultiModelPublicPricing `json:"pricing,omitempty"`
	UsageSource string `json:"usage_source,omitempty"`
	PricingStatus string `json:"pricing_status"`
}

// MultiModelPublicPricing exposes only customer-facing pricing factors
// needed to explain the charge. No upstream key, provider or raw request
// context is stored here. The private immutable snapshot is kept separately.
type MultiModelPublicPricing struct {
	ModelRatio float64 `json:"model_ratio"`
	CompletionRatio float64 `json:"completion_ratio"`
	CacheRatio float64 `json:"cache_ratio"`
	CacheCreationRatio float64 `json:"cache_creation_ratio"`
	CacheCreation5mRatio float64 `json:"cache_creation_ratio_5m"`
	CacheCreation1hRatio float64 `json:"cache_creation_ratio_1h"`
	ModelPrice float64 `json:"model_price"`
	GroupRatio float64 `json:"group_ratio"`
	OtherRatios map[string]float64 `json:"other_ratios,omitempty"`
	Expression string `json:"expression,omitempty"`
}

func HasMultiModelBilling(other map[string]any) bool {
	_, present := other[MultiModelBillingKey]
	return present
}
