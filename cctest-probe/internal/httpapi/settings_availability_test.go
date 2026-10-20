package httpapi

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// availSettingsResp 只取本测试关心的字段。
type availSettingsResp struct {
	Availability struct {
		Enabled              bool   `json:"enabled"`
		EnabledYAML          bool   `json:"enabled_yaml"`
		Cron                 string `json:"cron"`
		CronYAML             string `json:"cron_yaml"`
		ProbeTimeoutSec      int    `json:"probe_timeout_sec"`
		ProbeTimeoutSecYAML  int    `json:"probe_timeout_sec_yaml"`
		FailThreshold        int    `json:"fail_threshold"`
		FailThresholdYAML    int    `json:"fail_threshold_yaml"`
		RecoverThreshold     int    `json:"recover_threshold"`
		RecoverThresholdYAML int    `json:"recover_threshold_yaml"`
		RetentionDays        int    `json:"retention_days"`
		RetentionDaysYAML    int    `json:"retention_days_yaml"`
		Concurrency          int    `json:"concurrency"`
		BaseURL              string `json:"base_url"`
		Groups               []struct {
			ID            string   `json:"id"`
			Tier          string   `json:"tier"`
			Name          string   `json:"name"`
			ClientProfile string   `json:"client_profile"`
			Models        []string `json:"models"`
			ModelsYAML    []string `json:"models_yaml"`
		} `json:"groups"`
	} `json:"availability"`
	Tiers []struct {
		ID                        string `json:"id"`
		AvailabilityCron          string `json:"availability_cron"`
		AvailabilityCronYAML      string `json:"availability_cron_yaml"`
		EffectiveAvailabilityCron string `json:"effective_availability_cron"`
		AvailNextRun              int64  `json:"avail_next_run"`
	} `json:"tiers"`
}

func fetchAvailSettings(t *testing.T, f *serverFixture) availSettingsResp {
	t.Helper()
	rec := f.do(t, "GET", "/api/settings", "", true)
	require.Equal(t, 200, rec.Code)
	var resp availSettingsResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp
}

func TestSettingsView_ExposesAvailabilityFields(t *testing.T) {
	f := newServerFixture(t)
	resp := fetchAvailSettings(t, f)

	assert.True(t, resp.Availability.Enabled)
	assert.Equal(t, "*/5 * * * *", resp.Availability.Cron)
	assert.Equal(t, 30, resp.Availability.ProbeTimeoutSec)
	assert.Equal(t, 2, resp.Availability.FailThreshold)
	assert.Equal(t, 2, resp.Availability.RecoverThreshold)
	assert.Equal(t, 4, resp.Availability.Concurrency)

	require.NotEmpty(t, resp.Tiers)
	// 清单现在挂在分组上。tier1-g1 配了两个模型。
	require.NotEmpty(t, resp.Availability.Groups)
	assert.Equal(t, "tier1-g1", resp.Availability.Groups[0].ID)
	assert.Equal(t, []string{"claude-opus-5-5", "gpt-6.1-sol"}, resp.Availability.Groups[0].Models)
	assert.Equal(t, "*/5 * * * *", resp.Tiers[0].EffectiveAvailabilityCron,
		"档位没写自身节奏时显示回落后的生效值")
	assert.Positive(t, resp.Tiers[0].AvailNextRun, "启用时应有下次探测时刻")
}

func TestSettingsView_AvailabilityYAMLBaselineShowsOverride(t *testing.T) {
	// 这类"文件给初值、库为准"设计的经典翻车点：运维改了 probe.yaml、
	// 重启、没反应、查不出原因。yaml 初值与当前生效值并排显示，
	// 覆盖关系才是可见的。
	f := newServerFixture(t)

	cron := "*/15 * * * *"
	fail := 5
	_, err := f.live.Save(context.Background(), &config.Override{
		AvailCron:          &cron,
		AvailFailThreshold: &fail,
	}, "test: override avail")
	require.NoError(t, err)

	resp := fetchAvailSettings(t, f)
	assert.Equal(t, "*/15 * * * *", resp.Availability.Cron, "当前生效值是覆盖后的")
	assert.Equal(t, "*/5 * * * *", resp.Availability.CronYAML, "yaml 初值保持原样")
	assert.Equal(t, 5, resp.Availability.FailThreshold)
	assert.Equal(t, 2, resp.Availability.FailThresholdYAML)
}

func TestSettingsView_GroupAvailabilityOverrideVisible(t *testing.T) {
	// 覆盖分组清单后，页面要同时看到生效值与 yaml 初值——
	// 否则"改了 yaml 没反应"查不出原因。
	f := newServerFixture(t)

	models := []string{"gpt-6.1-sol", "claude-sonnet-5-5"}
	tierCron := "*/30 * * * *"
	_, err := f.live.Save(context.Background(), &config.Override{
		AvailTierCron: map[string]string{"tier1": tierCron},
		AvailGroups: map[string]config.GroupOverride{
			"tier1-g1": {Models: &models},
		},
	}, "test: override group avail")
	require.NoError(t, err)

	resp := fetchAvailSettings(t, f)
	require.NotEmpty(t, resp.Tiers)
	assert.Equal(t, models, resp.Availability.Groups[0].Models)
	assert.Equal(t, []string{"claude-opus-5-5", "gpt-6.1-sol"}, resp.Availability.Groups[0].ModelsYAML,
		"yaml 初值不被覆盖影响")
	assert.Equal(t, "*/30 * * * *", resp.Tiers[0].AvailabilityCron)
	assert.Empty(t, resp.Tiers[0].AvailabilityCronYAML)
	assert.Equal(t, "*/30 * * * *", resp.Tiers[0].EffectiveAvailabilityCron)
}

func TestSettingsView_EmptyAvailabilityModelsIsVisible(t *testing.T) {
	// 清空可用性清单是合法操作（该档不做可用性检测）。配置页必须能
	// 显示出"空"这个状态，否则运维看不出是配空了还是没加载到。
	f := newServerFixture(t)

	empty := []string{}
	_, err := f.live.Save(context.Background(), &config.Override{
		AvailGroups: map[string]config.GroupOverride{"tier1-g1": {Models: &empty}},
	}, "test: clear avail models")
	require.NoError(t, err)

	resp := fetchAvailSettings(t, f)
	assert.Empty(t, resp.Availability.Groups[0].Models, "清空后生效值为空")
	assert.Equal(t, []string{"claude-opus-5-5", "gpt-6.1-sol"},
		resp.Availability.Groups[0].ModelsYAML, "yaml 初值仍在，页面据此显示「已清空」")
}

func TestSettingsView_EmptyModelListsSerializeAsArrayNotNull(t *testing.T) {
	// 空清单必须序列化成 [] 而非 null。
	//
	// Go 的 nil slice 出 JSON 是 null，而配置页做 [...t.availability_models]
	// 会在 null 上抛 "not iterable"——清空清单后刷新配置页直接白屏。
	// 这个 bug 在端到端验收时真实发生过。
	f := newServerFixture(t)

	empty := []string{}
	_, err := f.live.Save(context.Background(), &config.Override{
		AvailGroups: map[string]config.GroupOverride{"tier1-g1": {Models: &empty}},
	}, "test: clear avail models")
	require.NoError(t, err)

	rec := f.do(t, "GET", "/api/settings", "", true)
	require.Equal(t, 200, rec.Code)

	// 直接看原始 JSON：解进 []string 会把 null 和 [] 都变成空切片，
	// 测不出区别。
	var raw struct {
		Tiers        []map[string]json.RawMessage `json:"tiers"`
		Availability struct {
			Groups []map[string]json.RawMessage `json:"groups"`
		} `json:"availability"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	require.NotEmpty(t, raw.Tiers)
	require.NotEmpty(t, raw.Availability.Groups)

	// 质量侧的两个清单。
	for i, tier := range raw.Tiers {
		for _, key := range []string{"models", "models_yaml"} {
			got, ok := tier[key]
			require.True(t, ok, "tier[%d] 缺少 %s", i, key)
			assert.NotEqual(t, "null", string(got),
				"tier[%d].%s 不能是 null——前端展开会抛异常", i, key)
		}
	}
	// 可用性侧的分组清单——被清空的那个分组正是最容易变成 null 的。
	for i, g := range raw.Availability.Groups {
		for _, key := range []string{"models", "models_yaml"} {
			got, ok := g[key]
			require.True(t, ok, "groups[%d] 缺少 %s", i, key)
			assert.NotEqual(t, "null", string(got),
				"groups[%d].%s 不能是 null——前端展开会抛异常", i, key)
		}
	}
}

func TestAvailabilityOverview_EmptyModelsSerializeAsArray(t *testing.T) {
	// 看板端点同理：groups[].models 为 null 会让 .map() 抛异常，整页白屏。
	f := newServerFixture(t)

	empty := []string{}
	_, err := f.live.Save(context.Background(), &config.Override{
		AvailGroups: map[string]config.GroupOverride{"tier1-g1": {Models: &empty}},
	}, "test: clear avail models")
	require.NoError(t, err)

	rec := f.do(t, "GET", "/api/availability", "", false)
	require.Equal(t, 200, rec.Code)

	var raw struct {
		Tiers []struct {
			Groups []map[string]json.RawMessage `json:"groups"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	require.NotEmpty(t, raw.Tiers)
	for i, tr := range raw.Tiers {
		for j, g := range tr.Groups {
			got, ok := g["models"]
			require.True(t, ok, "tiers[%d].groups[%d] 缺少 models", i, j)
			assert.NotEqual(t, "null", string(got),
				"tiers[%d].groups[%d].models 不能是 null", i, j)
		}
	}
}

func TestSettingsView_AvailNextRunZeroWhenDisabled(t *testing.T) {
	// 停用时下次探测时刻为 0，页面据此显示"已停用"而不是一个永远不到的
	// 时间。节奏被改成永不触发时同理。
	f := newServerFixture(t)
	require.NoError(t, f.disableAvailability())

	resp := fetchAvailSettings(t, f)
	assert.False(t, resp.Availability.Enabled)
	for _, tr := range resp.Tiers {
		assert.Zero(t, tr.AvailNextRun, "档位 %s", tr.ID)
	}
}

func TestSettingsView_NeverLeaksSecrets(t *testing.T) {
	// settingsView 这个结构体本身就是"配置页能看到什么"的边界。
	// 新增可用性字段后再验一遍：sk 与 cctest key 一个都不能出现。
	f := newServerFixture(t)
	rec := f.do(t, "GET", "/api/settings", "", true)
	require.Equal(t, 200, rec.Code)

	body := rec.Body.String()
	assert.NotContains(t, body, "sk-tier1-secret-value")
	assert.NotContains(t, body, "sk-tier2-secret-value")
	assert.NotContains(t, body, "cct-secret-key-value")
	assert.NotContains(t, body, "api_key")
	assert.NotContains(t, body, `"sk"`)
}

func TestSaveSettings_AcceptsAvailabilityOverride(t *testing.T) {
	// 配置页保存走的是同一个端点、同一份 revision。可用性段与质量段
	// 必须能在一次请求里一起提交——拆成两个保存会互相覆盖。
	f := newServerFixture(t)

	body := `{"note":"both sections","override":{
		"deep_cron":"0 */6 * * *",
		"avail_cron":"*/20 * * * *",
		"avail_fail_threshold":3,
		"avail_tier_cron":{"tier1":"*/10 * * * *"}
	}}`
	rec := f.do(t, "POST", "/api/settings", body, true)
	require.Equal(t, 200, rec.Code)

	resp := fetchAvailSettings(t, f)
	assert.Equal(t, "*/20 * * * *", resp.Availability.Cron)
	assert.Equal(t, 3, resp.Availability.FailThreshold)
	assert.Equal(t, "*/10 * * * *", resp.Tiers[0].AvailabilityCron)
}

func TestSaveSettings_RejectsInvalidAvailabilityOverride(t *testing.T) {
	// 坏覆盖必须在保存时就被拒，且现用配置不受影响——否则库里会留下一份
	// 服务器下次启动会拒绝的配置。
	f := newServerFixture(t)

	rec := f.do(t, "POST", "/api/settings",
		`{"note":"bad","override":{"avail_fail_threshold":0}}`, true)
	require.Equal(t, 400, rec.Code)
	assert.Contains(t, rec.Body.String(), "fail_threshold")

	resp := fetchAvailSettings(t, f)
	assert.Equal(t, 2, resp.Availability.FailThreshold, "现用配置未被破坏")
}
