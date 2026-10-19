package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveProvider(t *testing.T) {
	cases := []struct {
		name         string
		in           string
		wantProvider string
		wantModel    string
		wantErr      bool
	}{
		{"claude opus 前缀", "claude-opus-5-5", ProviderClaude, "claude-opus-5-5", false},
		{"claude sonnet 前缀", "claude-sonnet-5-5", ProviderClaude, "claude-sonnet-5-5", false},
		{"gpt 带小数点", "gpt-6.1-sol", ProviderCodex, "gpt-6.1-sol", false},
		{"gpt astra", "gpt-6-astra", ProviderCodex, "gpt-6-astra", false},
		{"codex 前缀", "codex-auto-review", ProviderCodex, "codex-auto-review", false},
		{"显式覆盖为 codex", "my-alias@codex", ProviderCodex, "my-alias", false},
		{"显式覆盖为 claude", "weird-name@claude", ProviderClaude, "weird-name", false},
		{"显式覆盖优先于前缀", "claude-like-name@codex", ProviderCodex, "claude-like-name", false},
		{"不支持的家族", "gemini-2-pro", "", "", true},
		{"无法归类且未覆盖", "my-alias", "", "", true},
		{"openai 非法取值", "my-alias@openai", "", "", true},
		{"chatgpt 非法取值", "my-alias@chatgpt", "", "", true},
		{"空 provider", "my-alias@", "", "", true},
		{"空模型名", "", "", "", true},
		{"仅 @ 符号", "@codex", "", "", true},
		{"多个 @", "a@b@codex", "", "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider, model, err := ResolveProvider(tc.in)
			if tc.wantErr {
				require.Error(t, err, "输入 %q 应当被拒绝", tc.in)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantProvider, provider)
			assert.Equal(t, tc.wantModel, model)
		})
	}
}

// 实测证据：cctest 对 provider=openai 返回
// 400 {"error":"provider must be \"claude\" or \"codex\""}。
// 在本地拦住比等上游 400 更早暴露配置错误。
func TestResolveProvider_RejectsOpenAIWithGuidance(t *testing.T) {
	_, _, err := ResolveProvider("my-alias@openai")
	require.Error(t, err)
	assert.Contains(t, err.Error(), ProviderClaude)
	assert.Contains(t, err.Error(), ProviderCodex,
		"error 要列出合法取值，否则用户不知道该填什么")
}

func TestResolveProvider_UnclassifiableErrorMentionsOverrideSyntax(t *testing.T) {
	_, _, err := ResolveProvider("my-alias")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "@",
		"error 要提示 模型名@provider 的出路，否则 alias 模型无从配置")
}

func TestLoad_RejectsUnclassifiableModel(t *testing.T) {
	y := replaceFirst(minimalYAML,
		"default_models: [claude-opus-5-5]",
		"default_models: [gemini-2-pro]")
	_, err := Load(writeTempYAML(t, y))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gemini-2-pro")
	assert.Contains(t, err.Error(), "tier1", "error 要点明是哪个 tier 的配置有问题")
}

func TestLoad_AcceptsProviderOverrideInModels(t *testing.T) {
	y := replaceFirst(minimalYAML,
		"default_models: [claude-opus-5-5]",
		"default_models: [my-alias@codex]")
	got, err := Load(writeTempYAML(t, y))
	require.NoError(t, err)
	assert.Equal(t, []string{"my-alias@codex"}, got.DefaultModels,
		"配置里保留原始写法，归类在使用时做")
}

func TestLoad_AcceptsAllFourProductionModels(t *testing.T) {
	// 守住用户定的四个模型都能通过校验——两类各两个。
	y := replaceFirst(minimalYAML,
		"default_models: [claude-opus-5-5]",
		"default_models: [claude-opus-5-5, claude-sonnet-5-5, gpt-6.1-sol, gpt-6-astra]")
	got, err := Load(writeTempYAML(t, y))
	require.NoError(t, err)
	require.Len(t, got.DefaultModels, 4)

	wantProviders := map[string]string{
		"claude-opus-5-5":   ProviderClaude,
		"claude-sonnet-5-5": ProviderClaude,
		"gpt-6.1-sol":       ProviderCodex,
		"gpt-6-astra":       ProviderCodex,
	}
	for model, want := range wantProviders {
		provider, _, err := ResolveProvider(model)
		require.NoError(t, err, "模型 %s 应当可归类", model)
		assert.Equal(t, want, provider, "模型 %s 的 provider", model)
	}
}
