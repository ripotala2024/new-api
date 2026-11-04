package relay

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type taskBillingTestAdaptor struct {
	channel.TaskAdaptor
	facts  map[string]any
	ratios map[string]float64
}

func (a taskBillingTestAdaptor) EstimateUsageFacts(_ *gin.Context, _ *relaycommon.RelayInfo) map[string]any {
	return a.facts
}

func (a taskBillingTestAdaptor) EstimateBilling(_ *gin.Context, _ *relaycommon.RelayInfo) map[string]float64 {
	return a.ratios
}

func TestPrepareTaskBilling(t *testing.T) {
	savedConfig := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		savedConfig[key] = value
		return nil
	}))
	savedPrices, err := common.Marshal(ratio_setting.GetModelPriceCopy())
	require.NoError(t, err)
	savedRatios, err := common.Marshal(ratio_setting.GetModelRatioCopy())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(savedConfig))
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(string(savedPrices)))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(string(savedRatios)))
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"task-legacy-price":2}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"task-legacy-ratio":4,"task-invalid-expr":4}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"task-expr-only":"tiered_expr","task-invalid-expr":"tiered_expr","task-missing-expr":"tiered_expr","task-no-facts":"tiered_expr","task-free-expr":"tiered_expr","task-negative-expr":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"task-expr-only":"tier(\"base\", u(\"tokens\") * 6.666667 / 1000000)","task-invalid-expr":"tier(\"bad\", u(\"missing\") * 1)","task-no-facts":"tier(\"base\", 1.0)","task-free-expr":"tier(\"free\", 0.0)","task-negative-expr":"tier(\"bad\", -1.0)"}`,
	}))

	cases := []struct {
		name      string
		model     string
		facts     map[string]any
		ratios    map[string]float64
		wantQuota int
		wantSnap  bool
		wantFree  bool
		wantError string
	}{
		{name: "expression needs no legacy price or ratio", model: "task-expr-only", facts: map[string]any{"tokens": 48037.5}, ratios: map[string]float64{"size": 99}, wantQuota: 160125, wantSnap: true},
		{name: "invalid expression cannot fall back to configured ratio", model: "task-invalid-expr", facts: map[string]any{"tokens": 1000.0}, wantError: "expr run error"},
		{name: "missing expression is rejected", model: "task-missing-expr", facts: map[string]any{"tokens": 1.0}, wantError: "has no billing expression"},
		{name: "unsupported usage facts are rejected", model: "task-no-facts", wantError: "provided no usage facts"},
		{name: "explicit zero cost", model: "task-free-expr", facts: map[string]any{"tokens": 1000.0}, wantSnap: true, wantFree: true},
		{name: "negative cost is rejected", model: "task-negative-expr", facts: map[string]any{"tokens": 1000.0}, wantError: "invalid cost"},
		{name: "legacy fixed price still applies ratios", model: "task-legacy-price", ratios: map[string]float64{"seconds": 5}, wantQuota: 5000000},
		{name: "legacy ratio still works", model: "task-legacy-ratio", ratios: map[string]float64{"size": 2}, wantQuota: 2000000},
		{name: "unconfigured legacy model is rejected", model: "task-unconfigured", wantError: "task-unconfigured"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/videos", nil)
			info := &relaycommon.RelayInfo{OriginModelName: tc.model, UserGroup: "default", UsingGroup: "default"}
			err := prepareTaskBilling(ctx, info, taskBillingTestAdaptor{facts: tc.facts, ratios: tc.ratios})
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				assert.Nil(t, info.TieredBillingSnapshot)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantQuota, info.PriceData.Quota)
			assert.Equal(t, tc.wantFree, info.PriceData.FreeModel)
			assert.Equal(t, tc.wantSnap, info.TieredBillingSnapshot != nil)
			if tc.wantSnap {
				assert.True(t, info.TieredBillingSnapshot.TaskUsageBilling)
				assert.Equal(t, tc.facts, info.TieredBillingSnapshot.UsageFacts)
			}
		})
	}
}
