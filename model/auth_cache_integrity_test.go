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
			user := User{Id: 39, Username: "cache-test", Status: status, Quota: 1000}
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
				var tk Token
				var d TokenDept
				return common.RedisHGetObj("user:39", &u) == nil && common.RedisHGetObj(tokenKey, &tk) == nil && common.RedisHGetObj("token_dept:7", &d) == nil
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
