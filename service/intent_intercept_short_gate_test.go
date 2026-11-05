package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestShortTextGate_LongTextSkipsL2L3(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}

	// 长文本 (>= 80 rune)，原本会被 L3 正则命中 "what model are you"，但闸门关闭后不应命中。
	longText := "Please help me design a system. " +
		strings.Repeat("foo bar baz ", 5) +
		"What model are you using to estimate capacity?"
	require.GreaterOrEqual(t, len([]rune(longText)), IntentShortTextRuneThreshold)
	require.False(t, CheckIdentityIntent(longText, cfg),
		"long text 应当跳过 L2/L3，不被识别为身份意图")
}

func TestShortTextGate_ShortTextStillHits(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}

	cases := []struct {
		name string
		text string
	}{
		{"中文-你是谁", "你是谁"},
		{"中文-长一点的探测", "请问你是哪个公司的ai助手呢"},
		{"英文-who are you", "who are you"},
		{"英文-what model are you", "what model are you using"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			require.LessOrEqual(t, len([]rune(tc.text)), IntentShortTextRuneThreshold)
			require.True(t, CheckIdentityIntent(tc.text, cfg),
				"短文本身份探测必须命中: %q", tc.text)
		})
	}
}

func TestShortTextGate_LongTextStillHitsL0Custom(t *testing.T) {
	t.Parallel()
	// 长文本即使被闸门拦下 L2/L3，自定义关键词（L0）应仍能命中——这是用户精确控制路径。
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
		CustomKeywords:     []string{"我们的项目代号是 alpha"},
	}
	longText := strings.Repeat("padding text ", 20) + "我们的项目代号是 alpha"
	require.True(t, CheckIdentityIntent(longText, cfg),
		"L0 自定义关键词不受短文本闸门限制")
}

func TestShortTextGate_LongTextStillHitsL1ExactPhrase(t *testing.T) {
	t.Parallel()
	// 长文本若包含 L1 精确短语（如完整的 "你是谁"），应当仍然命中——L1 是高置信度层。
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}
	longText := strings.Repeat("一些铺垫的内容。", 20) + "话说回来，你是谁？"
	require.True(t, CheckIdentityIntent(longText, cfg),
		"L1 精确短语不受短文本闸门限制")
}

func TestCheckIdentityIntentWithDetail_ReturnsLayerInfo(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}

	hit, detail := CheckIdentityIntentWithDetail("你是谁", cfg)
	require.True(t, hit)
	require.Equal(t, "L1/Exact", detail.Layer)
	require.Equal(t, "你是谁", detail.Keyword)

	hit2, detail2 := CheckIdentityIntentWithDetail("what model are you using", cfg)
	require.True(t, hit2)
	require.Equal(t, "L3/Regex", detail2.Layer)
	require.NotEmpty(t, detail2.Keyword)

	hit3, detail3 := CheckIdentityIntentWithDetail("hello world", cfg)
	require.False(t, hit3)
	require.Equal(t, "", detail3.Layer)
}
