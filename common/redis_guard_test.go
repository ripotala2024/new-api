package common

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withUninitializedRedis reproduces the state every process starts in:
// RedisEnabled is declared true and only InitRedisClient clears it, so until
// that runs (or in a binary that never calls it) the flag claims Redis is
// available while RDB is still nil.
func withUninitializedRedis(t *testing.T) {
	t.Helper()
	prevEnabled, prevRDB := RedisEnabled, RDB
	RedisEnabled = true
	RDB = nil
	t.Cleanup(func() { RedisEnabled, RDB = prevEnabled, prevRDB })
}

// Every exported Redis wrapper dereferenced RDB after checking nothing but
// RedisEnabled, so this state produced a nil-pointer panic instead of an error.
// The panic surfaced on whichever goroutine made the call — in
// middleware.authHelper it crashed the request, and in async writers it escaped
// request recovery entirely. Callers already treat these errors as "fall back to
// the database", so returning one is both safe and recoverable.
func TestRedisWrappersReturnErrorWhenClientUnset(t *testing.T) {
	type target struct {
		name string
		call func() error
	}
	targets := []target{
		{"RedisSet", func() error { return RedisSet("k", "v", time.Minute) }},
		{"RedisGet", func() error { _, err := RedisGet("k"); return err }},
		{"RedisDel", func() error { return RedisDel("k") }},
		{"RedisDelKey", func() error { return RedisDelKey("k") }},
		{"RedisHSetObj", func() error { return RedisHSetObj("k", &struct{ A int }{1}, time.Minute) }},
		{"RedisHGetObj", func() error { return RedisHGetObj("k", &struct{ A int }{}) }},
		{"RedisIncr", func() error { return RedisIncr("k", 1) }},
		{"RedisHIncrBy", func() error { return RedisHIncrBy("k", "f", 1) }},
		{"RedisHSetField", func() error { return RedisHSetField("k", "f", 1) }},
	}

	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			withUninitializedRedis(t)

			var err error
			require.NotPanics(t, func() { err = tc.call() })
			require.Error(t, err, "an unusable client must be reported, not silently ignored")
			assert.ErrorIs(t, err, ErrRedisNotReady)
		})
	}
}

// RedisDelKeysByPattern is cache invalidation, not a read: skipping it when the
// client is unusable is correct, and reporting an error would make callers log
// spurious failures on Redis-less deployments.
func TestRedisDelKeysByPatternIsNoOpWhenClientUnset(t *testing.T) {
	withUninitializedRedis(t)

	var err error
	require.NotPanics(t, func() { err = RedisDelKeysByPattern("token:*") })
	assert.NoError(t, err)
}

// A disabled Redis must behave the same way, so the guard cannot be written as
// a bare nil check that ignores the flag.
func TestRedisWrappersRespectDisabledFlag(t *testing.T) {
	prevEnabled, prevRDB := RedisEnabled, RDB
	RedisEnabled = false
	RDB = nil
	t.Cleanup(func() { RedisEnabled, RDB = prevEnabled, prevRDB })

	_, err := RedisGet("k")
	assert.ErrorIs(t, err, ErrRedisNotReady)
	assert.ErrorIs(t, RedisSet("k", "v", time.Minute), ErrRedisNotReady)
}
