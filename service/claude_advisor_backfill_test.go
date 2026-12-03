package service

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdvisorLookupRestoresStablePositionsAndRejectsScalar(t *testing.T) {
	price := advisorPriceFixture()
	plan := &ClaudeAdvisorBillingPlan{Prices: map[string]ClaudeAdvisorPriceSnapshot{price.WireModel: price}}
	old := dto.ClaudeIterationSnapshot{AdvisorToolSeen: true, Items: []dto.ClaudeUsageIteration{
		{Type: "message"}, advisorIterationFixture(price.WireModel, 10, 20, 0, 0),
	}}
	assert.True(t, advisorUsageNeedsBackfill(plan, old))
	_, err := validateRecoveredAdvisorUsage(plan, old, nil)
	require.Error(t, err)
	lookup := &dto.MultiModelUsageLookup{
		Version: 1, Status: dto.MultiModelComplete, AdvisorCalls: 2,
		Items: []dto.MultiModelUsageLookupItem{
			{IterationIndex: 3, ClaudeUsageIteration: advisorIterationFixture(price.WireModel, 30, 40, 0, 0)},
			{IterationIndex: 1, ClaudeUsageIteration: advisorIterationFixture(price.WireModel, 10, 25, 0, 0)},
		},
	}
	recovered, err := validateRecoveredAdvisorUsage(plan, old, lookup)
	require.NoError(t, err)
	assert.False(t, advisorUsageNeedsBackfill(plan, recovered))
	assert.Equal(t, 1, recovered.IterationPosition(0))
	assert.Equal(t, 3, recovered.IterationPosition(1))
	assert.EqualValues(t, 25, *recovered.Items[0].OutputTokens)
	lookup.Items[1].OutputTokens = int64Ptr(19)
	_, err = validateRecoveredAdvisorUsage(plan, old, lookup)
	require.Error(t, err)
	lookup.Items[1].OutputTokens = int64Ptr(25)
	lookup.Items[1].Model = "unknown-wire-model"
	_, err = validateRecoveredAdvisorUsage(plan, old, lookup)
	require.Error(t, err)
}

func TestAdvisorLookupDistinguishesNoCallsFromUnknown(t *testing.T) {
	price := advisorPriceFixture()
	plan := &ClaudeAdvisorBillingPlan{Prices: map[string]ClaudeAdvisorPriceSnapshot{price.WireModel: price}}
	empty := &dto.MultiModelUsageLookup{Version: 1, Status: dto.MultiModelComplete, Items: []dto.MultiModelUsageLookupItem{}}
	_, err := validateRecoveredAdvisorUsage(plan, dto.ClaudeIterationSnapshot{}, empty)
	require.NoError(t, err)
	_, err = validateRecoveredAdvisorUsage(plan, dto.ClaudeIterationSnapshot{AdvisorToolSeen: true}, empty)
	require.Error(t, err)
	empty.Status = dto.MultiModelPending
	_, err = validateRecoveredAdvisorUsage(plan, dto.ClaudeIterationSnapshot{}, empty)
	require.Error(t, err)
}
