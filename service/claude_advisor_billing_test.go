package service

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func advisorIterationFixture(model string, input, output, read, write int64) dto.ClaudeUsageIteration {
	return dto.ClaudeUsageIteration{
		Type: "advisor_message", Model: model, InputTokens: &input,
		OutputTokens: &output, CacheReadInputTokens: &read, CacheCreationInputTokens: &write,
	}
}

func advisorPriceFixture() ClaudeAdvisorPriceSnapshot {
	return ClaudeAdvisorPriceSnapshot{
		BillingModel: "opus-alias", WireModel: "claude-opus-5-5", QuotaPerUnit: 500000,
		Price: types.PriceData{ModelRatio: 2.5, CompletionRatio: 5, CacheRatio: 0.1,
			CacheCreationRatio: 1.25, CacheCreation5mRatio: 1.25, CacheCreation1hRatio: 2,
			GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
	}
}

func TestClaudeAdvisorSeparateQuotaAndRounding(t *testing.T) {
	snapshot := advisorPriceFixture()
	var charges []ClaudeAdvisorCharge
	for i, input := range []int64{287, 827, 1367} {
		q, err := PriceClaudeAdvisorIteration(i, advisorIterationFixture(snapshot.WireModel, input, 1600, 0, 0), snapshot)
		require.NoError(t, err)
		charges = append(charges, q)
	}
	got, err := CombineClaudeAdvisorQuota(2854, charges)
	require.NoError(t, err)
	assert.Equal(t, 69057, got.TotalQuota)
	assert.Equal(t, got.TotalQuota, 2854+got.AdvisorQuota+got.RoundingAdjustmentQuota)
	assert.Len(t, got.Charges, 3)
	assert.Equal(t, 0, charges[0].Quota, "caller inputs are not mutated")
}

func TestClaudeAdvisorIndependentPriceModes(t *testing.T) {
	t.Run("fixed executor still pays additional ratio charge", func(t *testing.T) {
		snap := advisorPriceFixture()
		q, err := PriceClaudeAdvisorIteration(1, advisorIterationFixture(snap.WireModel, 100, 20, 0, 0), snap)
		require.NoError(t, err)
		got, err := CombineClaudeAdvisorQuota(5000, []ClaudeAdvisorCharge{q})
		require.NoError(t, err)
		assert.Equal(t, 5500, got.TotalQuota)
	})
	t.Run("free executor", func(t *testing.T) {
		snap := advisorPriceFixture()
		q, err := PriceClaudeAdvisorIteration(1, advisorIterationFixture(snap.WireModel, 100, 20, 0, 0), snap)
		require.NoError(t, err)
		got, err := CombineClaudeAdvisorQuota(0, []ClaudeAdvisorCharge{q})
		require.NoError(t, err)
		assert.Equal(t, 500, got.TotalQuota)
	})
	t.Run("fixed advisor", func(t *testing.T) {
		snap := advisorPriceFixture()
		snap.Price.UsePrice, snap.Price.ModelPrice = true, .02
		snap.Price.GroupRatioInfo.GroupRatio = .5
		q, err := PriceClaudeAdvisorIteration(1, advisorIterationFixture(snap.WireModel, 1, 1, 0, 0), snap)
		require.NoError(t, err)
		assert.True(t, q.UnroundedQuota.Equal(decimal.NewFromInt(5000)))
	})
	t.Run("cache TTL and actual context dynamic tier", func(t *testing.T) {
		snap := advisorPriceFixture()
		snap.DynamicTiers = []ratio_setting.DynamicPricingTier{
			{MinInputTokens: 0, MaxInputTokens: 100, InputRatio: 1, OutputRatio: 1},
			{MinInputTokens: 101, MaxInputTokens: -1, InputRatio: 2, OutputRatio: 3},
		}
		it := advisorIterationFixture(snap.WireModel, 60, 10, 30, 20)
		it.CacheCreation = &dto.ClaudeCacheCreationUsage{Ephemeral5mInputTokens: 12, Ephemeral1hInputTokens: 8}
		q, err := PriceClaudeAdvisorIteration(1, it, snap)
		require.NoError(t, err)
		require.NotNil(t, q.DynamicPricing)
		assert.Equal(t, 1, q.DynamicPricing.TierIndex)
		// (60 + 30*.1 + 12*1.25 + 8*2)*2*2.5 + 10*5*3*2.5
		assert.True(t, q.UnroundedQuota.Equal(decimal.NewFromInt(845)), q.UnroundedQuota.String())
	})
	t.Run("frozen tiered expression", func(t *testing.T) {
		snap := advisorPriceFixture()
		expr := `len > 100 ? tier("long", p * 10 + c * 50 + cr * 1 + cc * 12 + cc1h * 20) : tier("short", p * 5 + c * 25)`
		snap.Tiered = &billingexpr.BillingSnapshot{
			BillingMode: "tiered_expr", ModelName: snap.BillingModel, ExprString: expr,
			ExprHash: billingexpr.ExprHashString(expr), ExprVersion: billingexpr.ExprVersion(expr),
			GroupRatio: 1, QuotaPerUnit: snap.QuotaPerUnit,
		}
		it := advisorIterationFixture(snap.WireModel, 60, 10, 30, 20)
		it.CacheCreation = &dto.ClaudeCacheCreationUsage{Ephemeral5mInputTokens: 12, Ephemeral1hInputTokens: 8}
		q, err := PriceClaudeAdvisorIteration(1, it, snap)
		require.NoError(t, err)
		assert.Equal(t, "long", q.MatchedTier)
		assert.True(t, q.UnroundedQuota.Equal(decimal.NewFromInt(717)), q.UnroundedQuota.String())
	})
}

func TestClaudeAdvisorRejectsMissingOrUntrustedUsage(t *testing.T) {
	snap := advisorPriceFixture()
	it := advisorIterationFixture("different-model", 100, 1, 0, 0)
	_, err := PriceClaudeAdvisorIteration(1, it, snap)
	require.Error(t, err)
	it.Model = snap.WireModel
	it.CacheReadInputTokens = nil
	_, err = PriceClaudeAdvisorIteration(1, it, snap)
	require.Error(t, err)
	it = advisorIterationFixture(snap.WireModel, 100, 1, 0, 0)
	snap.Tiered = &billingexpr.BillingSnapshot{ExprString: "invalid expression", ModelName: snap.BillingModel}
	_, err = PriceClaudeAdvisorIteration(1, it, snap)
	require.Error(t, err)
	_, err = CombineClaudeAdvisorQuota(int(^uint(0)>>1), []ClaudeAdvisorCharge{{UnroundedQuota: decimal.NewFromInt(1)}})
	require.Error(t, err)
}

func TestClaudeAdvisorAggregateRounding(t *testing.T) {
	got, err := CombineClaudeAdvisorQuota(10, []ClaudeAdvisorCharge{
		{UnroundedQuota: decimal.RequireFromString("0.4")},
		{UnroundedQuota: decimal.RequireFromString("0.4")},
		{UnroundedQuota: decimal.RequireFromString("0.4")},
	})
	require.NoError(t, err)
	assert.Equal(t, 11, got.TotalQuota)
	assert.Equal(t, 0, got.AdvisorQuota)
	assert.Equal(t, 1, got.RoundingAdjustmentQuota)
}
