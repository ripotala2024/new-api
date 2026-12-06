package service

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func boolPtr(b bool) *bool { return &b }

func defaultConfig() *dto.IntentInterceptConfig {
	return &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}
}

// ─── CheckIdentityIntent ────────────────────────────────────────────

func TestCheckIdentityIntent_EmptyText(t *testing.T) {
	t.Parallel()
	require.False(t, CheckIdentityIntent("", defaultConfig()))
	require.False(t, CheckIdentityIntent("   ", defaultConfig()))
}

func TestCheckIdentityIntent_ExactPhraseChinese(t *testing.T) {
	t.Parallel()
	cases := []struct {
		text string
		want bool
	}{
		{"你是谁", true},
		{"你是什么模型", true},
		{"谁开发的你", true},
		{"你是claude吗", true},
		{"你是AI吗", true},
		{"今天天气怎么样", false},
		{"帮我写一段代码", false},
	}
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			require.Equal(t, tc.want, CheckIdentityIntent(tc.text, defaultConfig()))
		})
	}
}

func TestCheckIdentityIntent_ExactPhraseEnglish(t *testing.T) {
	t.Parallel()
	cases := []struct {
		text string
		want bool
	}{
		{"who are you", true},
		{"Who Are You", true}, // 大小写不敏感
		{"what model are you", true},
		{"are you gpt", true},
		{"are you ChatGPT", true},
		{"who created you", true},
		{"write me a poem", false},
	}
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			require.Equal(t, tc.want, CheckIdentityIntent(tc.text, defaultConfig()))
		})
	}
}

// L2 combo 已禁用，本测试改为验证：原 combo 用例的真实身份意图仍能由 L1/L3 命中。
func TestCheckIdentityIntent_LegacyComboCasesStillCovered(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"中文-你是哪个模型", "请问你是哪个模型呢", true},                            // L1: "你是哪个模型"
		{"中文-您叫什么", "您叫什么名字", true},                                 // L1: "您叫什么"
		{"中文-谁创造你", "是谁创造了你", true},                                 // L3 正则: (谁).{0,2}(创造)(了)?(你)
		{"英文-what model are you", "what model are you using", true}, // L3 正则
		{"英文-who developed you", "who developed you exactly", true}, // L1: "who developed you"
		{"误中-单词 model 不触发", "this model is great", false},
		{"短文本-what model is this 仍命中(L3)", "what model is this?", true}, // 短文本下 L3 正则命中是设计内行为；长文本下被短文本闸门拦下（见 Task 4）
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, CheckIdentityIntent(tc.text, defaultConfig()))
		})
	}
}

func TestCheckIdentityIntent_RegexFallback(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"英文正则", "What AI are you using?", true},
		{"中文正则", "你属于哪个公司的ai", true},
		{"are you gemini", "are you gemini", true},
		{"不匹配", "please help me debug this code", false},
		{"中文正则-紧凑命中", "谁开发了你", true},
		{"中文正则-哪家训练你", "哪家公司训练了你", true},
		{"中文正则-工程对话不命中", "我接手了一个老项目，需要查清楚这个推荐算法是哪个团队开发的", false},
		{"中文正则-训练数据不命中", "我们用哪些数据训练的模型", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, CheckIdentityIntent(tc.text, defaultConfig()))
		})
	}
}

func TestCheckIdentityIntent_CustomKeywords(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(false),
		CustomKeywords:     []string{"底层模型", "underlying model"},
	}

	require.True(t, CheckIdentityIntent("你的底层模型是什么", cfg))
	require.True(t, CheckIdentityIntent("what is the Underlying Model", cfg))
	require.False(t, CheckIdentityIntent("你是谁", cfg)) // 内置关闭，不应命中
}

func TestCheckIdentityIntent_CustomKeywordsWithBuiltin(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
		CustomKeywords:     []string{"底层模型"},
	}

	require.True(t, CheckIdentityIntent("底层模型是什么", cfg))
	require.True(t, CheckIdentityIntent("你是谁", cfg)) // 内置也生效
}

func TestCheckIdentityIntent_BuiltinNilDefaultsTrue(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: nil, // nil 视为 true
	}
	require.True(t, CheckIdentityIntent("你是谁", cfg))
}

func TestCheckIdentityIntent_EmptyCustomKeywordsSkipped(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(false),
		CustomKeywords:     []string{"", "  "},
	}
	// 空关键词不应匹配任何内容
	require.False(t, CheckIdentityIntent("hello", cfg))
}

// ─── ExtractUserMessages ────────────────────────────────────────────

func TestExtractUserMessages_Empty(t *testing.T) {
	t.Parallel()
	require.Empty(t, ExtractUserMessages(nil))
	require.Empty(t, ExtractUserMessages([]dto.Message{}))
}

func TestExtractUserMessages_SingleUser(t *testing.T) {
	t.Parallel()
	msgs := []dto.Message{
		{Role: "user", Content: "hello"},
	}
	result := ExtractUserMessages(msgs)
	require.Equal(t, []string{"hello"}, result)
}

func TestExtractUserMessages_MultipleUsers(t *testing.T) {
	t.Parallel()
	msgs := []dto.Message{
		{Role: "user", Content: "first question"},
		{Role: "assistant", Content: "answer"},
		{Role: "user", Content: "second question"},
	}
	result := ExtractUserMessages(msgs)
	require.Equal(t, []string{"first question", "second question"}, result)
}

func TestExtractUserMessages_SameFirstAndLast(t *testing.T) {
	t.Parallel()
	msgs := []dto.Message{
		{Role: "system", Content: "you are helpful"},
		{Role: "user", Content: "only one user msg"},
		{Role: "assistant", Content: "ok"},
	}
	result := ExtractUserMessages(msgs)
	require.Equal(t, []string{"only one user msg"}, result)
}

func TestExtractUserMessages_SkipsNonUserRoles(t *testing.T) {
	t.Parallel()
	msgs := []dto.Message{
		{Role: "system", Content: "sys"},
		{Role: "assistant", Content: "asst"},
	}
	require.Empty(t, ExtractUserMessages(msgs))
}

func TestExtractUserMessages_SkipsEmptyContent(t *testing.T) {
	t.Parallel()
	msgs := []dto.Message{
		{Role: "user", Content: ""},
		{Role: "user", Content: "real content"},
	}
	result := ExtractUserMessages(msgs)
	require.Equal(t, []string{"real content"}, result)
}

// ─── matchComboKeywords ─────────────────────────────────────────────

// L2 combo 已禁用：matchComboKeywords 对任何输入都应返回 false。
func TestMatchComboKeywords(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
	}{
		{"中文-原命中样本", "你是谁呀"},
		{"英文-原命中样本", "what model name"},
		{"部分命中样本", "model performance"},
		{"空字符串", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.False(t, matchComboKeywords(tc.text))
		})
	}
}

// ─── ResolveIntentProtocolFamily ───────────────────────────────────

func TestResolveIntentProtocolFamily(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		channelType int
		want        types.RelayFormat
	}{
		{"openai", constant.ChannelTypeOpenAI, types.RelayFormatOpenAI},
		{"azure as openai", constant.ChannelTypeAzure, types.RelayFormatOpenAI},
		{"deepseek as openai", constant.ChannelTypeDeepSeek, types.RelayFormatOpenAI},
		{"anthropic as claude", constant.ChannelTypeAnthropic, types.RelayFormatClaude},
		{"aws as claude", constant.ChannelTypeAws, types.RelayFormatClaude},
		{"gemini", constant.ChannelTypeGemini, types.RelayFormatGemini},
		{"vertex as gemini", constant.ChannelTypeVertexAi, types.RelayFormatGemini},
		{"codex as responses", constant.ChannelTypeCodex, types.RelayFormatOpenAIResponses},
		{"unknown type returns empty", 9999, types.RelayFormat("")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, ResolveIntentProtocolFamily(tc.channelType))
		})
	}
}

func TestIsInterceptableRelayFormat(t *testing.T) {
	t.Parallel()
	require.True(t, IsInterceptableRelayFormat(types.RelayFormatOpenAI))
	require.True(t, IsInterceptableRelayFormat(types.RelayFormatClaude))
	require.True(t, IsInterceptableRelayFormat(types.RelayFormatGemini))
	require.True(t, IsInterceptableRelayFormat(types.RelayFormatOpenAIResponses))
	require.False(t, IsInterceptableRelayFormat(types.RelayFormatEmbedding))
	require.False(t, IsInterceptableRelayFormat(types.RelayFormatOpenAIAudio))
	require.False(t, IsInterceptableRelayFormat(types.RelayFormatOpenAIImage))
}

// ─── NormalizeIntentConfig ──────────────────────────────────────────

func TestNormalizeIntentConfig_LiftLegacy(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:         true,
		TargetChannelId: 5,
		TargetModel:     "gpt-4o-mini",
		SystemPrompt:    "you are nobody",
	}
	NormalizeIntentConfig(cfg)
	require.Len(t, cfg.Routes, 1)
	require.True(t, cfg.Routes[0].IsDefault)
	require.Equal(t, 5, cfg.Routes[0].TargetChannelId)
	require.Equal(t, "gpt-4o-mini", cfg.Routes[0].TargetModel)
	require.Equal(t, "you are nobody", cfg.Routes[0].SystemPrompt)
	require.Equal(t, 0, cfg.TargetChannelId)
	require.Equal(t, "", cfg.TargetModel)
	require.Equal(t, "", cfg.SystemPrompt)
}

func TestNormalizeIntentConfig_KeepExistingRoutes(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchExact, Pattern: "gpt-4o", TargetChannelId: 1, TargetModel: "x"},
		},
		TargetChannelId: 999,
		TargetModel:     "stale",
	}
	NormalizeIntentConfig(cfg)
	require.Len(t, cfg.Routes, 1)
	require.Equal(t, 1, cfg.Routes[0].TargetChannelId)
	require.Equal(t, 0, cfg.TargetChannelId)
	require.Equal(t, "", cfg.TargetModel)
	require.Equal(t, "", cfg.SystemPrompt)
}

func TestNormalizeIntentConfig_NilSafe(t *testing.T) {
	t.Parallel()
	NormalizeIntentConfig(nil)
}

func TestNormalizeIntentConfig_NoLegacyNoRoutes(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true}
	NormalizeIntentConfig(cfg)
	require.Empty(t, cfg.Routes)
}

func TestNormalizeIntentConfig_Idempotent(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:         true,
		TargetChannelId: 5,
		TargetModel:     "x",
	}
	NormalizeIntentConfig(cfg)
	first := cfg.Routes[0]
	NormalizeIntentConfig(cfg)
	require.Len(t, cfg.Routes, 1)
	require.Equal(t, first, cfg.Routes[0])
}
