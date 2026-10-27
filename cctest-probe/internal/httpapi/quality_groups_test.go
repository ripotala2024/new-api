package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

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
