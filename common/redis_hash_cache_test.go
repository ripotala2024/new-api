package common

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type invalidateHashHook struct {
	server      *miniredis.Miniredis
	key         string
	expire      bool
	invalidated bool
}

func (h *invalidateHashHook) invalidate() {
	if h.invalidated {
		return
	}
	h.invalidated = true
	if h.expire {
		h.server.FastForward(2 * time.Minute)
	} else {
		h.server.Del(h.key)
	}
}
func (h *invalidateHashHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	if cmd.Name() == "evalsha" || cmd.Name() == "eval" {
		h.invalidate()
	}
	return ctx, nil
}
func (h *invalidateHashHook) AfterProcess(_ context.Context, cmd redis.Cmder) error {
	if cmd.Name() == "ttl" {
		h.invalidate()
	}
	return nil
}
func (h *invalidateHashHook) BeforeProcessPipeline(ctx context.Context, _ []redis.Cmder) (context.Context, error) {
	return ctx, nil
}
func (h *invalidateHashHook) AfterProcessPipeline(context.Context, []redis.Cmder) error { return nil }

func setupRedisHashCacheTest(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	server := miniredis.RunT(t)
	previousRDB, previousEnabled := RDB, RedisEnabled
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	RDB, RedisEnabled = client, true
	t.Cleanup(func() { RDB, RedisEnabled = previousRDB, previousEnabled; require.NoError(t, client.Close()) })
	return server
}

func TestRedisHashUpdateDoesNotRecreateInvalidatedCache(t *testing.T) {
	for _, op := range []struct {
		name   string
		update func() error
	}{
		{"increment", func() error { return RedisHIncrBy("user:39", "Quota", -100) }},
		{"set", func() error { return RedisHSetField("user:39", "Quota", 100) }},
	} {
		for _, expire := range []bool{false, true} {
			name := "deleted"
			if expire {
				name = "expired"
			}
			t.Run(op.name+"/"+name, func(t *testing.T) {
				server := setupRedisHashCacheTest(t)
				require.NoError(t, RDB.HSet(context.Background(), "user:39", "Id", 39, "Status", 1, "Quota", 1000).Err())
				require.NoError(t, RDB.Expire(context.Background(), "user:39", time.Minute).Err())
				hook := &invalidateHashHook{server: server, key: "user:39", expire: expire}
				RDB.AddHook(hook)
				require.NoError(t, op.update())
				require.True(t, hook.invalidated, "the concurrent invalidation must actually happen")
				assert.False(t, server.Exists("user:39"), "single-field updates must not recreate an invalidated auth cache")
			})
		}
	}
}

func TestRedisHashUpdatesPreserveSubsecondExpiration(t *testing.T) {
	server := setupRedisHashCacheTest(t)
	require.NoError(t, RDB.HSet(context.Background(), "user:39", "Status", 1, "Quota", 1000).Err())
	server.SetTTL("user:39", 750*time.Millisecond)
	require.NoError(t, RedisHIncrBy("user:39", "Quota", -100))
	assert.Equal(t, "900", RDB.HGet(context.Background(), "user:39", "Quota").Val())
	assert.Equal(t, 750*time.Millisecond, server.TTL("user:39"))
	server.FastForward(250 * time.Millisecond)
	require.NoError(t, RedisHSetField("user:39", "Quota", 800))
	assert.Equal(t, "800", RDB.HGet(context.Background(), "user:39", "Quota").Val())
	assert.Equal(t, "1", RDB.HGet(context.Background(), "user:39", "Status").Val())
	assert.Equal(t, 500*time.Millisecond, server.TTL("user:39"))
}

func TestRedisHashUpdatesSkipMissingAndPersistentKeys(t *testing.T) {
	server := setupRedisHashCacheTest(t)
	require.NoError(t, RedisHIncrBy("missing", "Quota", -1))
	require.NoError(t, RedisHSetField("missing", "Status", 1))
	assert.False(t, server.Exists("missing"))
	require.NoError(t, RDB.HSet(context.Background(), "persistent", "Quota", 10).Err())
	require.NoError(t, RedisHIncrBy("persistent", "Quota", -1))
	require.NoError(t, RedisHSetField("persistent", "Status", 1))
	assert.Equal(t, map[string]string{"Quota": "10"}, RDB.HGetAll(context.Background(), "persistent").Val())
}

func TestRedisHashReadRejectsMissingFieldsButAcceptsExplicitZeroes(t *testing.T) {
	setupRedisHashCacheTest(t)
	type authCache struct {
		Id, Status, Quota  int
		ModelLimitsEnabled bool
		AllowIps           *string
		DeletedAt          gorm.DeletedAt
	}
	for _, missing := range []string{"Id", "Status", "Quota", "ModelLimitsEnabled", "AllowIps"} {
		t.Run(missing, func(t *testing.T) {
			expected := authCache{Id: 39, Status: 2, Quota: 0}
			require.NoError(t, RedisHSetObj("auth", &expected, time.Minute))
			require.NoError(t, RDB.HDel(context.Background(), "auth", missing).Err())
			var actual authCache
			require.Error(t, RedisHGetObj("auth", &actual))
			assert.Equal(t, authCache{}, actual, "validate completeness before decoding")
		})
	}
	expected := authCache{Id: 39, Status: 2, Quota: 0}
	require.NoError(t, RedisHSetObj("auth", &expected, time.Minute))
	var actual authCache
	require.NoError(t, RedisHGetObj("auth", &actual))
	assert.Equal(t, expected, actual)
}
