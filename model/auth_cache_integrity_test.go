package model

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAuthCacheIncompleteHashesFallBackToDatabase(t *testing.T) {
	for _, status := range []int{1, 2} {
		name := "enabled"
		if status == 2 {
			name = "disabled"
		}
		t.Run(name, func(t *testing.T) {
			server := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: server.Addr()})
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			require.NoError(t, db.AutoMigrate(&User{}, &Token{}, &TokenDept{}))
			previousDB, previousRDB, previousEnabled, previousFrequency := DB, common.RDB, common.RedisEnabled, common.SyncFrequency
			DB, common.RDB, common.RedisEnabled, common.SyncFrequency = db, client, true, 60
			t.Cleanup(func() {
				DB, common.RDB, common.RedisEnabled, common.SyncFrequency = previousDB, previousRDB, previousEnabled, previousFrequency
				require.NoError(t, client.Close())
				require.NoError(t, sqlDB.Close())
			})
			user := User{Id: 39, Username: "cache-test", Status: status, Quota: 1000, AuthVersion: 1, Tag: "private-tag"}
			token := Token{Id: 610, UserId: 39, Key: "authcacheintegrity", Status: status, ExpiredTime: -1, RemainQuota: 1000, DeptId: 7}
			dept := TokenDept{Id: 7, UserId: 39, Name: "cache-test", Status: status, QuotaLimit: 1000, UsedQuota: 100}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.Create(&token).Error)
			require.NoError(t, db.Create(&dept).Error)
			tokenKey := "token:" + common.GenerateHMAC(token.Key)
			for _, key := range []string{"user:39", tokenKey, "token_dept:7"} {
				require.NoError(t, client.HSet(context.Background(), key, "Quota", -100).Err())
			}
			cachedUser, err := GetUserCache(39)
			require.NoError(t, err)
			assert.Equal(t, status, cachedUser.Status)
			assert.Equal(t, 1000, cachedUser.Quota)
			assert.Equal(t, "private-tag", cachedUser.Tag)
			cachedToken, err := GetTokenByKey(token.Key, false)
			require.NoError(t, err)
			assert.Equal(t, status, cachedToken.Status)
			assert.Equal(t, 1000, cachedToken.RemainQuota)
			assert.Equal(t, 7, cachedToken.DeptId)
			cachedDept, err := GetTokenDeptCache(7)
			require.NoError(t, err)
			assert.Equal(t, status, cachedDept.Status)
			assert.Equal(t, 100, cachedDept.UsedQuota)
			// Wait for async user/token refills before restoring shared globals.
			require.Eventually(t, func() bool {
				var u UserBase
				var d TokenDept
				_, tokenErr := cacheGetTokenByKey(token.Key)
				return common.RedisHGetObj("user:39", &u) == nil && tokenErr == nil && common.RedisHGetObj("token_dept:7", &d) == nil
			}, time.Second, 10*time.Millisecond)
			if status == 2 {
				_, err = ValidateUserToken(token.Key)
				require.Error(t, err, "a real disabled token must remain rejected")
			}
			require.NoError(t, cacheIncrTokenDeptUsedQuota(7, 25))
			updated, err := cacheGetTokenDept(7)
			require.NoError(t, err)
			assert.Equal(t, 125, updated.UsedQuota)
			assert.False(t, client.HExists(context.Background(), "token_dept:7", "used_quota").Val(), "increments must update the field read by the object decoder")
		})
	}
}

func TestPrivateAuthCacheMetadataRepairPreservesLiveQuota(t *testing.T) {
	useUserCacheMiniRedis(t)
	user := &UserBase{Id: 39, AuthVersion: 1, Status: 1, Quota: 1000, Tag: "tag-private"}
	require.NoError(t, writeUserCache(user, true))
	require.NoError(t, cacheIncrUserQuota(user.Id, -100))
	require.NoError(t, common.RDB.HDel(t.Context(), getUserCacheKey(user.Id), "Tag").Err())
	_, err := cacheGetUserBase(user.Id)
	require.Error(t, err)
	require.NoError(t, writeUserCache(user, true))
	gotUser, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 900, gotUser.Quota)
	assert.Equal(t, user.Tag, gotUser.Tag)

	token := Token{Id: 610, UserId: 39, Key: "private-cache-fixture", Status: 1, RemainQuota: 100,
		Group: "vip", Groups: `["vip","default"]`, SmartRouteEnabled: true, DeptId: 7,
		Remark: "private-remark", RPMLimit: 25, ChannelRouteEnabled: true, ChannelRouteId: 12, TraceDisabled: true}
	_, err = cacheInitToken(token)
	require.NoError(t, err)
	cacheKey := getTokenCacheKey(token.Key)
	// Recreate the missing metadata of the earlier sync branch cache layout.
	require.NoError(t, common.RDB.HDel(t.Context(), cacheKey, "Groups", "SmartRouteEnabled", "DeptId", "Remark", "RPMLimit", "ChannelRouteEnabled", "ChannelRouteId", "TraceDisabled").Err())
	reserved, err := cacheApplyTokenQuotaDelta(token.Id, token.Key, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, reserved)
	_, err = cacheGetTokenByKey(token.Key)
	require.Error(t, err)
	code, err := cacheInitToken(token)
	require.NoError(t, err)
	require.Equal(t, 2, code)
	got, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 30, got.RemainQuota)
	assert.Equal(t, 70, got.UsedQuota)
	assert.Equal(t, token.Groups, got.Groups)
	assert.Equal(t, token.SmartRouteEnabled, got.SmartRouteEnabled)
	assert.Equal(t, token.DeptId, got.DeptId)
	assert.Equal(t, token.Remark, got.Remark)
	assert.Equal(t, token.RPMLimit, got.RPMLimit)
	assert.Equal(t, token.ChannelRouteEnabled, got.ChannelRouteEnabled)
	assert.Equal(t, token.ChannelRouteId, got.ChannelRouteId)
	assert.True(t, got.TraceDisabled)
	assert.False(t, common.RDB.HExists(t.Context(), cacheKey, "Key").Val())
}
