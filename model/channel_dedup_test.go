package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupChannelCache installs a controlled in-memory channel cache for selection
// tests and restores the previous state afterwards. Channels are given as
// id -> (priority, weight).
func setupChannelCache(t *testing.T, group, model string, specs map[int][2]int64) {
	t.Helper()

	origEnabled := common.MemoryCacheEnabled
	origG2M := group2model2channels
	origIDM := channelsIDM
	t.Cleanup(func() {
		common.MemoryCacheEnabled = origEnabled
		group2model2channels = origG2M
		channelsIDM = origIDM
	})

	common.MemoryCacheEnabled = true
	ids := make([]int, 0, len(specs))
	idm := make(map[int]*Channel, len(specs))
	for id, pw := range specs {
		priority := pw[0]
		weight := uint(pw[1])
		idm[id] = &Channel{Id: id, Priority: &priority, Weight: &weight}
		ids = append(ids, id)
	}
	channelsIDM = idm
	group2model2channels = map[string]map[string][]int{group: {model: ids}}
}

func TestGetRandomSatisfiedChannel_ExcludesUsedWithinTier(t *testing.T) {
	// Two channels share the top priority tier. Excluding one must always yield
	// the other, never the excluded one.
	setupChannelCache(t, "g", "m", map[int][2]int64{
		84:  {10, 100},
		147: {10, 100},
	})

	for i := 0; i < 50; i++ {
		ch, err := GetRandomSatisfiedChannel("g", "m", 0, nil, map[int]bool{147: true})
		require.NoError(t, err)
		require.NotNil(t, ch)
		assert.Equal(t, 84, ch.Id, "excluded channel 147 must never be selected")
	}
}

func TestGetRandomSatisfiedChannel_FallsToLowerTierWhenTopUsed(t *testing.T) {
	// Top tier (priority 20) fully used -> must drop to lower tier (priority 10).
	setupChannelCache(t, "g", "m", map[int][2]int64{
		1: {20, 100}, // top tier, excluded
		2: {10, 100}, // lower tier
	})

	ch, err := GetRandomSatisfiedChannel("g", "m", 0, nil, map[int]bool{1: true})
	require.NoError(t, err)
	require.NotNil(t, ch)
	assert.Equal(t, 2, ch.Id, "should fall back to lower priority tier when top tier is used")
}

func TestGetRandomSatisfiedChannel_AllUsedAllowsRepeat(t *testing.T) {
	// Every channel already used -> must still return one (never nil), allowing repeat.
	setupChannelCache(t, "g", "m", map[int][2]int64{
		1: {20, 100},
		2: {10, 100},
	})

	ch, err := GetRandomSatisfiedChannel("g", "m", 0, nil, map[int]bool{1: true, 2: true})
	require.NoError(t, err)
	require.NotNil(t, ch, "dedup must never block a retryable request")
}

func TestGetRandomSatisfiedChannel_NilExcludeBehavesAsBefore(t *testing.T) {
	setupChannelCache(t, "g", "m", map[int][2]int64{
		1: {10, 100},
	})

	ch, err := GetRandomSatisfiedChannel("g", "m", 0, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, ch)
	assert.Equal(t, 1, ch.Id)
}
