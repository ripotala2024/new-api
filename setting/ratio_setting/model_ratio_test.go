package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	// modelRatioMap / modelPriceMap 由 InitRatioSettings 从 defaultModelRatio /
	// defaultModelPrice 加载；测试进程不走正常启动流程，需显式加载。
	InitRatioSettings()
}

// 🔴 定价表归属护栏。
//
// grok 按秒计价、靠 AdjustBillingOnComplete 用上游回报的实际花费结算，
// 定价必须进 defaultModelRatio（按量口径）。配进 defaultModelPrice（按次）会让
// PriceData.UsePrice 为真 → controller/relay.go 打上 PerCallBilling 标记 →
// settleTaskBillingOnComplete 在第 0 档直接 return（service/task_polling.go），
// AdjustBillingOnComplete 永不执行，所有时长与分辨率同价。
//
// sora-2(0.3) 与 veo(0.4/0.15) 都在按次表里，照抄是实现者的自然动作，故需护栏。
func TestGrokImagineVideoUsesModelRatioNotModelPrice(t *testing.T) {
	ratio, ok, _ := GetModelRatio("grok-imagine-video")
	require.True(t, ok, "grok-imagine-video 必须配置 ModelRatio（按量口径）")
	assert.InDelta(t, 0.025, ratio, 1e-6)

	ratio15, ok15, _ := GetModelRatio("grok-imagine-video-1.5")
	require.True(t, ok15, "grok-imagine-video-1.5 必须配置 ModelRatio（按量口径）")
	assert.InDelta(t, 0.040, ratio15, 1e-6)

	ratioLite, okLite, _ := GetModelRatio("grok-imagine-video-1.5-lite")
	require.True(t, okLite, "grok-imagine-video-1.5-lite 必须配置 ModelRatio（按量口径）")
	assert.InDelta(t, 0.010, ratioLite, 1e-6)

	for _, name := range []string{
		"grok-imagine-video",
		"grok-imagine-video-1.5",
		"grok-imagine-video-1.5-lite",
	} {
		_, usePrice := GetModelPrice(name, false)
		assert.False(t, usePrice, "%s 不得配进 ModelPrice（按次口径）", name)
	}
}
