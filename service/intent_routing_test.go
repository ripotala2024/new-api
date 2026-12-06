package service

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestMatchIntentRoute_ExactBeatsPrefix(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchPrefix, Pattern: "claude-", TargetChannelId: 9, TargetModel: "claude-3-5-sonnet"},
		{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "claude-haiku-4-5"},
	}
	got := MatchIntentRoute("claude-opus-4-6", routes)
	require.NotNil(t, got)
	require.Equal(t, 5, got.TargetChannelId)
}

func TestMatchIntentRoute_PrefixBeatsGlobAndRegex(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchRegex, Pattern: "^claude-.*$", TargetChannelId: 11, TargetModel: "x"},
		{MatchType: dto.IntentMatchGlob, Pattern: "claude-*", TargetChannelId: 10, TargetModel: "x"},
		{MatchType: dto.IntentMatchPrefix, Pattern: "claude-", TargetChannelId: 9, TargetModel: "x"},
	}
	got := MatchIntentRoute("claude-3-5-sonnet", routes)
	require.NotNil(t, got)
	require.Equal(t, 9, got.TargetChannelId)
}

func TestMatchIntentRoute_GlobBeatsRegex(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchRegex, Pattern: "^gpt", TargetChannelId: 11, TargetModel: "x"},
		{MatchType: dto.IntentMatchGlob, Pattern: "gpt-*", TargetChannelId: 10, TargetModel: "x"},
	}
	got := MatchIntentRoute("gpt-4o", routes)
	require.NotNil(t, got)
	require.Equal(t, 10, got.TargetChannelId)
}

func TestMatchIntentRoute_DefaultFallback(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "x"},
		{IsDefault: true, TargetChannelId: 99, TargetModel: "fallback"},
	}
	got := MatchIntentRoute("o1-mini", routes)
	require.NotNil(t, got)
	require.Equal(t, 99, got.TargetChannelId)
}

func TestMatchIntentRoute_NoMatchNoDefault(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "x"},
	}
	require.Nil(t, MatchIntentRoute("o1-mini", routes))
}

func TestMatchIntentRoute_EmptyRoutes(t *testing.T) {
	require.Nil(t, MatchIntentRoute("gpt-4o", nil))
}

func TestMatchIntentRoute_SameTypeListOrder(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchPrefix, Pattern: "gpt-", TargetChannelId: 1, TargetModel: "x"},
		{MatchType: dto.IntentMatchPrefix, Pattern: "gpt-4", TargetChannelId: 2, TargetModel: "x"},
	}
	got := MatchIntentRoute("gpt-4o", routes)
	require.NotNil(t, got)
	require.Equal(t, 1, got.TargetChannelId)
}

func TestMatchIntentRoute_GlobMetaChars(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchGlob, Pattern: "claude-?-opus", TargetChannelId: 7, TargetModel: "x"},
	}
	require.NotNil(t, MatchIntentRoute("claude-3-opus", routes))
	require.Nil(t, MatchIntentRoute("claude-35-opus", routes))
}

func TestMatchIntentRoute_RegexInvalidSilentMiss(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchRegex, Pattern: "(", TargetChannelId: 7, TargetModel: "x"},
		{IsDefault: true, TargetChannelId: 99, TargetModel: "fb"},
	}
	got := MatchIntentRoute("anything", routes)
	require.NotNil(t, got)
	require.Equal(t, 99, got.TargetChannelId)
}

func TestMatchIntentRoute_UnknownMatchTypeSilentMiss(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchType("ai-classifier"), Pattern: "x", TargetChannelId: 1, TargetModel: "x"},
		{IsDefault: true, TargetChannelId: 99, TargetModel: "fb"},
	}
	got := MatchIntentRoute("x", routes)
	require.NotNil(t, got)
	require.Equal(t, 99, got.TargetChannelId)
}

func TestMatchIntentRoute_MultipleDefaultsTakeFirst(t *testing.T) {
	routes := []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 7, TargetModel: "first"},
		{IsDefault: true, TargetChannelId: 8, TargetModel: "second"},
	}
	got := MatchIntentRoute("anything", routes)
	require.NotNil(t, got)
	require.Equal(t, 7, got.TargetChannelId)
}

func TestMatchIntentRoute_ResultIsCopy(t *testing.T) {
	routes := []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 1, TargetModel: "orig", SystemPrompt: "orig-sp"},
	}
	got := MatchIntentRoute("x", routes)
	require.NotNil(t, got)
	got.TargetModel = "mutated"
	got.SystemPrompt = "mutated-sp"
	require.Equal(t, "orig", routes[0].TargetModel, "调用方不应能透过返回指针改写入参 slice")
	require.Equal(t, "orig-sp", routes[0].SystemPrompt)
}

func TestValidateIntentRoutes_Disabled(t *testing.T) {
	t.Parallel()
	err := ValidateIntentRoutes(&dto.IntentInterceptConfig{Enabled: false}, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), nil)
	require.NoError(t, err)
}

func TestValidateIntentRoutes_EnabledButEmpty(t *testing.T) {
	t.Parallel()
	err := ValidateIntentRoutes(&dto.IntentInterceptConfig{Enabled: true}, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "至少配置一条路由")
}

func TestValidateIntentRoutes_MultipleDefaults(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 1, TargetModel: "x"},
		{IsDefault: true, TargetChannelId: 2, TargetModel: "y"},
	}}
	lookup := func(int) (int, bool) { return constant.ChannelTypeOpenAI, true }
	err := ValidateIntentRoutes(cfg, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "最多一条 default")
}

func TestValidateIntentRoutes_MissingPatternForNonDefault(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{MatchType: dto.IntentMatchExact, Pattern: "", TargetChannelId: 1, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return constant.ChannelTypeOpenAI, true }
	err := ValidateIntentRoutes(cfg, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "pattern")
}

func TestValidateIntentRoutes_MissingMatchType(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{Pattern: "gpt-*", TargetChannelId: 1, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return constant.ChannelTypeOpenAI, true }
	err := ValidateIntentRoutes(cfg, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "match_type")
}

func TestValidateIntentRoutes_BadRegex(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{MatchType: dto.IntentMatchRegex, Pattern: "(", TargetChannelId: 1, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return constant.ChannelTypeOpenAI, true }
	err := ValidateIntentRoutes(cfg, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "regex")
}

func TestValidateIntentRoutes_TargetMissing(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 99, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return 0, false }
	err := ValidateIntentRoutes(cfg, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "目标渠道")
}

func TestValidateIntentRoutes_FamilyMismatch(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 7, TargetModel: "x"},
	}}
	// Anthropic 解析为 claude 家族，与 sourceFamily=OpenAI 不一致
	lookup := func(int) (int, bool) { return constant.ChannelTypeAnthropic, true }
	err := ValidateIntentRoutes(cfg, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "协议大类")
}

func TestValidateIntentRoutes_TargetModelEmpty(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 1, TargetModel: ""},
	}}
	lookup := func(int) (int, bool) { return constant.ChannelTypeOpenAI, true }
	err := ValidateIntentRoutes(cfg, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "target_model")
}

func TestValidateIntentRoutes_HappyPath(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{MatchType: dto.IntentMatchExact, Pattern: "gpt-4o", TargetChannelId: 1, TargetModel: "gpt-3.5"},
		{IsDefault: true, TargetChannelId: 1, TargetModel: "gpt-4o-mini"},
	}}
	lookup := func(int) (int, bool) { return constant.ChannelTypeOpenAI, true }
	require.NoError(t, ValidateIntentRoutes(cfg, ResolveIntentProtocolFamily(constant.ChannelTypeOpenAI), lookup))
}

func TestValidateIntentRoutes_TargetChannelIdZero(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 0, TargetModel: "x"},
	}}
	lookupCalls := 0
	lookup := func(int) (int, bool) {
		lookupCalls++
		return 1, true
	}
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "target_channel_id")
	require.Equal(t, 0, lookupCalls, "TargetChannelId=0 应在调用 lookup 之前就拒绝")
}
