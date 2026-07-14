package operation_setting

import "time"

// Retry backoff configuration. When enabled, the relay retry loop waits an
// exponentially increasing duration before each retry (after the first attempt),
// so retries do not all land inside the same upstream jitter window.
//
// These are global defaults. A channel may override enablement via its Setting
// (dto.ChannelSettings.BackoffRetryEnabled).
var (
	// RetryBackoffEnabled is the global default for whether retry backoff is applied.
	RetryBackoffEnabled = false
	// RetryBackoffBaseMs is the base wait in milliseconds for the first retry.
	RetryBackoffBaseMs = 200
	// RetryBackoffMaxMs caps the per-retry wait in milliseconds.
	RetryBackoffMaxMs = 2000
)

const (
	defaultRetryBackoffBaseMs = 200
	defaultRetryBackoffMaxMs  = 2000
)

// NextBackoff returns the wait duration before the given retry attempt.
// retry is the 1-based retry index (retry <= 0 means the first attempt, no wait).
// Duration grows as base * 2^(retry-1), capped at max. Invalid config values
// fall back to safe defaults instead of panicking.
func NextBackoff(retry int) time.Duration {
	if retry <= 0 {
		return 0
	}

	base := RetryBackoffBaseMs
	if base <= 0 {
		base = defaultRetryBackoffBaseMs
	}
	max := RetryBackoffMaxMs
	if max <= 0 {
		max = defaultRetryBackoffMaxMs
	}
	if max < base {
		max = base
	}

	// base * 2^(retry-1), guarding against overflow by clamping the shift.
	waitMs := base
	for i := 1; i < retry; i++ {
		waitMs <<= 1
		if waitMs >= max {
			waitMs = max
			break
		}
	}
	if waitMs > max {
		waitMs = max
	}
	return time.Duration(waitMs) * time.Millisecond
}
