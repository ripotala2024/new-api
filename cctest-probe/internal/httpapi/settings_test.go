package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 配置页是管理员专属：它暴露档位节奏、模型清单与变更历史，
// 更要紧的是 POST 能改掉检测节奏——那会直接影响花费。
func TestSettingsEndpoints_RequireAdmin(t *testing.T) {
	f := newServerFixture(t)

	for _, tc := range []struct {
		method, target, body string
	}{
		{http.MethodGet, "/api/settings", ""},
		{http.MethodPost, "/api/settings", `{"override":{}}`},
	} {
		rec := f.do(t, tc.method, tc.target, tc.body, false)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, "%s %s 必须鉴权", tc.method, tc.target)
	}
}

func TestGetSettings_ReportsBaselineAndEffective(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodGet, "/api/settings", "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	var got struct {
		Revision int64 `json:"revision"`
		Schedule struct {
			DeepCron      string `json:"deep_cron"`
			DeepCronYAML  string `json:"deep_cron_yaml"`
			DeepEnabled   bool   `json:"deep_enabled"`
			RetentionDays int    `json:"retention_days"`
		} `json:"schedule"`
		Tiers []struct {
			ID         string   `json:"id"`
			Cron       string   `json:"cron"`
			CronYAML   string   `json:"cron_yaml"`
			Models     []string `json:"models"`
			ModelsYAML []string `json:"models_yaml"`
			NextRun    int64    `json:"next_run"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))

	assert.Equal(t, int64(0), got.Revision)
	assert.Equal(t, "0 */4 * * *", got.Schedule.DeepCron)
	assert.Equal(t, 90, got.Schedule.RetentionDays)
	require.Len(t, got.Tiers, 2)
	// 档位没写自己的 models，生效值回落到 default_models。
	assert.Equal(t, []string{"claude-opus-5-5", "gpt-6.1-sol"}, got.Tiers[0].Models)
	assert.Greater(t, got.Tiers[0].NextRun, int64(0), "必须给出下次检测时间")
}

// 不含任何凭据是刚性要求：这个端点回传整份配置视图，sk 与 cctest key
// 一旦混进去就直接泄漏给了浏览器。
func TestGetSettings_NeverLeaksCredentials(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodGet, "/api/settings", "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	for _, secret := range []string{"sk-tier1-secret-value", "sk-tier2-secret-value", "cct-secret-key-value"} {
		assert.NotContains(t, body, secret)
	}
	for _, key := range []string{`"sk"`, `"api_key"`} {
		assert.NotContains(t, body, key, "配置视图不得包含 %s", key)
	}
}

// 两个目标站都要在配置视图里，且必须是**两个不同的站**。
//
// 它们不是凭据（target_url 本来就从公开的 /api/config 下发），而"在探哪个站"
// 是看配置页的人第一个要确认的事。此前质量侧的 target_url 被归进"不得泄漏"
// 一类挡在视图外，运维只能去翻容器里的 probe.yaml。
func TestGetSettings_ExposesBothTargetSites(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodGet, "/api/settings", "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	var view struct {
		TargetURL    string `json:"target_url"`
		Availability struct {
			BaseURL string `json:"base_url"`
		} `json:"availability"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))

	base := f.live.Base()
	assert.Equal(t, base.TargetURL, view.TargetURL)
	assert.Equal(t, base.Availability.BaseURL, view.Availability.BaseURL)
	assert.NotEqual(t, view.TargetURL, view.Availability.BaseURL,
		"两个站本就不同，相等说明视图里有一侧取错了字段")
}

func TestPostSettings_AppliesAndPersists(t *testing.T) {
	f := newServerFixture(t)

	body := `{"note":"放慢 tier1","override":{"deep_cron":"0 */6 * * *",
		"tiers":{"tier1":{"cron":"0 5 * * *","models":["gpt-6-astra"]}}}}`
	rec := f.do(t, http.MethodPost, "/api/settings", body, true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 热生效：无需重启，当前快照立刻是新值。
	snap := f.live.Current()
	assert.Equal(t, "0 5 * * *", snap.Cfg.Tiers[0].Cron)
	assert.Equal(t, []string{"gpt-6-astra"}, snap.Cfg.Tiers[0].Models)
	assert.Equal(t, "0 */6 * * *", snap.Cfg.Schedule.Deep.Cron)

	// 改完之后 /api/config 的档位骨架要跟着变，否则看板还画着旧模型。
	cfgRec := f.do(t, http.MethodGet, "/api/config", "", false)
	require.Equal(t, http.StatusOK, cfgRec.Code)

	var cfgView struct {
		Tiers []struct {
			ID     string `json:"id"`
			Models []struct {
				Model string `json:"model"`
			} `json:"models"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(cfgRec.Body.Bytes(), &cfgView))
	require.Len(t, cfgView.Tiers, 2)
	require.Len(t, cfgView.Tiers[0].Models, 1)
	assert.Equal(t, "gpt-6-astra", cfgView.Tiers[0].Models[0].Model)
	// tier2 未被覆盖，仍回落 default_models。
	assert.Len(t, cfgView.Tiers[1].Models, 2)
}

func TestPostSettings_RejectsInvalidCron(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodPost, "/api/settings",
		`{"override":{"tiers":{"tier1":{"cron":"瞎写"}}}}`, true)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, int64(0), f.live.Current().Revision, "校验失败不得产生新版本")
}

// 定不出 provider 的模型名必须在保存时就被拒。放过去的代价是该档检测
// 静默走错流程（cctest 在 provider 缺失时默认按 claude 处理），
// 而页面上看着一切正常。
func TestPostSettings_RejectsModelWithoutProvider(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodPost, "/api/settings",
		`{"override":{"tiers":{"tier1":{"models":["mystery-model"]}}}}`, true)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "mystery-model", "错误要点名是哪个模型")
}

func TestPostSettings_RejectsEmptyModels(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodPost, "/api/settings",
		`{"override":{"tiers":{"tier1":{"models":[]}}}}`, true)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "清空模型等于静默停检")
}

func TestPostSettings_RejectsMalformedBody(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodPost, "/api/settings", `{不是 json`, true)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

// 变更历史是用来解释分数断层的：换了节奏/改了模型常被误读成质量下滑。
func TestGetSettings_IncludesRevisionHistory(t *testing.T) {
	f := newServerFixture(t)

	for _, note := range []string{"第一次", "第二次"} {
		rec := f.do(t, http.MethodPost, "/api/settings",
			`{"note":"`+note+`","override":{"deep_cron":"0 */6 * * *"}}`, true)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}

	rec := f.do(t, http.MethodGet, "/api/settings", "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	var got struct {
		History []struct {
			Note string `json:"note"`
		} `json:"history"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got.History, 2)
	assert.Equal(t, "第二次", got.History[0].Note, "最近的变更在最前")
}

// 停用定时后 next_run 必须为 0 且 deep_enabled 为 false。公开页是信任背书，
// 停了检测却还挂着旧判定是最坏的失效模式，这个字段就是让它可见。
func TestGetSettings_ReportsDisabledSchedule(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodPost, "/api/settings",
		`{"override":{"deep_enabled":false}}`, true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = f.do(t, http.MethodGet, "/api/settings", "", true)
	require.Equal(t, http.StatusOK, rec.Code)

	var got struct {
		Schedule struct {
			DeepEnabled bool `json:"deep_enabled"`
		} `json:"schedule"`
		Tiers []struct {
			NextRun int64 `json:"next_run"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.False(t, got.Schedule.DeepEnabled)
	for _, tier := range got.Tiers {
		assert.Equal(t, int64(0), tier.NextRun, "停用后不该有下次检测时间")
	}
}
