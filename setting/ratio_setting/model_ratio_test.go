package ratio_setting

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/operation_setting"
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

// seedance 上游返回 usage.completion_tokens，走按量口径。基准价缺失时
// RecalculateTaskQuotaByTokens 因 hasRatioSetting == false 静默 return
// （service/task_billing.go），预扣按兜底值 37.5/2 扣的那笔错误额度永久保留且无日志 ——
// 不是不扣钱，是扣错钱且无声。
//
// ratio = 元每百万token ÷ USD2RMB(7.3) ÷ 2，取 480p/720p 基准档、不含视频输入。
func TestSeedanceModelRatios(t *testing.T) {
	cases := map[string]float64{
		"doubao-seedance-2-5-260628":      4.7945,
		"doubao-seedance-2-0-260128":      3.1507,
		"doubao-seedance-2-0-fast-260128": 2.5342,
		"doubao-seedance-2-0-mini-260615": 1.5753,
		"doubao-seedance-1-5-pro-251215":  0.5479,
		"doubao-seedance-1-0-pro-250528":  1.0274,
	}
	for name, want := range cases {
		ratio, ok, _ := GetModelRatio(name)
		require.True(t, ok, "%s 必须配置 ModelRatio，否则 token 重算会静默跳过", name)
		assert.InDelta(t, want, ratio, 1e-4, "model=%s", name)
	}
}

// 🔴 与 grok 同理：配进按次表会让 seedance 被打上 PerCallBilling 标记、
// 跳过差额结算 —— 不管生成 4 秒还是 30 秒、480p 还是 1080p 都收同一个价。
func TestSeedanceUsesModelRatioNotModelPrice(t *testing.T) {
	for _, name := range []string{"doubao-seedance-2-5-260628", "doubao-seedance-2-0-mini-260615"} {
		_, usePrice := GetModelPrice(name, false)
		assert.False(t, usePrice, "%s 不得配进 ModelPrice（按次口径）", name)
	}
}

// 护栏：确认上面两个测试在检测真实条目而非恒真。改动前后都应为绿。
func TestModelRatioNotConfiguredFallback(t *testing.T) {
	// 这两条断言 ok == false，依赖 operation_setting.SelfUseModeEnabled 为 false
	// （GetModelRatio 兜底分支的第二返回值）。已核实默认值是 false，
	// 但显式固定并还原，避免被同包其他测试的副作用影响。
	prev := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = false
	t.Cleanup(func() { operation_setting.SelfUseModeEnabled = prev })

	// 两个 lite 模型已被官方关停（模型下线公告 2025，处置为关停，
	// 替换模型指向 doubao-Seedance-1.0-pro-250528），不应配置基准价。
	for _, name := range []string{"doubao-seedance-1-0-lite-t2v", "doubao-seedance-1-0-lite-i2v"} {
		_, ok, _ := GetModelRatio(name)
		assert.False(t, ok, "%s 已被官方关停，不应配置基准价", name)
	}

	ratio, ok, _ := GetModelRatio("doubao-seedance-9-9-not-exist")
	assert.False(t, ok)
	assert.InDelta(t, 37.5, ratio, 1e-9)
}
