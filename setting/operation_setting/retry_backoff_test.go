package operation_setting

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNextBackoff(t *testing.T) {
	origBase, origMax := RetryBackoffBaseMs, RetryBackoffMaxMs
	t.Cleanup(func() {
		RetryBackoffBaseMs, RetryBackoffMaxMs = origBase, origMax
	})

	RetryBackoffBaseMs = 200
	RetryBackoffMaxMs = 2000

	cases := []struct {
		name  string
		retry int
		want  time.Duration
	}{
		{"first attempt no wait", 0, 0},
		{"negative no wait", -1, 0},
		{"retry1 base", 1, 200 * time.Millisecond},
		{"retry2 double", 2, 400 * time.Millisecond},
		{"retry3 quadruple", 3, 800 * time.Millisecond},
		{"retry4 near cap", 4, 1600 * time.Millisecond},
		{"retry5 capped", 5, 2000 * time.Millisecond},
		{"retry10 capped", 10, 2000 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, NextBackoff(tc.retry))
		})
	}
}

func TestNextBackoff_InvalidConfigFallsBackToDefaults(t *testing.T) {
	origBase, origMax := RetryBackoffBaseMs, RetryBackoffMaxMs
	t.Cleanup(func() {
		RetryBackoffBaseMs, RetryBackoffMaxMs = origBase, origMax
	})

	// Zero/negative base and max must fall back to defaults, never panic or 0-wait.
	RetryBackoffBaseMs = 0
	RetryBackoffMaxMs = 0
	require.Equal(t, time.Duration(defaultRetryBackoffBaseMs)*time.Millisecond, NextBackoff(1))
	require.Equal(t, time.Duration(defaultRetryBackoffMaxMs)*time.Millisecond, NextBackoff(20))
}

func TestNextBackoff_MaxBelowBaseClampsToBase(t *testing.T) {
	origBase, origMax := RetryBackoffBaseMs, RetryBackoffMaxMs
	t.Cleanup(func() {
		RetryBackoffBaseMs, RetryBackoffMaxMs = origBase, origMax
	})

	RetryBackoffBaseMs = 500
	RetryBackoffMaxMs = 100 // misconfigured: max < base
	// max is lifted to base, so every retry waits exactly base.
	assert.Equal(t, 500*time.Millisecond, NextBackoff(1))
	assert.Equal(t, 500*time.Millisecond, NextBackoff(5))
}
