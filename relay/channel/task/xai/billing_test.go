package xai

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
)

func TestResolutionRatio(t *testing.T) {
	cases := []struct {
		model      string
		resolution string
		want       float64
	}{
		{"grok-imagine-video", "480p", 1.0},
		{"grok-imagine-video", "720p", 1.4}, // 0.07/0.05
		{"grok-imagine-video", "", 1.0},     // 缺省 = 基准档
		{"grok-imagine-video-1.5", "480p", 1.0},
		{"grok-imagine-video-1.5", "720p", 1.75},   // 0.14/0.08
		{"grok-imagine-video-1.5", "1080p", 3.125}, // 0.25/0.08
		{"grok-imagine-video-1.5-lite", "480p", 1.0},
		{"grok-imagine-video-1.5-lite", "720p", 1.5}, // 0.03/0.02，已实测
		{"unknown-model", "720p", 1.0},               // 未知模型回退基准，不 panic 不返回 0
	}
	for _, tc := range cases {
		assert.InDelta(t, tc.want, ResolutionRatio(tc.model, tc.resolution), 1e-6,
			"model=%s resolution=%s", tc.model, tc.resolution)
	}
}

func TestEffectiveResolutionDowngrades1080pForBaseModel(t *testing.T) {
	cases := []struct {
		model     string
		requested string
		want      string
	}{
		// 基础版官方最高 720p、不支持 1080p。请求 1080p 时降级按 720p 计费并把
		// resolution 降级为 720p 发往上游 —— 用户拿到视频优于拿到 400。
		{"grok-imagine-video", "1080p", "720p"},
		{"grok-imagine-video", "720p", "720p"},
		{"grok-imagine-video", "", "480p"}, // 缺省
		{"grok-imagine-video-1.5", "1080p", "1080p"},
		// 1.5-lite 实测只有 480p/720p 两个价档，没有 1080p，同样要降级。
		{"grok-imagine-video-1.5-lite", "1080p", "720p"},
		{"grok-imagine-video-1.5-lite", "720p", "720p"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, effectiveResolution(tc.model, tc.requested, false),
			"model=%s requested=%s", tc.model, tc.requested)
	}

	// R2V 模式（reference_images 非空）官方最高 720p，1.5 也要压档。
	assert.Equal(t, "720p", effectiveResolution("grok-imagine-video-1.5", "1080p", true))
}

func TestAdjustBillingOnCompleteFromCostTicks(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		groupRatio float64
		want       int
	}{
		// ticks 换算率为 1e10，已由真实请求实测确立（见 billing.go 的 ticksPerUSD 注释）。
		// 下面三例的 ticks 取自实测响应：5e8 = 1 秒 480p = $0.05。
		{"1 秒 480p（$0.05）按 groupRatio 1.0",
			`{"status":"done","video":{"url":"https://x/v.mp4","duration":1},"usage":{"cost_in_usd_ticks":500000000}}`,
			1.0, int(0.05 * common.QuotaPerUnit)},
		{"6 秒 480p（$0.30）按 groupRatio 0.5",
			`{"status":"done","video":{"url":"https://x/v.mp4","duration":6},"usage":{"cost_in_usd_ticks":3000000000}}`,
			0.5, int(0.30 * common.QuotaPerUnit * 0.5)},
		// 审核拦截时 xAI 仍收费，必须按实际花费结算而不是退款，否则平台净亏。
		{"审核拦截仍按实际花费结算不退款",
			`{"status":"done","video":{"respect_moderation":false},"usage":{"cost_in_usd_ticks":800000000}}`,
			1.0, int(0.08 * common.QuotaPerUnit)},
		// 返回 0 时 settleTaskBillingOnComplete 落到第 2 档（TotalTokens > 0，
		// grok 不设置故不触发）再到第 3 档保持预扣。
		{"usage 缺失则返回 0 保持预扣",
			`{"status":"done","video":{"url":"https://x/v.mp4","duration":8}}`,
			1.0, 0},
		{"cost 为 0 则返回 0 保持预扣",
			`{"status":"done","video":{"url":"https://x/v.mp4"},"usage":{"cost_in_usd_ticks":0}}`,
			1.0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &TaskAdaptor{}
			task := &model.Task{
				Data: []byte(tc.body),
				PrivateData: model.TaskPrivateData{
					BillingContext: &model.TaskBillingContext{GroupRatio: tc.groupRatio},
				},
			}

			assert.Equal(t, tc.want, a.AdjustBillingOnComplete(task, &relaycommon.TaskInfo{}))
		})
	}
}

func TestAdjustBillingOnCompleteNilSafe(t *testing.T) {
	a := &TaskAdaptor{}
	assert.Equal(t, 0, a.AdjustBillingOnComplete(&model.Task{}, nil))
	assert.Equal(t, 0, a.AdjustBillingOnComplete(&model.Task{
		PrivateData: model.TaskPrivateData{BillingContext: nil}}, &relaycommon.TaskInfo{}))
}
