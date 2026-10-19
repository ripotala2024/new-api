package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// baseConfig 返回一份合法的基线配置，各测试在其上叠加覆盖项。
func baseConfig(t *testing.T) *Config {
	t.Helper()
	cfg, err := Load(writeTempYAML(t, minimalYAML))
	require.NoError(t, err)
	return cfg
}

func TestApplyOverride_NilOverrideKeepsBase(t *testing.T) {
	base := baseConfig(t)

	got, err := ApplyOverride(base, nil)
	require.NoError(t, err)
	assert.Equal(t, base.Tiers[0].Cron, got.Tiers[0].Cron)
	assert.Equal(t, base.Public.RetentionDays, got.Public.RetentionDays)
}

func TestApplyOverride_ReplacesTierCronAndModels(t *testing.T) {
	base := baseConfig(t)

	ov := &Override{
		Tiers: map[string]TierOverride{
			"tier1": {
				Cron:   strPtr("0 */6 * * *"),
				Models: &[]string{"claude-sonnet-5-5", "gpt-6.1-sol"},
			},
		},
	}

	got, err := ApplyOverride(base, ov)
	require.NoError(t, err)
	assert.Equal(t, "0 */6 * * *", got.Tiers[0].Cron)
	assert.Equal(t, []string{"claude-sonnet-5-5", "gpt-6.1-sol"}, got.Tiers[0].Models)

	// 基线不可被改动：快照层依赖"base 永远是 yaml 原样"来渲染
	// "yaml 初值 X / 当前 Y"，base 被就地改掉的话这个对比就失真了。
	assert.Equal(t, "", base.Tiers[0].Cron, "ApplyOverride 不得就地修改 base")
	assert.Nil(t, base.Tiers[0].Models)
}

// sk 是密钥，只能来自 env。覆盖项里带 sk 必须被拒绝而非静默忽略——
// 静默忽略会让"我在页面上填了 sk"变成一个查不出来的失效操作。
func TestApplyOverride_RejectsUnknownTier(t *testing.T) {
	base := baseConfig(t)

	ov := &Override{
		Tiers: map[string]TierOverride{"tier-ghost": {Cron: strPtr("0 1 * * *")}},
	}

	_, err := ApplyOverride(base, ov)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tier-ghost")
}

func TestApplyOverride_ValidatesCron(t *testing.T) {
	base := baseConfig(t)

	ov := &Override{Tiers: map[string]TierOverride{"tier1": {Cron: strPtr("不是 cron")}}}

	_, err := ApplyOverride(base, ov)
	require.Error(t, err)
}

// 模型名拼错必须在保存时就拦住。放过去的代价是该档检测静默按 claude 流程
// 跑 GPT 模型（cctest 在 provider 缺失时默认 claude），结果全部失真。
func TestApplyOverride_ValidatesModelProvider(t *testing.T) {
	base := baseConfig(t)

	ov := &Override{
		Tiers: map[string]TierOverride{"tier1": {Models: &[]string{"mystery-model"}}},
	}

	_, err := ApplyOverride(base, ov)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mystery-model")
}

func TestApplyOverride_RejectsEmptyModelList(t *testing.T) {
	base := baseConfig(t)

	ov := &Override{Tiers: map[string]TierOverride{"tier1": {Models: &[]string{}}}}

	_, err := ApplyOverride(base, ov)
	require.Error(t, err, "档位清空模型等于静默停检，必须拒绝")
}

func TestApplyOverride_ReplacesScheduleAndPublic(t *testing.T) {
	base := baseConfig(t)

	ov := &Override{
		DeepCron:        strPtr("0 */8 * * *"),
		DeepEnabled:     boolPtr(false),
		CheckTokenUsage: boolPtr(true),
		RetentionDays:   intPtr(30),
		PublicEnabled:   boolPtr(false),
	}

	got, err := ApplyOverride(base, ov)
	require.NoError(t, err)
	assert.Equal(t, "0 */8 * * *", got.Schedule.Deep.Cron)
	assert.False(t, got.Schedule.Deep.Enabled)
	assert.True(t, got.Schedule.Deep.CheckTokenUsage)
	assert.Equal(t, 30, got.Public.RetentionDays)
	assert.False(t, got.Public.Enabled)
}

// 密钥与接入地址不在可覆盖范围内：改 target_url 会让改前改后的历史分数
// 不可比，而看板不会告诉你中间换过指代对象。
func TestApplyOverride_NeverTouchesSecretsOrTarget(t *testing.T) {
	base := baseConfig(t)

	got, err := ApplyOverride(base, &Override{DeepCron: strPtr("0 1 * * *")})
	require.NoError(t, err)

	assert.Equal(t, base.TargetURL, got.TargetURL)
	assert.Equal(t, base.CCTest.APIKey, got.CCTest.APIKey)
	assert.Equal(t, base.CCTest.BaseURL, got.CCTest.BaseURL)
	assert.Equal(t, base.Tiers[0].SK, got.Tiers[0].SK)
	assert.Equal(t, base.Schedule.Concurrency, got.Schedule.Concurrency)
}

// 覆盖后仍要过完整启动校验，否则能存进一份服务器下次启动会拒绝的配置。
func TestApplyOverride_ResultPassesStartupValidation(t *testing.T) {
	base := baseConfig(t)

	ov := &Override{
		DeepEnabled: boolPtr(true),
		DeepCron:    strPtr("0 */3 * * *"),
		Tiers: map[string]TierOverride{
			"tier1": {Models: &[]string{"gpt-6.1-sol"}},
		},
	}

	got, err := ApplyOverride(base, ov)
	require.NoError(t, err)
	require.NoError(t, got.validate())
}

func TestApplyOverride_RejectsDuplicateModels(t *testing.T) {
	base := baseConfig(t)

	ov := &Override{
		Tiers: map[string]TierOverride{
			"tier1": {Models: &[]string{"gpt-6.1-sol", "gpt-6.1-sol"}},
		},
	}

	_, err := ApplyOverride(base, ov)
	require.Error(t, err)
}

func TestParseOverride_RoundTrip(t *testing.T) {
	ov := &Override{
		DeepCron:      strPtr("0 */5 * * *"),
		RetentionDays: intPtr(45),
		Tiers: map[string]TierOverride{
			"tier1": {Cron: strPtr("0 2 * * *"), Models: &[]string{"gpt-6-astra"}},
		},
	}

	encoded, err := ov.Encode()
	require.NoError(t, err)

	decoded, err := ParseOverride(encoded)
	require.NoError(t, err)
	assert.Equal(t, ov, decoded)
}

func TestParseOverride_EmptyPayloadIsNoOverride(t *testing.T) {
	got, err := ParseOverride("")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestParseOverride_RejectsMalformed(t *testing.T) {
	_, err := ParseOverride("{不是 json")
	require.Error(t, err)
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }
func intPtr(i int) *int       { return &i }
