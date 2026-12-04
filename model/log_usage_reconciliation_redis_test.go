package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsageReconciliationCommitsWhenRedisProjectionUnavailable(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	oldRDB, oldRedis, oldBatch := common.RDB, common.RedisEnabled, common.BatchUpdateEnabled
	common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = nil, true, false
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = oldRDB, oldRedis, oldBatch
	})

	receipt, duplicate, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	assert.False(t, duplicate)
	assert.Equal(t, UsageReconciliationCacheSyncFailed, receipt.CacheSyncStatus)
	assert.Contains(t, receipt.CacheSyncError, "redis client is not initialized")

	var user User
	require.NoError(t, DB.First(&user, before.UserId).Error)
	assert.Equal(t, 9800, user.Quota)
	assert.Equal(t, 200, user.UsedQuota)

	var token Token
	require.NoError(t, DB.First(&token, before.TokenId).Error)
	assert.Equal(t, 9800, token.RemainQuota)
	assert.Equal(t, 200, token.UsedQuota)

	var stored UsageReconciliation
	require.NoError(t, DB.First(&stored, receipt.Id).Error)
	assert.Equal(t, UsageReconciliationCacheSyncFailed, stored.CacheSyncStatus)
	assert.GreaterOrEqual(t, stored.CacheSyncAttempts, 2)
}

func TestUsageReconciliationCacheProjectionRetriesWithoutRepeatingMoney(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	oldRDB, oldRedis, oldBatch := common.RDB, common.RedisEnabled, common.BatchUpdateEnabled
	common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = nil, false, false
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = oldRDB, oldRedis, oldBatch
	})

	receipt, duplicate, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	assert.False(t, duplicate)
	assert.Equal(t, UsageReconciliationCacheSyncNotRequired, receipt.CacheSyncStatus)

	require.NoError(t, DB.Model(&UsageReconciliation{}).Where("id = ?", receipt.Id).Updates(map[string]any{
		"cache_sync_status":   UsageReconciliationCacheSyncPending,
		"cache_sync_attempts": 0,
		"cache_sync_error":    "",
	}).Error)

	dead := redis.NewClient(&redis.Options{
		Addr:        "127.0.0.1:1",
		DialTimeout:  20 * time.Millisecond,
		ReadTimeout:  20 * time.Millisecond,
		WriteTimeout: 20 * time.Millisecond,
	})
	common.RDB, common.RedisEnabled = dead, true
	err = SyncUsageReconciliationCache(receipt)
	require.Error(t, err)

	var failed UsageReconciliation
	require.NoError(t, DB.First(&failed, receipt.Id).Error)
	assert.Equal(t, UsageReconciliationCacheSyncFailed, failed.CacheSyncStatus)
	assert.Equal(t, 1, failed.CacheSyncAttempts)

	server := miniredis.RunT(t)
	healthy := redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RDB = healthy
	require.NoError(t, SyncUsageReconciliationCache(&failed))

	var applied UsageReconciliation
	require.NoError(t, DB.First(&applied, receipt.Id).Error)
	assert.Equal(t, UsageReconciliationCacheSyncApplied, applied.CacheSyncStatus)
	assert.Equal(t, 2, applied.CacheSyncAttempts)

	var user User
	require.NoError(t, DB.First(&user, before.UserId).Error)
	assert.Equal(t, 9800, user.Quota)
	assert.Equal(t, 200, user.UsedQuota)

	require.NoError(t, dead.Close())
	require.NoError(t, healthy.Close())
}

// UsageReconciliationCacheSyncStatusPendingForTest keeps the fixture explicit
// without depending on a production status selected by Redis initialization.
const UsageReconciliationCacheSyncStatusPendingForTest = UsageReconciliationCacheSyncPending

func TestUsageReconciliationBatchAndRedisCorrectionIsIdempotent(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	oldRDB, oldRedis, oldBatch := common.RDB, common.RedisEnabled, common.BatchUpdateEnabled
	common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = client, true, true
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = oldRDB, oldRedis, oldBatch
		require.NoError(t, client.Close())
	})

	addNewRecord(BatchUpdateTypeUserQuota, before.UserId, -100)
	addNewRecord(BatchUpdateTypeUsedQuota, before.UserId, 100)
	addNewRecord(BatchUpdateTypeTokenQuota, before.TokenId, -100)
	addNewRecord(BatchUpdateTypeChannelUsedQuota, before.ChannelId, 100)
	addNewRecord(BatchUpdateTypeTokenDeptUsedQuota, 1, 100)

	receipt, duplicate, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	assert.False(t, duplicate)
	assert.Equal(t, UsageReconciliationCacheSyncApplied, receipt.CacheSyncStatus)

	var user User
	require.NoError(t, DB.First(&user, before.UserId).Error)
	assert.Equal(t, 9700, user.Quota)
	assert.Equal(t, 300, user.UsedQuota)

	var token Token
	require.NoError(t, DB.First(&token, before.TokenId).Error)
	assert.Equal(t, 9700, token.RemainQuota)
	assert.Equal(t, 300, token.UsedQuota)

	var channel Channel
	require.NoError(t, DB.First(&channel, before.ChannelId).Error)
	assert.Equal(t, 300, channel.UsedQuota)

	var dept TokenDept
	require.NoError(t, DB.First(&dept, 1).Error)
	assert.Equal(t, 300, dept.UsedQuota)

	second, duplicate, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	assert.True(t, duplicate)
	assert.Equal(t, receipt.Id, second.Id)

	require.NoError(t, DB.First(&user, before.UserId).Error)
	assert.Equal(t, 9700, user.Quota)
	assert.Equal(t, 300, user.UsedQuota)}
