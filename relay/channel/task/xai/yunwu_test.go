package xai

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestYunwuPricingAndUpstreamPayload(t *testing.T) {
	for _, tc := range []struct {
		resolution string
		image      string
		upstream   string
		cost       float64
	}{
		{"480p", "", billing_setting.YunwuGrokLiteModel, 0.04410},
		{"720p", "", billing_setting.YunwuGrokLiteModel, 0.06600},
		{"1080p", "https://example.com/panda.png", billing_setting.YunwuGrokLiteModel, 0.31341},
		// An explicit channel mapping must retain Yunwu capabilities and prices.
		{"1080p", "", "grok-imagine-video-1.5-lite", 0.30900},
	} {
		t.Run(tc.resolution+tc.image+tc.upstream, func(t *testing.T) {
			a, info := newTestAdaptor(tc.upstream)
			info.OriginModelName = billing_setting.YunwuGrokLiteModel
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Set("task_request", relaycommon.TaskSubmitReq{
				Model: info.OriginModelName, Prompt: "panda", Duration: 5, Image: tc.image,
				Metadata: map[string]any{"resolution": tc.resolution},
			})
			body := buildBodyMap(t, a, ctx, info)
			assert.Equal(t, "grok-imagine-video-1.5-lite", body["model"])
			assert.Equal(t, tc.resolution, body["resolution"])
			facts := a.EstimateUsageFacts(ctx, info)
			require.NotEmpty(t, facts)
			expr, ok := billing_setting.GetBillingExpr(info.OriginModelName)
			require.True(t, ok)
			snap := &billingexpr.BillingSnapshot{
				ExprString: expr, TaskUsageBilling: true, UsageFacts: facts,
				QuotaPerUnit: common.QuotaPerUnit, GroupRatio: 1, ExprVersion: 1,
			}
			result, _, err := service.EvaluateTaskCompletionUsage(snap, nil)
			require.NoError(t, err)
			assert.Equal(t, int(tc.cost*common.QuotaPerUnit+0.5), result.ActualQuotaAfterGroup)
			// Actual duration replaces the estimate; original xAI USD ticks cannot override this expression.
			completion, err := a.ParseTaskResult([]byte(`{"status":"done","video":{"url":"https://example.com/v.mp4","duration":3},"usage":{"cost_in_usd_ticks":999999999999}}`))
			require.NoError(t, err)
			result, actual, err := service.EvaluateTaskCompletionUsage(snap, completion.UsageFacts)
			require.NoError(t, err)
			assert.Equal(t, float64(3), actual["seconds"])
			imageCost := 0.0
			if tc.image != "" {
				imageCost = 0.00441
			}
			assert.Equal(t, int(((tc.cost-imageCost)*3/5+imageCost)*common.QuotaPerUnit+0.5), result.ActualQuotaAfterGroup)
		})
	}
}

func TestYunwuDefaultDurationAndIsolation(t *testing.T) {
	a, info := newTestAdaptor(billing_setting.YunwuGrokLiteModel)
	info.OriginModelName = billing_setting.YunwuGrokLiteModel
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "panda"})
	body := buildBodyMap(t, a, ctx, info)
	assert.Equal(t, float64(6), body["duration"])
	assert.Equal(t, float64(6), a.EstimateUsageFacts(ctx, info)["seconds"])
	info.OriginModelName = "grok-imagine-video-1.5-lite"
	assert.Nil(t, a.EstimateUsageFacts(ctx, info))
	assert.Equal(t, billing_setting.BillingModeRatio, billing_setting.GetBillingMode(info.OriginModelName))
	require.NoError(t, billing_setting.SmokeTestExpr(billing_setting.YunwuGrokLiteExpr))
}
