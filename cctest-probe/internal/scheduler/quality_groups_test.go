package scheduler

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

func TestQualityGroupsScheduledBatchAndManualExclusions(t *testing.T) {
	for _, mode := range []string{"scheduled", "batch", "manual"} {
		t.Run(mode, func(t *testing.T) {
			cfg := twoTierFourModelConfig()
			cfg.QualityByGroup = true
			cfg.GroupQualityTargetURL = "https://groups.example.com"
			cfg.Availability.Groups = []config.Group{
				{ID: "tier1-g1", Tier: "tier1", SK: "sk-a", Models: []string{"gpt-6.1-sol", "gpt-image-2", "gemini-3"}, ExcludedModels: []string{"gpt-image-2"}, HiddenModels: []string{"gpt-6.1-sol"}},
				{ID: "tier1-g2", Tier: "tier1", SK: "sk-aws", Models: []string{"claude-opus-5-5"}, TestingDisabled: true},
				{ID: "tier2-g1", Tier: "tier2", SK: "sk-b", Models: []string{"gpt-6.1-sol"}, PublicHidden: true},
				{ID: "tier2-g2", Tier: "tier2", SK: "sk-cc", Models: []string{"claude-opus-5-5"}, ClientProfile: config.ClientProfileClaudeCode},
			}
			probe := &fakeProbe{}
			s := newTestScheduler(t, cfg, probe)
			ctx := context.Background()
			switch mode {
			case "scheduled":
				s.tick(ctx, at(t, "2026-10-27 03:00"))
			case "batch":
				results, err := s.TriggerAll(ctx, store.DepthDeep, "")
				require.NoError(t, err)
				assert.Len(t, results, 3)
			case "manual":
				for _, excluded := range []struct{ group, model string }{
					{"tier1-g1", "gpt-image-2"}, {"tier1-g1", "gemini-3"},
					{"tier1-g2", "claude-opus-5-5"},
				} {
					require.Error(t, s.TriggerManual(ctx, excluded.group, excluded.model, store.DepthDeep))
				}
				require.NoError(t, s.TriggerManual(ctx, "tier1-g1", "gpt-6.1-sol", store.DepthDeep))
				require.NoError(t, s.TriggerManual(ctx, "tier2-g1", "gpt-6.1-sol", store.DepthDeep))
				require.NoError(t, s.TriggerManual(ctx, "tier2-g2", "claude-opus-5-5", store.DepthDeep))
			}
			assert.ElementsMatch(t, []probeCall{
				{"tier1-g1", "gpt-6.1-sol", store.DepthDeep},
				{"tier2-g1", "gpt-6.1-sol", store.DepthDeep},
				{"tier2-g2", "claude-opus-5-5", store.DepthDeep},
			}, probe.snapshot())
		})
	}
}

// 指定 scopeID 的批量检测只能落在该分组上：看板按 Tab 批量检测，
// 范围没生效就会把其他分组一起测掉，每个组合都是一次真实付费深测。
// 被排除的模型同样不得入选——范围过滤不能绕开 TestModels 的排除规则。
func TestTriggerAllScopedToOneGroup(t *testing.T) {
	cfg := twoTierFourModelConfig()
	cfg.QualityByGroup = true
	cfg.GroupQualityTargetURL = "https://groups.example.com"
	cfg.Availability.Groups = []config.Group{
		{ID: "tier1-g1", Tier: "tier1", SK: "sk-a",
			Models: []string{"gpt-6.1-sol", "gemini-3"}, ExcludedModels: []string{"gemini-3"}},
		{ID: "tier1-g2", Tier: "tier1", SK: "sk-c",
			Models: []string{"gemini-3"}, ExcludedModels: []string{"gemini-3"}},
		{ID: "tier2-g1", Tier: "tier2", SK: "sk-b", Models: []string{"gpt-6.1-sol"}},
	}
	probe := &fakeProbe{}
	s := newTestScheduler(t, cfg, probe)
	ctx := context.Background()

	results, err := s.TriggerAll(ctx, store.DepthDeep, "tier1-g1")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, []probeCall{{"tier1-g1", "gpt-6.1-sol", store.DepthDeep}}, probe.snapshot())

	// 未知范围要报错而不是静默退化成全量：全量是几十次付费深测。
	_, err = s.TriggerAll(ctx, store.DepthDeep, "tier9-g9")
	require.Error(t, err)
	assert.Len(t, probe.snapshot(), 1, "未知范围不得触发任何检测")

	// 范围存在但模型全被排除：同样报错，不得当成全量
	_, err = s.TriggerAll(ctx, store.DepthDeep, "tier1-g2")
	require.Error(t, err)
	assert.Len(t, probe.snapshot(), 1)
}

func TestQualityGroupUsesItsOwnTargetKeyAndHistory(t *testing.T) {
	stub := &stubServer{
		postResponse: stubResponse{body: `{"taskId":"group-task"}`},
		getResponses: []stubResponse{{body: shallowAttrMatchFixture}},
	}
	f := newRunnerFixture(t, stub, func(cfg *config.Config) {
		cfg.QualityByGroup = true
		cfg.GroupQualityTargetURL = "https://group-target.example.com"
		cfg.Availability.Groups = []config.Group{
			{ID: "tier1-g1", Tier: "tier1", SK: "sk-first-group", Models: []string{"gpt-6.1-sol"}},
			{ID: "tier1-g2", Tier: "tier1", SK: "sk-second-group", Models: []string{"gpt-6.1-sol"}},
		}
	})
	ctx := context.Background()
	for _, group := range []struct{ id, key string }{{"tier1-g1", "sk-first-group"}, {"tier1-g2", "sk-second-group"}} {
		require.NoError(t, f.runner.RunOnce(ctx, group.id, "gpt-6.1-sol", store.DepthDeep))
		body := stub.lastPostBody()
		assert.Equal(t, "https://group-target.example.com", body["url"])
		assert.Equal(t, group.key, body["apiKey"])
		assert.Equal(t, "codex", body["provider"])
	}
	runs, err := f.store.LatestPerCombo(ctx)
	require.NoError(t, err)
	require.Len(t, runs, 2)
	assert.NotEqual(t, runs[0].TierID, runs[1].TierID, "same model in different routes must keep separate results")
}
