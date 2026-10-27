package availability

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

func TestTestingExclusionsApplyToEveryAvailabilityTrigger(t *testing.T) {
	for _, mode := range []string{"scheduled", "batch", "manual"} {
		t.Run(mode, func(t *testing.T) {
			groups := []config.Group{
				{ID: "tier1-g1", Tier: "tier1", SK: "sk-normal", Models: []string{"gpt-6.1-sol", "gpt-image-2"}, ExcludedModels: []string{"gpt-image-2"}},
				{ID: "tier1-g2", Tier: "tier1", SK: "sk-aws", Models: []string{"claude-opus-5-5"}, TestingDisabled: true},
			}
			env := newSchedEnv(t, availTestCfg(groups))
			ctx := context.Background()
			switch mode {
			case "scheduled":
				require.NoError(t, env.sched.RunRound(ctx, groups, 1000, store.ProbeSourceScheduled))
			case "batch":
				require.NoError(t, env.sched.ProbeAll(ctx, 1000))
			case "manual":
				require.Error(t, env.sched.ProbeCombo(ctx, "tier1", "tier1-g1", "gpt-image-2", 1000))
				require.Error(t, env.sched.ProbeCombo(ctx, "tier1", "tier1-g2", "claude-opus-5-5", 1000))
				require.NoError(t, env.sched.ProbeCombo(ctx, "tier1", "tier1-g1", "gpt-6.1-sol", 1000))
			}
			assert.Equal(t, []string{"tier1-g1/gpt-6.1-sol"}, env.exec.calls)
		})
	}
}
