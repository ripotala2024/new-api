package doubao

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 分辨率必须同时影响 token 量与单价，二者相乘才是真实成本差。
// 这是本次改动的核心契约：预扣只乘单价倍率而不算 token 量会严重低估 1080p/4k。
func TestEstimateTokensScalesWithResolution(t *testing.T) {
	base := EstimateTokens(5, "720p")
	require.Greater(t, base, 0.0)

	cases := []struct {
		resolution string
		wantRatio  float64
	}{
		{"480p", 854 * 480.0 / (1280 * 720)},
		{"720p", 1},
		{"1080p", 2.25},
		{"4k", 9},
	}
	for _, tc := range cases {
		got := EstimateTokens(5, tc.resolution) / base
		assert.InDelta(t, tc.wantRatio, got, 0.01, "resolution %s", tc.resolution)
	}
}

func TestEstimateTokensOfficialFormula(t *testing.T) {
	// Ark 官方公式：tokens = 秒 × 宽 × 高 × 24 / 1024，720p 取 1280x720。
	assert.InDelta(t, 5*1280*720*24/1024.0, EstimateTokens(5, "720p"), 0.001)
	// 非正时长不产生 token，避免负额度。
	assert.Zero(t, EstimateTokens(0, "720p"))
	assert.Zero(t, EstimateTokens(-3, "1080p"))
}

// 1080p 的综合成本倍数 = token 量倍数 × 单价倍数，约 2.49。
func TestResolutionCompoundsTokensAndUnitPrice(t *testing.T) {
	ratio, ok := GetVideoInputRatio("doubao-seedance-2-0-260128", "1080p", false)
	require.True(t, ok)

	tokenRatio := EstimateTokens(5, "1080p") / EstimateTokens(5, "720p")
	assert.InDelta(t, 51.0/46.0, ratio, 0.0001)
	assert.InDelta(t, 2.49, tokenRatio*ratio, 0.01)
}

func TestGetVideoInputRatioTiers(t *testing.T) {
	cases := []struct {
		name       string
		model      string
		resolution string
		hasVideo   bool
		want       float64
		wantOK     bool
	}{
		{"2.0 基准档", "doubao-seedance-2-0-260128", "720p", false, 1, true},
		{"2.0 基准档含视频", "doubao-seedance-2-0-260128", "720p", true, 28.0 / 46.0, true},
		{"2.0 480p 归基准档", "doubao-seedance-2-0-260128", "480p", false, 1, true},
		{"2.0 1080p", "doubao-seedance-2-0-260128", "1080p", false, 51.0 / 46.0, true},
		{"2.0 1080p 含视频", "doubao-seedance-2-0-260128", "1080p", true, 31.0 / 46.0, true},
		{"2.0 4k 比基准便宜", "doubao-seedance-2-0-260128", "4k", false, 26.0 / 46.0, true},
		{"2.0 4k 含视频", "doubao-seedance-2-0-260128", "4k", true, 16.0 / 46.0, true},
		{"fast 含视频", "doubao-seedance-2-0-fast-260128", "720p", true, 22.0 / 37.0, true},
		{"mini 含视频", "doubao-seedance-2-0-mini-260615", "720p", true, 14.0 / 23.0, true},
		{"大小写与空格归一", "doubao-seedance-2-0-260128", " 1080P ", false, 51.0 / 46.0, true},
		// 未登记价格的模型不得猜测倍率，必须回落到「无价格表」让调用方按基准单价计费。
		{"1.0 pro 未登记", "doubao-seedance-1-0-pro-250528", "1080p", false, 0, false},
		{"未知模型", "doubao-seedance-9-0-future", "1080p", false, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := GetVideoInputRatio(tc.model, tc.resolution, tc.hasVideo)
			require.Equal(t, tc.wantOK, ok)
			assert.InDelta(t, tc.want, got, 0.0001)
		})
	}
}

// fast 不支持 1080p：未配置的组合按基准价计费，由上游自行报错，不得返回 0 倍率。
func TestGetVideoInputRatioUnconfiguredCombinationFallsBackToBase(t *testing.T) {
	got, ok := GetVideoInputRatio("doubao-seedance-2-0-fast-260128", "1080p", false)
	require.True(t, ok)
	assert.Equal(t, 1.0, got)
}

// 未登记的新模型（如将来的 3.0）必须被受理并拿到全分辨率档能力，
// 否则每出一个新版本都要改代码。
func TestUnknownSeedanceModelUsesDefaultProfile(t *testing.T) {
	assert.True(t, IsSeedanceModel("doubao-seedance-3-0-270101"))
	assert.True(t, IsSeedanceModel("Doubao-Seedance-3-0-Pro"))
	assert.False(t, IsSeedanceModel("doubao-seedream-4-0"))
	assert.False(t, IsSeedanceModel(""))

	profile := GetVideoProfile("doubao-seedance-3-0-270101")
	assert.Equal(t, seedanceResolutions, profile.resolutions)
	assert.True(t, profile.videoInput)
	assert.Equal(t, 30, profile.maxDuration)
}

func TestGetVideoProfileKnownModels(t *testing.T) {
	lite := GetVideoProfile("doubao-seedance-1-0-lite-t2v")
	assert.Equal(t, []string{"480p", "720p", "1080p"}, lite.resolutions)
	assert.False(t, lite.videoInput, "1.0 lite 不接受参考视频输入")
	assert.False(t, lite.audio)

	pro15 := GetVideoProfile("doubao-seedance-1-5-pro-251215")
	assert.True(t, pro15.audio, "1.5 pro 音频输出单独计价")

	fast := GetVideoProfile("doubao-seedance-2-0-fast-260128")
	assert.Equal(t, []string{"480p", "720p"}, fast.resolutions, "fast 无 1080p/4k")
}

// 时长缺失或为 -1（模型自选）时必须保守取最长时长，避免预扣不足。
func TestResolveSeconds(t *testing.T) {
	profile := GetVideoProfile("doubao-seedance-2-5-260628") // maxDuration 30
	assert.Equal(t, 5.0, ResolveSeconds(5, 0, profile))
	assert.Equal(t, 30.0, ResolveSeconds(0, 0, profile), "缺失时长取最长")
	assert.Equal(t, 30.0, ResolveSeconds(-1, 0, profile), "-1 表示模型自选，取最长")
	assert.Equal(t, 30.0, ResolveSeconds(math.NaN(), 0, profile))
	assert.Equal(t, 4.0, ResolveSeconds(0, 96, profile), "由帧数推算 96/24=4")
	assert.Equal(t, 3600.0, ResolveSeconds(99999, 0, profile), "上限截断到 3600")
}

// 分辨率留给 Ark 决定时取 1080p 及以下的最高档，不得升到 4k 而过度预扣。
func TestResolveResolution(t *testing.T) {
	full := GetVideoProfile("doubao-seedance-2-0-260128")
	assert.Equal(t, "1080p", ResolveResolution("", full))
	assert.Equal(t, "1080p", ResolveResolution("unrecognized", full))
	assert.Equal(t, "4k", ResolveResolution("4k", full), "显式请求 4k 必须尊重")
	assert.Equal(t, "480p", ResolveResolution("480p", full))

	fast := GetVideoProfile("doubao-seedance-2-0-fast-260128")
	assert.Equal(t, "720p", ResolveResolution("", fast), "fast 无 1080p，取其最高档")
}
