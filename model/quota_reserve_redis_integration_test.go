package model

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

// This opt-in fixture is for an empty, disposable Redis instance on the test
// runner. Ordinary unit tests never contact a Redis server. Do not point it at
// a production Redis tunnel or shared service; no FlushDB/FlushAll is used.
func TestRedisBatchReserveRealRedisFence(t *testing.T) {
	addr := os.Getenv("QUOTA_REDIS_FIXTURE_ADDR")
	if addr == "" {
		t.Skip("disposable real Redis fixture not configured")
	}
	require.Equal(t, "disposable-redis-fixture", os.Getenv("QUOTA_REDIS_FIXTURE_ACK"))
	host, port, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	require.NotEmpty(t, port)
	ip := net.ParseIP(host)
	require.True(t, ip != nil && ip.IsLoopback(), "fixture must be a loopback address")
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 15})
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, client.Ping(ctx).Err())
	size, err := client.DBSize(ctx).Result()
	require.NoError(t, err)
	require.Zero(t, size, "fixture database must be empty")

	truncateTables(t)
	resetBatchUpdateTestState(t)
	oldEnabled, oldClient, oldFrequency := common.RedisEnabled, common.RDB, common.SyncFrequency
	common.RedisEnabled, common.RDB, common.SyncFrequency = true, client, 600
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB, common.SyncFrequency = oldEnabled, oldClient, oldFrequency
	})
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, 10)
	token := createReserveTestToken(t, 10)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		require.NoError(t, client.Del(cleanupCtx,
			getUserCacheKey(user.Id), getUserAuthVersionKey(user.Id),
			getUserAuthFenceKey(user.Id), getUserQuotaFenceKey(user.Id),
			getTokenCacheKey(token.Key), getTokenCacheFenceKey(token.Key),
		).Err())
	})

	reserved, err := TryReserveUserQuota(user.Id, 8)
	require.NoError(t, err)
	require.True(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 8, false)
	require.NoError(t, err)
	require.True(t, reserved)
	cachedUser, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	require.Equal(t, 2, cachedUser.Quota)
	cachedToken, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	require.Equal(t, 2, cachedToken.RemainQuota)

	require.NoError(t, setUserQuotaCacheFence(user.Id))
	require.NoError(t, invalidateTokenCacheForMutation(token.Key))
	reserved, err = TryReserveUserQuota(user.Id, 3)
	require.ErrorIs(t, err, errBatchQuotaCacheUnavailable)
	require.False(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 3, false)
	require.ErrorIs(t, err, errBatchQuotaCacheUnavailable)
	require.False(t, reserved)
	require.Equal(t, 10, getUserQuotaFromDB(t, user.Id))
	require.Equal(t, 10, getTokenFromDB(t, token.Id).RemainQuota)

	// An unavailable local client must also fail closed while deltas are
	// pending. The real fixture server itself is not stopped or flushed.
	common.RDB = nil
	reserved, err = TryReserveUserQuota(user.Id, 3)
	require.ErrorIs(t, err, errBatchQuotaCacheUnavailable)
	require.False(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 3, false)
	require.ErrorIs(t, err, errBatchQuotaCacheUnavailable)
	require.False(t, reserved)
	common.RDB = client

	batchUpdate()
	require.Equal(t, 2, getUserQuotaFromDB(t, user.Id))
	reloaded := getTokenFromDB(t, token.Id)
	require.Equal(t, 2, reloaded.RemainQuota)
	require.Equal(t, 8, reloaded.UsedQuota)
}
