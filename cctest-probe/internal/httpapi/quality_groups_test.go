package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

func TestQualityDisabledGroupsVisibleOnlyToAdmin(t *testing.T) {
	f := newServerFixture(t, func(cfg *config.Config) {
		cfg.QualityByGroup = true
		cfg.GroupQualityTargetURL = "https://groups.example.com"
		cfg.Availability.Groups = []config.Group{
			{ID: "active", Tier: "tier1", Name: "Active", SK: "sk-active-private", Models: []string{"gpt-6.1-sol"}},
			{ID: "hidden", Tier: "tier2", Name: "Hidden", Disabled: true, Models: []string{"claude-opus-5-5", "gpt-6.1-sol"}},
		}
	})
	runID := seedCompletedRun(t, f.store, "hidden", "gpt-6.1-sol", store.DepthDeep, time.Now().Unix()-60)

	for _, endpoint := range []string{"/api/config", "/api/overview"} {
		t.Run(endpoint, func(t *testing.T) {
			for _, admin := range []bool{false, true} {
				rec := f.do(t, http.MethodGet, endpoint, "", admin)
				require.Equal(t, http.StatusOK, rec.Code)
				var body struct {
					Tiers []tierView `json:"tiers"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				require.NotEmpty(t, body.Tiers)
				assert.Equal(t, "active", body.Tiers[0].ID)
				if !admin {
					assert.Len(t, body.Tiers, 1)
					assert.NotContains(t, rec.Body.String(), "hidden")
					continue
				}
				require.Len(t, body.Tiers, 2)
				hidden := body.Tiers[1]
				assert.Equal(t, "hidden", hidden.ID)
				assert.Equal(t, "tier2", hidden.ParentTierID)
				require.Len(t, hidden.Models, 2)
				assert.Equal(t, "claude-opus-5-5", hidden.Models[0].Model)
				assert.Equal(t, "testing_disabled", hidden.Models[0].SkipReason)
				assert.Equal(t, "testing_disabled", hidden.Models[1].SkipReason)
				if endpoint == "/api/overview" {
					require.NotNil(t, hidden.Models[1].Latest)
					assert.Equal(t, runID, hidden.Models[1].Latest.ID)
				}
				assert.NotContains(t, rec.Body.String(), "sk-")
			}
		})
	}

	for _, endpoint := range []string{"/api/quality/trend", "/api/detail", "/api/runs"} {
		path := endpoint + "?tier=hidden&model=gpt-6.1-sol"
		assert.Equal(t, http.StatusNotFound, f.do(t, http.MethodGet, path, "", false).Code)
		rec := f.do(t, http.MethodGet, path, "", true)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"model":"gpt-6.1-sol"`)
	}

	rec := f.do(t, http.MethodPost, "/api/probe", `{"tier":"hidden","model":"gpt-6.1-sol"}`, true)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, f.trigger.calls, "visibility must not enable testing of disabled groups")
	for _, scope := range f.live.Current().Cfg.QualityScopes() {
		assert.NotEqual(t, "hidden", scope.ID, "scheduled and batch checks must exclude disabled groups")
	}
}

func TestModelVisibilityIndependentFromTesting(t *testing.T) {
	f := newServerFixture(t, func(cfg *config.Config) {
		cfg.QualityByGroup = true
		cfg.GroupQualityTargetURL = "https://groups.example.com"
		cfg.Availability.Groups = []config.Group{
			{ID: "model-switches", Tier: "tier1", Name: "Model switches", SK: "sk-private",
				Models: []string{"gpt-6.1-sol", "claude-opus-5-5"}},
		}
	})
	seedCompletedRun(t, f.store, "model-switches", "gpt-6.1-sol", store.DepthDeep, time.Now().Unix()-60)

	// Save through the same API as the configuration form, retaining both models.
	rec := f.do(t, http.MethodPost, "/api/settings", `{"override":{"avail_groups":{"model-switches":{
		"hidden_models":["gpt-6.1-sol"],"excluded_models":["claude-opus-5-5"]}}}}`, true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	for _, endpoint := range []string{"/api/config", "/api/overview", "/api/availability"} {
		pub := f.do(t, http.MethodGet, endpoint, "", false)
		require.Equal(t, http.StatusOK, pub.Code)
		assert.NotContains(t, pub.Body.String(), "gpt-6.1-sol", endpoint)
		assert.Contains(t, pub.Body.String(), "claude-opus-5-5", endpoint)
		admin := f.do(t, http.MethodGet, endpoint, "", true)
		require.Equal(t, http.StatusOK, admin.Code)
		assert.Contains(t, admin.Body.String(), "gpt-6.1-sol", endpoint)
		assert.Contains(t, admin.Body.String(), "claude-opus-5-5", endpoint)
	}
	for _, endpoint := range []string{
		"/api/quality/trend?tier=model-switches&model=gpt-6.1-sol",
		"/api/detail?tier=model-switches&model=gpt-6.1-sol",
		"/api/runs?tier=model-switches&model=gpt-6.1-sol",
		"/api/availability/probes?tier=tier1&group=model-switches&model=gpt-6.1-sol",
	} {
		assert.Equal(t, http.StatusNotFound, f.do(t, http.MethodGet, endpoint, "", false).Code, endpoint)
		assert.Equal(t, http.StatusOK, f.do(t, http.MethodGet, endpoint, "", true).Code, endpoint)
	}
	assert.Equal(t, []string{"gpt-6.1-sol"}, f.live.Current().Cfg.QualityScopes()[0].TestModels(nil))
	assert.Equal(t, []string{"gpt-6.1-sol"}, f.live.Current().Cfg.Availability.Groups[0].ProbeModels())
	for _, tc := range []struct {
		model  string
		status int
	}{
		{"gpt-6.1-sol", http.StatusOK}, {"claude-opus-5-5", http.StatusBadRequest},
	} {
		rec = f.do(t, http.MethodPost, "/api/probe", `{"tier":"model-switches","model":"`+tc.model+`"}`, true)
		assert.Equal(t, tc.status, rec.Code)
	}
	assert.Equal(t, []string{"model-switches|gpt-6.1-sol|deep"}, f.trigger.calls)

	// Hiding the entire group also preserves testing and administrator history.
	rec = f.do(t, http.MethodPost, "/api/settings", `{"override":{"avail_groups":{"model-switches":{
		"public_hidden":true,"excluded_models":["claude-opus-5-5"]}}}}`, true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	for _, endpoint := range []string{"/api/config", "/api/overview", "/api/availability"} {
		pub := f.do(t, http.MethodGet, endpoint, "", false)
		assert.NotContains(t, pub.Body.String(), "model-switches", endpoint)
		admin := f.do(t, http.MethodGet, endpoint, "", true)
		assert.Contains(t, admin.Body.String(), "model-switches", endpoint)
	}
	assert.Equal(t, []string{"gpt-6.1-sol"}, f.live.Current().Cfg.QualityScopes()[0].TestModels(nil))
	settingsRec := f.do(t, http.MethodGet, "/api/settings", "", true)
	var settingsBody struct {
		Availability struct {
			Groups []availGroupSettingsView `json:"groups"`
		} `json:"availability"`
	}
	require.NoError(t, json.Unmarshal(settingsRec.Body.Bytes(), &settingsBody))
	require.Len(t, settingsBody.Availability.Groups, 1)
	assert.True(t, settingsBody.Availability.Groups[0].PublicHidden)
	assert.False(t, settingsBody.Availability.Groups[0].PublicHiddenYAML)
	assert.Equal(t, []string{"claude-opus-5-5"}, settingsBody.Availability.Groups[0].ExcludedModels)

	// Re-enable public display without deleting the historical score.
	rec = f.do(t, http.MethodPost, "/api/settings", `{"override":{"avail_groups":{"model-switches":{"public_hidden":false,"hidden_models":[]}}}}`, true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = f.do(t, http.MethodGet, "/api/overview", "", false)
	assert.Contains(t, rec.Body.String(), "gpt-6.1-sol")
	assert.Contains(t, rec.Body.String(), `"total_score"`)
}

func TestQualityGroupDashboardPreservesCatalogAndSeparatesResults(t *testing.T) {
	f := newServerFixture(t, func(cfg *config.Config) {
		cfg.QualityByGroup = true
		cfg.GroupQualityTargetURL = "https://groups.example.com"
		cfg.Availability.Groups = []config.Group{
			{ID: "tier1-g1", Tier: "tier1", Name: "Normal", SK: "sk-normal-private", Models: []string{"gpt-6.1-sol", "gpt-image-2", "gemini-3"}, ExcludedModels: []string{"gpt-image-2"}},
			{ID: "tier1-g2", Tier: "tier1", Name: "AWS", SK: "sk-aws-private", Models: []string{"gpt-6.1-sol"}, TestingDisabled: true},
			{ID: "tier2-g1", Tier: "tier2", Name: "Other route", SK: "sk-other-private", Models: []string{"gpt-6.1-sol"}},
			{ID: "tier2-g2", Tier: "tier2", Name: "Empty", SK: "sk-empty-private"},
		}
	})
	seedCompletedRun(t, f.store, "tier1", "gpt-6.1-sol", store.DepthDeep, 1000)
	groupRun := seedCompletedRun(t, f.store, "tier1-g1", "gpt-6.1-sol", store.DepthDeep, 2000)
	rec := f.do(t, http.MethodGet, "/api/overview", "", false)
	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Tiers []tierView `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Tiers, 4)
	assert.Equal(t, "tier1", body.Tiers[0].ParentTierID)
	require.Len(t, body.Tiers[0].Models, 3)
	require.NotNil(t, body.Tiers[0].Models[0].Latest)
	assert.Equal(t, groupRun, body.Tiers[0].Models[0].Latest.ID)
	assert.Equal(t, "model_excluded", body.Tiers[0].Models[1].SkipReason)
	assert.Equal(t, "quality_unsupported", body.Tiers[0].Models[2].SkipReason)
	assert.Equal(t, "testing_disabled", body.Tiers[1].Models[0].SkipReason)
	assert.Nil(t, body.Tiers[2].Models[0].Latest, "another route must not inherit the first route's score")
	assert.Empty(t, body.Tiers[3].Models, "empty groups must not inherit legacy default models")
	assert.NotContains(t, rec.Body.String(), "sk-")

	rec = f.do(t, http.MethodPost, "/api/probe", `{"tier":"tier1-g1","model":"gpt-image-2","depth":"deep"}`, true)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, f.trigger.calls)

	// The same exclusions are exposed by the availability dashboard and survive
	// an ordinary settings save without hiding the AWS group from customers.
	rec = f.do(t, http.MethodGet, "/api/availability", "", false)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "testing_disabled")
	assert.Contains(t, rec.Body.String(), "model_excluded")
	assert.Contains(t, rec.Body.String(), "AWS")
	assert.NotContains(t, rec.Body.String(), "sk-")
	on := false
	_, err := f.live.Save(context.Background(), &config.Override{AvailGroups: map[string]config.GroupOverride{
		"tier1-g2": {TestingDisabled: &on},
	}}, "Enable AWS testing")
	require.NoError(t, err)
	rec = f.do(t, http.MethodGet, "/api/overview", "", false)
	body.Tiers = nil
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Empty(t, body.Tiers[1].Models[0].SkipReason)
}
