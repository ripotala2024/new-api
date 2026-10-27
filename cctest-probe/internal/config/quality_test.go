package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupTestingOverrideKeepsCatalogAndBaseline(t *testing.T) {
	cfg, err := Load(writeTempYAML(t, `
target_url: https://legacy.example.com
quality_by_group: true
group_quality_target_url: https://groups.example.com
cctest: {api_key: cct-test}
tiers:
  - {id: tier1, name: "1 档", cron: "0 3 * * *"}
availability:
  groups:
    - id: tier1-g1
      tier: tier1
      name: AWS
      sk: sk-route
      testing_disabled: true
      models: [gpt-6.1-sol, gpt-image-2]
      excluded_models: [gpt-image-2]
`))
	require.NoError(t, err, "group mode must not require legacy tier keys or model lists")
	require.Len(t, cfg.QualityScopes(), 1)
	assert.Empty(t, cfg.QualityScopes()[0].TestModels(nil))
	assert.Len(t, cfg.QualityScopes()[0].Models, 2, "disabled checks must preserve the catalog")
	enabled := false
	out, err := ApplyOverride(cfg, &Override{AvailGroups: map[string]GroupOverride{
		"tier1-g1": {TestingDisabled: &enabled},
	}})
	require.NoError(t, err)
	assert.Equal(t, []string{"gpt-6.1-sol"}, out.QualityScopes()[0].TestModels(nil))
	assert.Equal(t, []string{"gpt-6.1-sol"}, out.Availability.Groups[0].ProbeModels())
	assert.True(t, cfg.Availability.Groups[0].TestingDisabled)
	assert.Equal(t, []string{"gpt-image-2"}, cfg.Availability.Groups[0].ExcludedModels)
	unknown := []string{"not-configured"}
	_, err = ApplyOverride(cfg, &Override{AvailGroups: map[string]GroupOverride{
		"tier1-g1": {ExcludedModels: &unknown},
	}})
	require.ErrorContains(t, err, "not-configured")
}
