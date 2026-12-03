package service

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeMultiModelBillingContract(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	price := advisorPriceFixture()
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 9},
		ClaudeIterations: dto.ClaudeIterationSnapshot{
			Reported: true, Terminal: true, TerminalReported: true, AdvisorToolSeen: true,
			Items: []dto.ClaudeUsageIteration{
				{Type: "message"},
				advisorIterationFixture(price.WireModel, 100, 20, 0, 0),
				{Type: "message"},
				advisorIterationFixture(price.WireModel, 100, 20, 0, 0),
			},
		},
	}
	setClaudeAdvisorPlan(c, &ClaudeAdvisorBillingPlan{
		Prices: map[string]ClaudeAdvisorPriceSnapshot{price.WireModel: price},
		ReservedQuota: 2000, AuthorizedCalls: 2, MaxInputTokens: 1000, MaxOutputTokens: 1000,
	})
	summary := textQuotaSummary{Quota: 5100, ModelName: "sonnet-alias", PromptTokens: 1000,
		CompletionTokens: 300, ToolCallSurchargeQuota: decimal.NewFromInt(100)}
	b := buildClaudeMultiModelBilling(c, info, summary, nil, false)
	require.NotNil(t, b)
	assert.Equal(t, dto.MultiModelComplete, b.Status)
	assert.Equal(t, 2, b.AdvisorCalls)
	assert.Equal(t, 5000, b.ExecutorQuota)
	assert.Equal(t, 1000, b.AdvisorQuota)
	assert.Equal(t, 100, b.OtherQuota)
	assert.Equal(t, 6100, b.TotalQuota)
	assert.Equal(t, b.TotalQuota, b.ExecutorQuota+b.AdvisorQuota+b.OtherQuota+b.RoundingAdjustmentQuota)
	require.Len(t, b.Items, 4)
	assert.Equal(t, "opus-alias", b.Items[2].Model)
	assert.Equal(t, "iteration:1", b.Items[2].ItemID)
	assert.Equal(t, "iteration:3", b.Items[3].ItemID)
	c.Set("billing_settlement_status", "settled")
	other := map[string]any{}
	attachClaudeMultiModelBilling(c, info, other, b)
	raw, err := common.Marshal(other[dto.MultiModelBillingKey])
	require.NoError(t, err)
	assert.NotContains(t, string(raw), price.WireModel)
	assert.Contains(t, string(raw), "opus-alias")
	require.Contains(t, other["admin_info"].(map[string]any), "multi_model_billing_evidence")
}

func TestClaudeMultiModelBillingMissingPriceAndUsage(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	price := advisorPriceFixture()
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1}}
	summary := textQuotaSummary{Quota: 500, ModelName: "executor"}
	assert.Nil(t, buildClaudeMultiModelBilling(c, info, summary, nil, false))
	setClaudeAdvisorPlan(c, &ClaudeAdvisorBillingPlan{Prices: map[string]ClaudeAdvisorPriceSnapshot{price.WireModel: price}, ReservedQuota: 1000})
	info.ClaudeIterations.Finish(json.RawMessage(`[]`), true)
	b := buildClaudeMultiModelBilling(c, info, summary, nil, false)
	require.NotNil(t, b)
	assert.Equal(t, dto.MultiModelComplete, b.Status)
	assert.Equal(t, 500, b.TotalQuota)
	info.ClaudeIterations.AdvisorToolSeen = true
	b = buildClaudeMultiModelBilling(c, info, summary, nil, false)
	assert.Equal(t, dto.MultiModelPending, b.Status)
	assert.Contains(t, b.ReasonCodes, "advisor_usage_missing")
	info.ClaudeIterations.Items = []dto.ClaudeUsageIteration{advisorIterationFixture("private-unknown", 100, 20, 0, 0)}
	b = buildClaudeMultiModelBilling(c, info, summary, nil, false)
	assert.Equal(t, 500, b.TotalQuota)
	assert.Equal(t, 1, b.AdvisorCalls)
	assert.Contains(t, b.ReasonCodes, "advisor_model_unpriced")
	require.Len(t, b.Items, 2)
	assert.Nil(t, b.Items[1].Quota)
	assert.Empty(t, b.Items[1].Model)
}

func TestClaudeMultiModelBillingDoesNotEraseAdvisorWhenExecutorFree(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	price := advisorPriceFixture()
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{},
		ClaudeIterations: dto.ClaudeIterationSnapshot{Terminal: true, TerminalReported: true,
			Items: []dto.ClaudeUsageIteration{advisorIterationFixture(price.WireModel, 100, 20, 0, 0)}}}
	setClaudeAdvisorPlan(c, &ClaudeAdvisorBillingPlan{Prices: map[string]ClaudeAdvisorPriceSnapshot{price.WireModel: price}, ReservedQuota: 500})
	b := buildClaudeMultiModelBilling(c, info, textQuotaSummary{}, nil, false)
	require.NotNil(t, b)
	assert.Equal(t, 500, b.TotalQuota)
	assert.Equal(t, 0, b.ExecutorQuota)
	assert.Equal(t, 500, b.AdvisorQuota)
}

func TestScalarRepriceRejectsAnyMultiModelVersion(t *testing.T) {
	for _, value := range []any{nil, map[string]any{"version": 1}, map[string]any{"version": 99}} {
		_, err := repriceReconciledUsage(nil, map[string]any{dto.MultiModelBillingKey: value}, nil)
		require.ErrorContains(t, err, "multi_model_reconciliation_required")
	}
}
