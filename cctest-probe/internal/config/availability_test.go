package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// availYAML 在 minimalYAML 基础上加可用性块，各测试替换 %s 处。
// 单档 tier1 只配 gpt-6.1-sol，避免模型清单干扰可用性字段的校验。
const availYAMLTemplate = `
target_url: https://api.example.com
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
%s
public:
  enabled: true
  retention_days: 90
`

func availYAML(t *testing.T, body string) string {
	t.Helper()
	return writeTempYAML(t, replaceOnce(availYAMLTemplate, "%s", body))
}

// replaceOnce 避免引入 fmt.Sprintf 时 yaml 里的 % 被当成格式符。
func replaceOnce(s, old, new string) string {
	for i := 0; i+len(old) <= len(s); i++ {
		if s[i:i+len(old)] == old {
			return s[:i] + new + s[i+len(old):]
		}
	}
	return s
}

func TestAvailabilityValidation(t *testing.T) {
	cases := []struct {
		name            string
		body            string
		wantErrContains string
	}{
		{
			name: "enabled 但 cron 不可解析",
			body: `availability:
  enabled: true
  cron: "not-a-cron"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "availability.cron",
		},
		{
			name: "停用时坏 cron 不阻断启动",
			body: `availability:
  enabled: false
  cron: "not-a-cron"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "",
		},
		{
			name: "档位 availability_cron 不可解析",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
tiers:
  - {id: tier2, name: "2 档", sk: "sk-x", models: [gpt-6.1-sol], availability_models: [gpt-6.1-sol], availability_cron: "bogus"}`,
			wantErrContains: "tier2",
		},
		{
			name: "档位 availability_cron 为空合法（回落兜底）",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol], availability_models: [gpt-6.1-sol]}`,
			wantErrContains: "",
		},
		{
			name: "availability_models 含无法归类的模型名",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol], availability_models: [weird-model-xyz]}`,
			wantErrContains: "tier1",
		},
		{
			name: "availability_models 含重复模型",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol], availability_models: [gpt-6.1-sol, gpt-6.1-sol]}`,
			wantErrContains: "重复",
		},
		{
			name: "availability_models 含空模型名",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol], availability_models: ["", gpt-6.1-sol]}`,
			wantErrContains: "空模型名",
		},
		{
			name: "availability_models 为空合法（该档不做可用性检测）",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol], availability_models: []}`,
			wantErrContains: "",
		},
		{
			name: "fail_threshold 为 0 被拒",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
  fail_threshold: 0
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "fail_threshold",
		},
		{
			name: "recover_threshold 为 0 被拒",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
  recover_threshold: 0
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "recover_threshold",
		},
		{
			name: "probe_timeout 为负被拒",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
  probe_timeout: -1s
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "probe_timeout",
		},
		{
			name: "probe_timeout 不小于该档 cron 最小间隔被拒",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
  probe_timeout: 10m
tiers:
  - {id: tier3, name: "3 档", sk: "sk-x", models: [gpt-6.1-sol], availability_models: [gpt-6.1-sol]}`,
			wantErrContains: "tier3",
		},
		{
			name: "probe_timeout 小于间隔则通过",
			body: `availability:
  enabled: true
  cron: "*/5 * * * *"
  probe_timeout: 30s
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol], availability_models: [gpt-6.1-sol]}`,
			wantErrContains: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(availYAML(t, tc.body))
			if tc.wantErrContains == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErrContains)
		})
	}
}

func TestAvailabilityDefaults(t *testing.T) {
	// 省略全部可选字段，只给必填的 cron。
	cfg, err := Load(availYAML(t, `availability:
  enabled: true
  cron: "0 */1 * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`))
	require.NoError(t, err)

	assert.Equal(t, 30*time.Second, cfg.Availability.ProbeTimeout)
	assert.Equal(t, 2, cfg.Availability.EffectiveFailThreshold())
	assert.Equal(t, 2, cfg.Availability.EffectiveRecoverThreshold())
	assert.Equal(t, 30, cfg.Availability.EffectiveRetentionDays())
	assert.Equal(t, 4, cfg.Availability.Concurrency)
}

func TestAvailabilityRetentionZeroMeansNoCleanup(t *testing.T) {
	// 0 是「不清理」的明确意图，不该被默认值覆盖掉。
	// 与 probe_timeout 等字段的默认值语义不同，故单独一条。
	cfg, err := Load(availYAML(t, `availability:
  enabled: true
  cron: "0 */1 * * *"
  retention_days: 0
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`))
	require.NoError(t, err)
	assert.Equal(t, 0, cfg.Availability.EffectiveRetentionDays())
}

func TestEffectiveAvailabilityModels_NoFallback(t *testing.T) {
	// 关键行为：可用性清单为空就是空，**不回落** Models 或 DefaultModels。
	// 回落意味着管理员清空后探针仍按质量清单跑，而页面显示为空。
	tier := Tier{
		ID:                 "tier1",
		Models:             []string{"claude-opus-5-5"},
		AvailabilityModels: nil,
	}
	assert.Empty(t, tier.EffectiveAvailabilityModels())

	tier.AvailabilityModels = []string{"gpt-6.1-sol"}
	assert.Equal(t, []string{"gpt-6.1-sol"}, tier.EffectiveAvailabilityModels())
}

func TestEffectiveAvailabilityCron_FallsBackToGlobal(t *testing.T) {
	tier := Tier{ID: "tier1"}
	assert.Equal(t, "*/5 * * * *", tier.EffectiveAvailabilityCron("*/5 * * * *"))

	tier.AvailabilityCron = "*/10 * * * *"
	assert.Equal(t, "*/10 * * * *", tier.EffectiveAvailabilityCron("*/5 * * * *"))

	// 只有空白的也算空，回落。
	tier.AvailabilityCron = "   "
	assert.Equal(t, "*/5 * * * *", tier.EffectiveAvailabilityCron("*/5 * * * *"))
}

func TestAvailabilityCloneIsolatesModels(t *testing.T) {
	// clone 必须真拷贝 AvailabilityModels，否则覆盖会写回基线。
	base := &Config{
		Tiers: []Tier{{ID: "tier1", AvailabilityModels: []string{"gpt-6.1-sol"}}},
	}
	cp := base.clone()
	cp.Tiers[0].AvailabilityModels[0] = "mutated"
	assert.Equal(t, "gpt-6.1-sol", base.Tiers[0].AvailabilityModels[0])
}
