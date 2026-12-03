package service

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdvisorReservationUsesIndependentWorstCaseRates(t *testing.T) {
	snap := advisorPriceFixture()
	snap.DynamicTiers = []ratio_setting.DynamicPricingTier{
		{MinInputTokens: 0, MaxInputTokens: 100, InputRatio: 3, OutputRatio: 1},
		{MinInputTokens: 101, MaxInputTokens: -1, InputRatio: 1, OutputRatio: 4},
	}
	q, err := reserveClaudeAdvisorQuota(snap, 2, 100, 1024, 0)
	require.NoError(t, err)
	// 2 * (100*2*3 + 1024*5*4) * 2.5
	assert.Equal(t, 105400, q)
	snap.Price.UsePrice, snap.Price.ModelPrice = true, .02
	q, err = reserveClaudeAdvisorQuota(snap, 2, 100, 1024, 0)
	require.NoError(t, err)
	assert.Equal(t, 20000, q)
	snap.Tiered = &billingexpr.BillingSnapshot{}
	_, err = reserveClaudeAdvisorQuota(snap, 2, 100, 1024, 0)
	require.Error(t, err)
	q, err = reserveClaudeAdvisorQuota(snap, 2, 100, 1024, 900)
	require.NoError(t, err)
	assert.Equal(t, 1800, q)
}

func TestAdvisorFinalWireAdmissionRejectsOverrides(t *testing.T) {
	p := &ClaudeAdvisorBillingPlan{ExecutorWireModel: "sonnet-wire", AdvisorWireModel: "opus-wire",
		AuthorizedCalls: 2, MaxOutputTokens: 2048}
	valid := `{"model":"sonnet-wire","tools":[{"type":"advisor_20260301","name":"advisor","model":"opus-wire","max_uses":2,"max_tokens":2048}]}`
	require.NoError(t, validateAdmittedAdvisorWire(p, []byte(valid)))
	for _, raw := range []string{
		`{"model":"other","tools":[{"type":"advisor_20260301","name":"advisor","model":"opus-wire","max_uses":2,"max_tokens":2048}]}`,
		`{"model":"sonnet-wire","tools":[{"type":"advisor_20260301","name":"advisor","model":"other","max_uses":2,"max_tokens":2048}]}`,
		`{"model":"sonnet-wire","tools":[{"type":"advisor_20260301","name":"advisor","model":"opus-wire","max_uses":3,"max_tokens":2048}]}`,
		`{"model":"sonnet-wire","tools":[{"type":"advisor_20260301","name":"advisor","model":"opus-wire","max_uses":2}]}`,
		`{"model":"sonnet-wire","tools":[]}`,
	} {
		require.Error(t, validateAdmittedAdvisorWire(p, []byte(raw)))
	}
}

func TestAdvisorCapabilityRequiresProofAndBounds(t *testing.T) {
	require.Error(t, validateAdvisorCapability(dto.ClaudeAdvisorCapability{}))
	require.Error(t, validateAdvisorCapability(dto.ClaudeAdvisorCapability{
		ExecutorModel: "sonnet", AdvisorModel: "opus", MaxUses: 2, MaxInputTokens: 200000, MaxOutputTokens: 4096,
	}))
}
