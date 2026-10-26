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
  base_url: https://zyapi.example.com
  enabled: true
  cron: "not-a-cron"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "availability.cron",
		},
		{
			name: "停用时坏 cron 不阻断启动",
			body: `availability:
  base_url: https://zyapi.example.com
  enabled: false
  cron: "not-a-cron"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "",
		},
		{
			name: "档位 tier_cron 不可解析",
			body: `availability:
  base_url: https://zyapi.example.com
  enabled: true
  cron: "*/5 * * * *"
  tier_cron: {tier2: "bogus"}
  groups:
    - {id: tier2-g1, tier: tier2, name: G, sk: sk-g, models: [gpt-6.1-sol]}
tiers:
  - {id: tier2, name: "2 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "tier2",
		},
		{
			name: "档位无 tier_cron 合法（回落兜底）",
			body: `availability:
  base_url: https://zyapi.example.com
  enabled: true
  cron: "*/5 * * * *"
  groups:
    - {id: tier1-g1, tier: tier1, name: G, sk: sk-g, models: [gpt-6.1-sol]}
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "",
		},
		{
			name: "分组模型归类不出 provider 也合法（三路分流，见契约 §2.3）",
			body: `availability:
  base_url: https://zyapi.example.com
  enabled: true
  cron: "*/5 * * * *"
  groups:
    - {id: tier1-g1, tier: tier1, name: G, sk: sk-g, models: [gemini-4-argon, qwen3-max, deepseek-v4-pro]}
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "",
		},
		{
			name: "分组模型清单含重复模型",
			body: `availability:
  base_url: https://zyapi.example.com
  enabled: true
  cron: "*/5 * * * *"
  groups:
    - {id: tier1-g1, tier: tier1, name: G, sk: sk-g, models: [gpt-6.1-sol, gpt-6.1-sol]}
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "重复",
		},
		{
			name: "分组模型清单含空模型名",
			body: `availability:
  base_url: https://zyapi.example.com
  enabled: true
  cron: "*/5 * * * *"
  groups:
    - {id: tier1-g1, tier: tier1, name: G, sk: sk-g, models: ["", gpt-6.1-sol]}
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "空模型名",
		},
		{
			name: "分组模型清单为空合法（该分组不做可用性检测）",
			body: `availability:
  base_url: https://zyapi.example.com
  enabled: true
  cron: "*/5 * * * *"
  groups:
    - {id: tier1-g1, tier: tier1, name: G, sk: sk-g, models: []}
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "",
		},
		{
			name: "fail_threshold 为 0 被拒",
			body: `availability:
  base_url: https://zyapi.example.com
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
  base_url: https://zyapi.example.com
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
  base_url: https://zyapi.example.com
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
  base_url: https://zyapi.example.com
  enabled: true
  cron: "*/5 * * * *"
  probe_timeout: 10m
  groups:
    - {id: tier3-g1, tier: tier3, name: G, sk: sk-g, models: [gpt-6.1-sol]}
tiers:
  - {id: tier3, name: "3 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
			wantErrContains: "tier3",
		},
		{
			name: "probe_timeout 小于间隔则通过",
			body: `availability:
  base_url: https://zyapi.example.com
  enabled: true
  cron: "*/5 * * * *"
  probe_timeout: 30s
  groups:
    - {id: tier1-g1, tier: tier1, name: G, sk: sk-g, models: [gpt-6.1-sol]}
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`,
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

// 可用性目标站与质量目标站用两个独立变量：共用一个会让换其中一个时
// 静默把另一个也换掉，而"探针打到了错误的站"在看板上看不出来。
func TestAvailabilityExpandsBaseURLPlaceholder(t *testing.T) {
	t.Setenv("CCP_TARGET_URL", "https://quality.example.com")
	t.Setenv("CCP_AVAIL_BASE_URL", "https://avail.example.com")
	cfg, err := Load(availYAML(t, `availability:
  base_url: ${CCP_AVAIL_BASE_URL}
  enabled: true
  cron: "0 */1 * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`))
	require.NoError(t, err)
	assert.Equal(t, "https://avail.example.com", cfg.Availability.BaseURL)
	assert.Equal(t, "https://api.example.com", cfg.TargetURL,
		"质量侧目标站不受可用性变量影响")
}

func TestAvailabilityRejectsMissingBaseURLEnvVarWhenEnabled(t *testing.T) {
	_, err := Load(availYAML(t, `availability:
  base_url: ${CCP_AVAIL_BASE_URL_NOPE}
  enabled: true
  cron: "0 */1 * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CCP_AVAIL_BASE_URL_NOPE",
		"必须点名缺失的变量，否则只看到「base_url 不能为空」")
}

// 停用时容许变量缺失：关掉可用性后 env 变量常一并回收，强制保留一个
// 用不到的地址只会让「关掉」变麻烦。且必须置空而非留下字面占位符——
// 后者会被当成一个缺主机名的地址，把排查方向带到语法上。
func TestAvailabilityDisabledToleratesMissingBaseURLEnvVar(t *testing.T) {
	cfg, err := Load(availYAML(t, `availability:
  base_url: ${CCP_AVAIL_BASE_URL_NOPE}
  enabled: false
  cron: "0 */1 * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`))
	require.NoError(t, err)
	assert.Empty(t, cfg.Availability.BaseURL)
}

// 停用期间攒下的空 base_url，在页面上重新打开开关的那一刻就要被拒，
// 而不是等第一轮探针打到一个空地址。
func TestAvailabilityReenableRejectsEmptyBaseURL(t *testing.T) {
	cfg, err := Load(availYAML(t, `availability:
  base_url: ${CCP_AVAIL_BASE_URL_NOPE}
  enabled: false
  cron: "0 */1 * * *"
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`))
	require.NoError(t, err)

	on := true
	_, err = ApplyOverride(cfg, &Override{AvailEnabled: &on})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "base_url")
}

func TestAvailabilityDefaults(t *testing.T) {
	// 省略全部可选字段，只给必填的 cron。
	cfg, err := Load(availYAML(t, `availability:
  base_url: https://zyapi.example.com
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
  base_url: https://zyapi.example.com
  enabled: true
  cron: "0 */1 * * *"
  retention_days: 0
tiers:
  - {id: tier1, name: "1 档", sk: "sk-x", models: [gpt-6.1-sol]}`))
	require.NoError(t, err)
	assert.Equal(t, 0, cfg.Availability.EffectiveRetentionDays())
}
