package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// minimalYAML 是一份校验能通过的最小配置，各测试在其上做单点改动。
// 用 %s 占位 tiers 段，便于测试档位相关的校验分支。
const minimalYAML = `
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
tiers:
  - {id: tier1, name: "1 档", sk: "sk-inline"}
public:
  enabled: true
  retention_days: 90
`

func writeTempYAML(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probe.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestLoad_ParsesAllSections(t *testing.T) {
	got, err := Load(writeTempYAML(t, minimalYAML))
	require.NoError(t, err)

	assert.Equal(t, "https://api.example.com", got.TargetURL)
	assert.Equal(t, "cct-test", got.CCTest.APIKey)
	assert.Equal(t, "https://cctest.ai", got.CCTest.BaseURL)
	assert.Equal(t, 3*time.Second, got.CCTest.PollInterval)
	assert.Equal(t, 15*time.Minute, got.CCTest.TaskTimeout)
	assert.Equal(t, 2, got.CCTest.MaxRetries)

	assert.Equal(t, "0 */4 * * *", got.Schedule.Shallow.Cron)
	assert.True(t, got.Schedule.Shallow.AttributionOnly)
	assert.True(t, got.Schedule.Shallow.Enabled)
	assert.Equal(t, "0 3 * * *", got.Schedule.Deep.Cron)
	assert.True(t, got.Schedule.Deep.CheckTokenUsage)
	assert.Equal(t, 1, got.Schedule.Concurrency)

	assert.Equal(t, []string{"claude-opus-5-5"}, got.DefaultModels)
	require.Len(t, got.Tiers, 1)
	assert.Equal(t, "tier1", got.Tiers[0].ID)
	assert.Equal(t, "1 档", got.Tiers[0].Name)

	assert.True(t, got.Public.Enabled)
	assert.Equal(t, 90, got.Public.RetentionDays)
}

func TestLoad_ExpandsEnvPlaceholder(t *testing.T) {
	t.Setenv("CCP_SK_TIER1", "sk-from-env")
	y := `
target_url: https://api.example.com
cctest:
  api_key: cct-test
schedule:
  shallow: {cron: "0 */4 * * *", attribution_only: true, enabled: true}
  deep: {cron: "0 3 * * *", check_token_usage: true, enabled: true}
  concurrency: 1
default_models: [claude-opus-5-5]
tiers:
  - {id: tier1, name: "1 档", sk: "${CCP_SK_TIER1}"}
`
	got, err := Load(writeTempYAML(t, y))
	require.NoError(t, err)
	assert.Equal(t, "sk-from-env", got.Tiers[0].SK)
}

func TestLoad_ExpandsAPIKeyPlaceholder(t *testing.T) {
	t.Setenv("CCP_CCTEST_KEY", "cct-from-env")
	got, err := Load(writeTempYAML(t,
		replaceFirst(minimalYAML, "api_key: cct-test", "api_key: ${CCP_CCTEST_KEY}")))
	require.NoError(t, err)
	assert.Equal(t, "cct-from-env", got.CCTest.APIKey)
}

// 目标站走 env 是为了让同一份镜像能打生产站与联调站。展开后仍要过
// validateTargetURL——否则一个拼错的变量值会一路带到真实请求上。
func TestLoad_ExpandsTargetURLPlaceholder(t *testing.T) {
	t.Setenv("CCP_TARGET_URL", "https://from-env.example.com")
	got, err := Load(writeTempYAML(t,
		replaceFirst(minimalYAML, "target_url: https://api.example.com", "target_url: ${CCP_TARGET_URL}")))
	require.NoError(t, err)
	assert.Equal(t, "https://from-env.example.com", got.TargetURL)
}

func TestLoad_RejectsMissingTargetURLEnvVar(t *testing.T) {
	y := replaceFirst(minimalYAML, "target_url: https://api.example.com", "target_url: ${CCP_TARGET_URL_NOPE}")
	_, err := Load(writeTempYAML(t, y))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CCP_TARGET_URL_NOPE",
		"必须点名缺失的变量，否则只看到「target_url 不能为空」而不知该设哪个")
}

// 展开后的值照样要过校验：env 里填了个非 URL 的值，启动就该停住。
func TestLoad_RejectsInvalidTargetURLFromEnv(t *testing.T) {
	t.Setenv("CCP_TARGET_URL", "not-a-url")
	y := replaceFirst(minimalYAML, "target_url: https://api.example.com", "target_url: ${CCP_TARGET_URL}")
	_, err := Load(writeTempYAML(t, y))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "target_url")
}

func TestLoad_InlineSKAlsoWorks(t *testing.T) {
	got, err := Load(writeTempYAML(t, minimalYAML))
	require.NoError(t, err)
	assert.Equal(t, "sk-inline", got.Tiers[0].SK)
}

func TestLoad_RejectsMissingEnvVar(t *testing.T) {
	y := replaceFirst(minimalYAML, `sk: "sk-inline"`, `sk: "${CCP_SK_NOPE}"`)
	_, err := Load(writeTempYAML(t, y))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CCP_SK_NOPE",
		"error 必须点名缺失的变量，否则用户不知道该设哪个")
}

func TestLoad_DefaultsAppliedWhenOmitted(t *testing.T) {
	// base_url / poll_interval / task_timeout / max_retries 省略时有默认值，
	// 否则零值会让轮询变成忙等（interval=0）或立刻超时（timeout=0）。
	y := `
target_url: https://api.example.com
cctest:
  api_key: cct-test
schedule:
  shallow: {cron: "0 */4 * * *", attribution_only: true, enabled: true}
  deep: {cron: "0 3 * * *", check_token_usage: true, enabled: true}
default_models: [claude-opus-5-5]
tiers:
  - {id: tier1, name: "1 档", sk: "sk-inline"}
`
	got, err := Load(writeTempYAML(t, y))
	require.NoError(t, err)
	assert.Equal(t, "https://cctest.ai", got.CCTest.BaseURL)
	assert.Positive(t, got.CCTest.PollInterval)
	assert.Positive(t, got.CCTest.TaskTimeout)
	assert.GreaterOrEqual(t, got.Schedule.Concurrency, 1,
		"并发度为 0 会让调度器永远拿不到令牌")
}

func TestLoad_ValidationFailures(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(string) string
		wantMsg string
	}{
		{
			name:    "空 target_url",
			mutate:  func(y string) string { return replaceFirst(y, "target_url: https://api.example.com", `target_url: ""`) },
			wantMsg: "target_url",
		},
		{
			name:    "target_url 非法",
			mutate:  func(y string) string { return replaceFirst(y, "https://api.example.com", "not-a-url") },
			wantMsg: "target_url",
		},
		{
			name:    "api_key 不以 cct- 开头",
			mutate:  func(y string) string { return replaceFirst(y, "api_key: cct-test", "api_key: wrong-prefix") },
			wantMsg: "cct-",
		},
		{
			name:    "api_key 为空",
			mutate:  func(y string) string { return replaceFirst(y, "api_key: cct-test", `api_key: ""`) },
			wantMsg: "api_key",
		},
		{
			name: "tier id 重复",
			mutate: func(y string) string {
				return replaceFirst(y, `  - {id: tier1, name: "1 档", sk: "sk-inline"}`,
					"  - {id: tier1, name: \"1 档\", sk: \"sk-inline\"}\n  - {id: tier1, name: \"重复\", sk: \"sk-x\"}")
			},
			wantMsg: "tier1",
		},
		{
			name:    "tier sk 为空",
			mutate:  func(y string) string { return replaceFirst(y, `sk: "sk-inline"`, `sk: ""`) },
			wantMsg: "sk",
		},
		{
			name:    "tier id 为空",
			mutate:  func(y string) string { return replaceFirst(y, "id: tier1", `id: ""`) },
			wantMsg: "id",
		},
		{
			name: "生效模型集合为空",
			mutate: func(y string) string {
				return replaceFirst(y, "default_models: [claude-opus-5-5]", "default_models: []")
			},
			wantMsg: "模型",
		},
		{
			name: "同 tier 内模型重复",
			mutate: func(y string) string {
				return replaceFirst(y, `tiers:
  - {id: tier1, name: "1 档", sk: "sk-inline"}`,
					`tiers:
  - id: tier1
    name: "1 档"
    sk: "sk-inline"
    models: [claude-opus-5-5, claude-opus-5-5]`)
			},
			wantMsg: "重复",
		},
		{
			name:    "无 tiers",
			mutate:  func(y string) string { return replaceFirst(y, `tiers:`, `tiers_unused:`) },
			wantMsg: "tier",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeTempYAML(t, tc.mutate(minimalYAML)))
			require.Error(t, err, "该配置应当被拒绝")
			assert.Contains(t, err.Error(), tc.wantMsg)
		})
	}
}

func TestLoad_RejectsInvalidCron(t *testing.T) {
	y := replaceFirst(minimalYAML, `cron: "0 3 * * *"`, `cron: "0 25 * * *"`)
	_, err := Load(writeTempYAML(t, y))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "schedule.deep")
}

func TestLoad_RejectsInvalidShallowCron(t *testing.T) {
	y := replaceFirst(minimalYAML, `cron: "0 */4 * * *"`, `cron: "bad expr"`)
	_, err := Load(writeTempYAML(t, y))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "schedule.shallow")
}

func TestLoad_IgnoresCronOfDisabledRhythm(t *testing.T) {
	// 禁用的档位留着坏表达式不该阻断启动——运维临时关掉深测时
	// 不必先把 cron 改成合法值。
	y := replaceFirst(minimalYAML,
		`deep: {cron: "0 3 * * *", check_token_usage: true, enabled: true}`,
		`deep: {cron: "nonsense", check_token_usage: true, enabled: false}`)
	_, err := Load(writeTempYAML(t, y))
	require.NoError(t, err)
}

func TestLoad_RejectsUnparseableYAML(t *testing.T) {
	_, err := Load(writeTempYAML(t, "target_url: [unclosed"))
	require.Error(t, err)
}

func TestLoad_RejectsMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	require.Error(t, err)
}

func TestEffectiveModels_FallsBackToDefaults(t *testing.T) {
	defaults := []string{"claude-opus-5-5", "gpt-6.1-sol"}

	t.Run("Models 为空用 defaults", func(t *testing.T) {
		tier := Tier{ID: "tier1"}
		assert.Equal(t, defaults, tier.EffectiveModels(defaults))
	})

	t.Run("Models 非空用自身", func(t *testing.T) {
		tier := Tier{ID: "tier1", Models: []string{"gpt-6-astra"}}
		assert.Equal(t, []string{"gpt-6-astra"}, tier.EffectiveModels(defaults))
	})
}

func TestEffectiveCron_PerTierOverride(t *testing.T) {
	// 各档位节奏不同（1 档每天、2 档每 4 小时、3 档每 2 小时），
	// 故档位可覆盖全局 cron；未写则回落，避免每档都得重复一遍。
	global := "0 */4 * * *"

	t.Run("档位未配时回落全局", func(t *testing.T) {
		assert.Equal(t, global, Tier{ID: "tier2"}.EffectiveCron(global))
	})

	t.Run("档位配了就用自己的", func(t *testing.T) {
		tier := Tier{ID: "tier3", Cron: "0 */2 * * *"}
		assert.Equal(t, "0 */2 * * *", tier.EffectiveCron(global))
	})
}

func TestLoad_ParsesPerTierCron(t *testing.T) {
	y := replaceFirst(minimalYAML,
		`  - {id: tier1, name: "1 档", sk: "sk-inline"}`,
		`  - {id: tier1, name: "1 档", sk: "sk-a", cron: "0 3 * * *"}
  - {id: tier2, name: "2 档", sk: "sk-b"}`)

	got, err := Load(writeTempYAML(t, y))
	require.NoError(t, err)
	require.Len(t, got.Tiers, 2)

	assert.Equal(t, "0 3 * * *", got.Tiers[0].Cron)
	assert.Equal(t, "0 3 * * *", got.Tiers[0].EffectiveCron(got.Schedule.Deep.Cron))
	// 2 档没写，回落到 schedule.deep 的全局节奏
	assert.Equal(t, "0 3 * * *", got.Tiers[1].EffectiveCron(got.Schedule.Deep.Cron))
}

func TestLoad_RejectsInvalidTierCron(t *testing.T) {
	// 档位 cron 必须在启动时就校验。留到运行时才发现等于该档静默不检测，
	// 而运维以为它在跑。
	y := replaceFirst(minimalYAML,
		`sk: "sk-inline"}`, `sk: "sk-inline", cron: "99 * * * *"}`)

	_, err := Load(writeTempYAML(t, y))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tier1", "错误要点名是哪个档位")
}

// replaceFirst 只替换首个匹配，避免测试里的字符串替换意外波及多处。
func replaceFirst(s, old, new string) string {
	i := indexOf(s, old)
	if i < 0 {
		return s
	}
	return s[:i] + new + s[i+len(old):]
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
