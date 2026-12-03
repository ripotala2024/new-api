package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReconciledMultiModelBillReplacesAdvisorInsteadOfPreservingItAsToolFee(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	snap := advisorPriceFixture()
	snap.QuotaPerUnit = common.QuotaPerUnit
	price := types.PriceData{ModelPrice: -1, ModelRatio: 1, CompletionRatio: 1,
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}
	old := &dto.MultiModelBilling{
		Version: 1, Status: dto.MultiModelPending, SettlementStatus: "settled", AdvisorCalls: 1,
		ExecutorQuota: 1200, AdvisorQuota: 500, OtherQuota: 100, TotalQuota: 1800,
		QuotaPerUnit: common.QuotaPerUnit,
		Items: []dto.MultiModelBillingItem{
			{Type: "executor", ItemID: "executor", Model: "sonnet", Quota: quotaPtr(1200)},
			{Type: "other", ItemID: "other", Quota: quotaPtr(100)},
			{Type: "advisor", ItemID: "iteration:1", Model: snap.BillingModel, Quota: quotaPtr(500)},
		},
	}
	var other map[string]any
	require.NoError(t, common.UnmarshalJsonStr(common.GetJsonString(map[string]any{
		"usage_semantic": "anthropic", "billing_source": "wallet",
		"admin_info": map[string]any{"reconciliation_pricing": price, "billing_settlement_status": "settled"},
		dto.MultiModelBillingKey: old,
	}), &other))
	log := &model.Log{Id: 1, RequestId: "req", PromptTokens: 1000, CompletionTokens: 200,
		ModelName: "sonnet", Quota: 1800, Other: common.GetJsonString(other)}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1},
		OriginModelName: "sonnet", PriceData: price,
		ClaudeIterations: dto.ClaudeIterationSnapshot{Terminal: true, TerminalReported: true,
			Items: []dto.ClaudeUsageIteration{
				advisorIterationFixture(snap.WireModel, 100, 20, 0, 0),
				advisorIterationFixture(snap.WireModel, 100, 20, 0, 0),
			}, Positions: []int{1, 3}},
	}
	setClaudeAdvisorPlan(c, &ClaudeAdvisorBillingPlan{
		Prices: map[string]ClaudeAdvisorPriceSnapshot{snap.WireModel: snap}, ReservedQuota: 2000, UsageRecovered: true,
	})
	usage := &dto.Usage{PromptTokens: 1100, CompletionTokens: 300, UsageSemantic: "anthropic"}
	corrected, err := buildReconciledMultiModelLog(c, log, other, old, info, usage, map[string]any{"status":"success"}, 7)
	require.NoError(t, err)
	assert.Equal(t, 2500, corrected.Quota)
	assert.Equal(t, 1800, log.Quota)
	var correctedOther map[string]any
	require.NoError(t, common.UnmarshalJsonStr(corrected.Other, &correctedOther))
	b, err := dto.DecodeMultiModelBilling(correctedOther)
	require.NoError(t, err)
	assert.Equal(t, 1400, b.ExecutorQuota)
	assert.Equal(t, 1000, b.AdvisorQuota)
	assert.Equal(t, 100, b.OtherQuota)
	assert.Equal(t, 2, b.AdvisorCalls)
	assert.Equal(t, dto.MultiModelComplete, b.Status)
	assert.Equal(t, 2500, b.TotalQuota)
	assert.Contains(t, other, dto.MultiModelBillingKey, "original evidence is not mutated")
}

func TestStoredMultiModelBillRejectsUnsettledOrNonConservingAmounts(t *testing.T) {
	log := &model.Log{Quota: 100}
	b := &dto.MultiModelBilling{Version: 1, SettlementStatus: "failed", ExecutorQuota: 100, TotalQuota: 100,
		Items: []dto.MultiModelBillingItem{{Type: "executor", ItemID: "executor", Quota: quotaPtr(100)}}}
	require.Error(t, validateStoredMultiModelBill(log, b))
	b.SettlementStatus = "settled"
	require.NoError(t, validateStoredMultiModelBill(log, b))
	b.AdvisorQuota = 1
	require.Error(t, validateStoredMultiModelBill(log, b))
}
