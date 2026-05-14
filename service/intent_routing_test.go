package service

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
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
