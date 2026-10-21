package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// groupsYAMLTemplate 是带分组结构的可用性配置。两个档位、三个分组，
// 足以覆盖「同模型跨分组」「档位级 cron 覆盖」「分组归属校验」三类断言。
//
// sk 用假值：这些测试不发请求，只验配置解析与校验。
const groupsYAMLTemplate = `
target_url: https://api.lingmiaoai.com
cctest:
  api_key: cct-test
  base_url: https://cctest.ai
  poll_interval: 3s
  task_timeout: 15m
  max_retries: 2
schedule:
  shallow: {cron: "0 */4 * * *", attribution_only: true, enabled: true}
  deep: {cron: "0 3 * * *", check_token_usage: true, enabled: true}
  concurrency: 1
default_models: [claude-opus-5-5]
availability:
  base_url: https://zyapi.xmsxb.com
  enabled: true
  cron: "*/15 * * * *"
  probe_timeout: 90s
  concurrency: 16
  fail_threshold: 2
  recover_threshold: 2
  retention_days: 30
%s
tiers:
  - id: tier1
    name: 1 档
    sk: sk-quality-tier1
    models: [gpt-6.1-sol]
  - id: tier2
    name: 2 档
    sk: sk-quality-tier2
    models: [gpt-6.1-sol]
public:
  enabled: true
  retention_days: 90
`

// defaultGroupsBlock 是三个合法分组。tier1-g1 与 tier1-g2 共享模型
// claude-opus-4-6，这正是加 group 维度要解决的情形。
const defaultGroupsBlock = `  tier_cron:
    tier2: "*/30 * * * *"
  groups:
    - id: tier1-g1
      tier: tier1
      name: 最新模型尝鲜测试
      sk: sk-avail-t1g1
      models: [claude-opus-4-6, gpt-6.1-sol]
    - id: tier1-g2
      tier: tier1
      name: 1-Claude专属1-AWS直连
      sk: sk-avail-t1g2
      models: [claude-opus-4-6]
    - id: tier2-g1
      tier: tier2
      name: 1-Claude专属2-CC专用
      sk: sk-avail-t2g1
      client_profile: claude_code
      models: [claude-haiku-4-5]`

func groupsYAML(t *testing.T, groupsBlock string) string {
	t.Helper()
	return writeTempYAML(t, replaceOnce(groupsYAMLTemplate, "%s", groupsBlock))
}

// loadGroups 加载默认三分组配置。
func loadGroups(t *testing.T) *Config {
	t.Helper()
	cfg, err := Load(groupsYAML(t, defaultGroupsBlock))
	require.NoError(t, err)
	return cfg
}

func TestAvailability_BaseURLRequired(t *testing.T) {
	// Review Focus 1：缺 base_url 必须启动失败，不得回落 target_url。
	// 回落的后果是对着 lingmiaoai 报告 zyapi 的可用率，而那种错误在
	// 看板上完全看不出来。
	body := replaceOnce(groupsYAMLTemplate, "  base_url: https://zyapi.xmsxb.com\n", "")
	_, err := Load(writeTempYAML(t, replaceOnce(body, "%s", defaultGroupsBlock)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "base_url")
	// 反向断言：错误信息不得暗示用了质量侧站点作为回落
	assert.NotContains(t, err.Error(), "lingmiaoai")
}

func TestAvailability_BaseURLIsSeparateFromTargetURL(t *testing.T) {
	cfg := loadGroups(t)
	assert.Equal(t, "https://api.lingmiaoai.com", cfg.TargetURL,
		"质量检测仍走 lingmiaoai")
	assert.Equal(t, "https://zyapi.xmsxb.com", cfg.Availability.BaseURL,
		"可用性走独立站点")
	assert.NotEqual(t, cfg.TargetURL, cfg.Availability.BaseURL)
}

func TestAvailability_DisabledDoesNotRequireBaseURL(t *testing.T) {
	// 停用时不发探针，没有"回落到错误站点"的危险。强制配一个用不到的
	// 地址只会让关掉可用性变麻烦。
	body := replaceOnce(groupsYAMLTemplate, "  base_url: https://zyapi.xmsxb.com\n", "")
	body = replaceOnce(body, "  enabled: true", "  enabled: false")
	cfg, err := Load(writeTempYAML(t, replaceOnce(body, "%s", "  groups: []")))
	require.NoError(t, err)
	assert.Empty(t, cfg.Availability.BaseURL)
}

func TestAvailability_EnablingWithoutBaseURLIsRejected(t *testing.T) {
	// 上一条把 base_url 校验放到 Enabled 之后，这条守住它的代价：
	// 从配置页打开开关时必须重跑校验，否则「停用时不校验」就变成了
	// 一条绕过 Review Focus 1 的后门。
	body := replaceOnce(groupsYAMLTemplate, "  base_url: https://zyapi.xmsxb.com\n", "")
	body = replaceOnce(body, "  enabled: false", "  enabled: false")
	path := writeTempYAML(t, replaceOnce(
		replaceOnce(body, "  enabled: true", "  enabled: false"), "%s", "  groups: []"))
	base, err := Load(path)
	require.NoError(t, err)

	on := true
	_, err = ApplyOverride(base, &Override{AvailEnabled: &on})
	require.Error(t, err, "打开开关而没有 base_url 必须被拒")
	assert.Contains(t, err.Error(), "base_url")
}

func TestAvailability_BaseURLMustBeValidURL(t *testing.T) {
	body := replaceOnce(groupsYAMLTemplate,
		"base_url: https://zyapi.xmsxb.com", "base_url: not-a-url")
	_, err := Load(writeTempYAML(t, replaceOnce(body, "%s", defaultGroupsBlock)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "base_url")
}

func TestGroups_Parsed(t *testing.T) {
	cfg := loadGroups(t)
	require.Len(t, cfg.Availability.Groups, 3)

	g := cfg.Availability.Groups[0]
	assert.Equal(t, "tier1-g1", g.ID)
	assert.Equal(t, "tier1", g.Tier)
	assert.Equal(t, "最新模型尝鲜测试", g.Name)
	assert.Equal(t, "sk-avail-t1g1", g.SK)
	assert.Equal(t, []string{"claude-opus-4-6", "gpt-6.1-sol"}, g.Models)
	assert.Equal(t, ClientProfileNone, g.ClientProfile)

	assert.Equal(t, ClientProfileClaudeCode, cfg.Availability.Groups[2].ClientProfile)
}

func TestGroups_SameModelInTwoGroups(t *testing.T) {
	// 加 group 维度的全部理由：同一个模型在不同分组里绑不同上游渠道，
	// 可用性彼此独立。配置层必须允许重复出现。
	cfg := loadGroups(t)
	var holders []string
	for _, g := range cfg.Availability.Groups {
		for _, m := range g.Models {
			if m == "claude-opus-4-6" {
				holders = append(holders, g.ID)
			}
		}
	}
	assert.Equal(t, []string{"tier1-g1", "tier1-g2"}, holders)
}

func TestGroups_Validation(t *testing.T) {
	// 每条都点名出错的字段：配置错误的诊断成本全在错误信息里。
	tests := []struct {
		name    string
		block   string
		wantErr string
	}{
		{
			name: "id 重复",
			block: `  groups:
    - {id: tier1-g1, tier: tier1, name: A, sk: sk-a, models: [gpt-6.1-sol]}
    - {id: tier1-g1, tier: tier1, name: B, sk: sk-b, models: [gpt-6.1-sol]}`,
			wantErr: "重复",
		},
		{
			name: "id 含非法字符",
			block: `  groups:
    - {id: Tier1_G1, tier: tier1, name: A, sk: sk-a, models: [gpt-6.1-sol]}`,
			wantErr: "id",
		},
		{
			name: "id 为空",
			block: `  groups:
    - {id: "", tier: tier1, name: A, sk: sk-a, models: [gpt-6.1-sol]}`,
			wantErr: "id",
		},
		{
			name: "tier 指向不存在的档位",
			block: `  groups:
    - {id: tier9-g1, tier: tier9, name: A, sk: sk-a, models: [gpt-6.1-sol]}`,
			wantErr: "tier9",
		},
		{
			name: "sk 为空",
			block: `  groups:
    - {id: tier1-g1, tier: tier1, name: A, sk: "", models: [gpt-6.1-sol]}`,
			wantErr: "sk",
		},
		{
			name: "client_profile 非法取值",
			block: `  groups:
    - {id: tier1-g1, tier: tier1, name: A, sk: sk-a, client_profile: bogus, models: [gpt-6.1-sol]}`,
			wantErr: "client_profile",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(groupsYAML(t, tc.block))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestGroups_EmptyModelsAllowed(t *testing.T) {
	// 与质量侧 models 清空被拒相反：可用性清单为空是「该分组暂不检测」的
	// 明确意图。不要「顺手统一」这两边。
	block := `  groups:
    - {id: tier1-g1, tier: tier1, name: A, sk: sk-a, models: []}`
	cfg, err := Load(groupsYAML(t, block))
	require.NoError(t, err)
	assert.Empty(t, cfg.Availability.Groups[0].Models)
}

func TestGroups_NoGroupsAllowedWhenDisabled(t *testing.T) {
	// 可用性停用时不该因为没配分组而拒绝启动。
	body := replaceOnce(groupsYAMLTemplate, "  enabled: true", "  enabled: false")
	cfg, err := Load(writeTempYAML(t, replaceOnce(body, "%s", "  groups: []")))
	require.NoError(t, err)
	assert.Empty(t, cfg.Availability.Groups)
}

func TestEffectiveAvailabilityCron_TierOverrideThenFallback(t *testing.T) {
	cfg := loadGroups(t)
	assert.Equal(t, "*/30 * * * *", cfg.EffectiveAvailabilityCron("tier2"),
		"tier_cron 里配了 tier2")
	assert.Equal(t, "*/15 * * * *", cfg.EffectiveAvailabilityCron("tier1"),
		"没配的档位回落全局 cron")
	assert.Equal(t, "*/15 * * * *", cfg.EffectiveAvailabilityCron("nonexistent"))
}

func TestGroupsByTier(t *testing.T) {
	cfg := loadGroups(t)
	t1 := cfg.GroupsByTier("tier1")
	require.Len(t, t1, 2)
	assert.Equal(t, "tier1-g1", t1[0].ID)
	assert.Equal(t, "tier1-g2", t1[1].ID)

	assert.Len(t, cfg.GroupsByTier("tier2"), 1)
	assert.Empty(t, cfg.GroupsByTier("tier9"))
}

func TestGroups_ProbeTimeoutVersusInterval(t *testing.T) {
	// 沿用既有校验语义，但判据改为按分组所属档位的生效 cron。
	// 超时 >= 间隔会让上一轮未回下一轮已到，表现为探针堆积而非故障。
	body := replaceOnce(groupsYAMLTemplate, "probe_timeout: 90s", "probe_timeout: 20m")
	_, err := Load(writeTempYAML(t, replaceOnce(body, "%s", defaultGroupsBlock)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "probe_timeout")
}

func TestGroups_EmptyModelsSkipsTimeoutCheck(t *testing.T) {
	// 没有模型的分组不会被派发，其节奏与超时的关系无意义——
	// 沿用既有 continue 语义，否则一个空分组会凭空阻断启动。
	body := replaceOnce(groupsYAMLTemplate, "probe_timeout: 90s", "probe_timeout: 20m")
	block := `  groups:
    - {id: tier1-g1, tier: tier1, name: A, sk: sk-a, models: []}`
	cfg, err := Load(writeTempYAML(t, replaceOnce(body, "%s", block)))
	require.NoError(t, err)
	assert.Empty(t, cfg.Availability.Groups[0].Models)
}

func TestGroups_SKExpandsFromEnv(t *testing.T) {
	// sk 走 ${VAR} 占位符，与档位 sk 同一机制。
	t.Setenv("CCP_TEST_AVAIL_SK", "sk-from-env")
	block := `  groups:
    - {id: tier1-g1, tier: tier1, name: A, sk: "${CCP_TEST_AVAIL_SK}", models: [gpt-6.1-sol]}`
	cfg, err := Load(groupsYAML(t, block))
	require.NoError(t, err)
	assert.Equal(t, "sk-from-env", cfg.Availability.Groups[0].SK)
}

func TestGroups_MissingEnvIsAnError(t *testing.T) {
	// 占位符指向不存在的变量时必须报错而非留着字面量去发请求——
	// 后者会把一次配置遗漏变成该分组的持续 401。
	block := `  groups:
    - {id: tier1-g1, tier: tier1, name: A, sk: "${CCP_DEFINITELY_UNSET_VAR}", models: [gpt-6.1-sol]}`
	_, err := Load(groupsYAML(t, block))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CCP_DEFINITELY_UNSET_VAR")
}

func TestGroups_CloneIsolatesModels(t *testing.T) {
	// settings 热换配置靠快照，分组清单必须深拷贝，否则运行时覆盖会
	// 写回 yaml 基线——下一次「恢复初值」就恢复不出真正的初值。
	cfg := loadGroups(t)
	cp := cfg.clone()
	cp.Availability.Groups[0].Models[0] = "mutated"
	assert.Equal(t, "claude-opus-4-6", cfg.Availability.Groups[0].Models[0])
}

func TestGroups_CloneIsolatesGroupSlice(t *testing.T) {
	// 连分组列表本身也要拷贝：覆盖可能改某个分组的 models 指针。
	cfg := loadGroups(t)
	cp := cfg.clone()
	cp.Availability.Groups[0].Models = []string{"replaced"}
	assert.Equal(t, []string{"claude-opus-4-6", "gpt-6.1-sol"},
		cfg.Availability.Groups[0].Models)
}

func TestOverride_LegacyTierAvailabilityKeysAreRejected(t *testing.T) {
	// 回归（final review Finding 5）：库里可能存着改造前的 revision，
	// 带 availability_models / availability_cron 两个档位级键。
	//
	// 那两个字段已从 Config 移除，若 Override 上还留着 JSON 标签，旧
	// revision 会**解析成功并被静默丢弃**——运维升级后发现自己配的档位
	// 节奏没了，而页面上一切正常、日志里一个字都没有。
	//
	// 这正是 applyTierOverrides/applyGroupOverrides 对孤儿 id 特意要报错
	// 的那一类失效（"留着它只会在真发起探针时才炸"）。
	for _, payload := range []string{
		`{"tiers":{"tier1":{"availability_models":["gpt-6.1-sol"]}}}`,
		`{"tiers":{"tier1":{"availability_cron":"*/30 * * * *"}}}`,
	} {
		ov, err := ParseOverride(payload)
		require.NoError(t, err, "解析本身不该失败——未知键是合法 JSON")
		require.NotNil(t, ov)

		_, err = ApplyOverride(minimalGroupsConfig(t), ov)
		require.Error(t, err, "payload=%s 必须被拒而非静默丢弃", payload)
		assert.Contains(t, err.Error(), "avail_",
			"错误要指出新键名，否则运维不知道该改成什么")
	}
}

// minimalGroupsConfig 加载一份带分组的最小配置。
func minimalGroupsConfig(t *testing.T) *Config {
	t.Helper()
	return loadGroups(t)
}
