package settings

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

func TestGroupSettingsSurviveDatabaseReopen(t *testing.T) {
	for _, models := range [][]string{{"claude-fable-5", "claude-opus-5-5", "gpt-6.1-sol", "gpt-6-astra", "gpt-6-luna", "gpt-6-sol", "gpt-6.1-terra"}, {}} {
		name := "delete_two_add_one"
		if len(models) == 0 {
			name = "clear_all"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			yamlPath := filepath.Join(dir, "probe.yaml")
			require.NoError(t, os.WriteFile(yamlPath, []byte(`
quality_by_group: true
group_quality_target_url: https://groups.example.com
cctest: {api_key: cct-test-key}
schedule:
  deep: {cron: "0 3 * * *", enabled: true}
tiers:
  - {id: tier1, name: "1", cron: "0 3 * * *"}
availability:
  groups:
    - {id: tier1-g1, tier: tier1, name: "group", sk: sk-test-route, models: [claude-fable-5, claude-opus-5-5, claude-haiku-5-5, gpt-6.1-sol, gpt-6-astra, gpt-6-luna, gpt-6-sol, gemini-4-argon]}
`), 0600))
			base, err := config.Load(yamlPath)
			require.NoError(t, err)
			dbPath := filepath.Join(dir, "probe.db")
			st, err := store.Open(dbPath)
			require.NoError(t, err)
			t.Cleanup(func() { _ = st.Close() })
			logger := slog.New(slog.DiscardHandler)
			live, err := New(ctx, base, st, logger)
			require.NoError(t, err)
			disabled := true
			hiddenModels := models[:min(1, len(models))]
			cron := "0 */6 * * *"
			revision, err := live.Save(ctx, &config.Override{
				DeepCron: &cron,
				AvailGroups: map[string]config.GroupOverride{
					"tier1-g1": {Models: &models, TestingDisabled: &disabled, PublicHidden: &disabled, HiddenModels: &hiddenModels},
				},
			}, "persist group settings")
			require.NoError(t, err)
			require.NoError(t, st.Close())
			// Re-read YAML and reopen the database just as a new process does.
			base, err = config.Load(yamlPath)
			require.NoError(t, err)
			reopened, err := store.Open(dbPath)
			require.NoError(t, err)
			t.Cleanup(func() { _ = reopened.Close() })
			restored, err := New(ctx, base, reopened, logger)
			require.NoError(t, err)
			snap := restored.Current()
			assert.Empty(t, snap.OverrideError)
			assert.Equal(t, revision.ID, snap.Revision)
			assert.Equal(t, cron, snap.Cfg.Schedule.Deep.Cron)
			require.Len(t, snap.Cfg.QualityScopes(), 1)
			assert.Equal(t, len(models), len(snap.Cfg.QualityScopes()[0].Models))
			assert.ElementsMatch(t, models, snap.Cfg.QualityScopes()[0].Models)
			assert.NotContains(t, snap.Cfg.QualityScopes()[0].Models, "claude-haiku-5-5")
			assert.NotContains(t, snap.Cfg.QualityScopes()[0].Models, "gemini-4-argon")
			assert.True(t, snap.Cfg.QualityScopes()[0].Group.TestingDisabled)
			assert.True(t, snap.Cfg.QualityScopes()[0].Group.PublicHidden)
			assert.ElementsMatch(t, hiddenModels, snap.Cfg.QualityScopes()[0].Group.HiddenModels)
			assert.False(t, restored.Base().Availability.Groups[0].PublicHidden)
			assert.Empty(t, restored.Base().Availability.Groups[0].HiddenModels)
			assert.Len(t, restored.Base().Availability.Groups[0].Models, 8)
		})
	}
}
