package model

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
)

func (token Token) cacheMAC() (string, error) {
	key := getTokenCacheKey(token.Key)
	token.Key = ""
	token.RemainQuota = 0
	token.UsedQuota = 0
	token.AccessedTime = 0
	token.DeptName = ""
	token.Username = ""
	if token.AllowIps != nil && *token.AllowIps == "" {
		token.AllowIps = nil
	}
	return authCacheMAC(key, struct {
		Token          Token
		AutoGroups     string
		CacheExpiresAt int64
	}{token, token.AutoGroups, token.CacheExpiresAt})
}

func getTokenCacheKey(key string) string {
	return fmt.Sprintf("token:%s", common.GenerateHMAC(key))
}

// The fence uses the cache key as its hash tag so cacheInitToken's script
// reads both keys from one slot on sharded Redis.
func getTokenCacheFenceKey(key string) string {
	return fmt.Sprintf("token:fence:{%s}", getTokenCacheKey(key))
}

func tokenCacheTTLSeconds() int {
	ttl := common.RedisKeyCacheSeconds()
	if ttl <= 0 {
		return 60
	}
	return ttl
}

// tokenCacheFenceSeconds must outlive a token mutation's database write plus
// any in-flight reader's DB-read-to-cache-init gap. The fence is not deleted
// after commit; it expires naturally so a reader holding a pre-mutation
// snapshot cannot publish it right after the mutation cleared the cache.
// While the fence exists readers simply serve the database without caching.
const tokenCacheFenceSeconds = 10

// invalidateTokenCacheForMutation is called before a token metadata mutation
// writes to the database: it raises the fence and drops the cached hash so no
// reader can act on (or re-publish) the pre-mutation state.
func invalidateTokenCacheForMutation(key string) error {
	if !common.RedisEnabled || key == "" {
		return nil
	}
	if common.RDB == nil {
		return common.ErrRedisNotReady
	}
	ctx := context.Background()
	err := common.RDB.Set(ctx, getTokenCacheFenceKey(key), 1, time.Duration(tokenCacheFenceSeconds)*time.Second).Err()
	if err != nil {
		return err
	}
	return common.RDB.Del(ctx, getTokenCacheKey(key)).Err()
}

func clearTokenCacheMutationFence(key string) error {
	if !common.RedisEnabled || common.RDB == nil || key == "" {
		return nil
	}
	return common.RDB.Del(context.Background(), getTokenCacheFenceKey(key)).Err()
}

// cacheInitToken publishes database metadata when the hash is cold or fails
// verification. Existing quota counters survive repairs because pre-consume
// can update Redis before the database catches up. An incomplete live
// balance cannot be rebuilt safely from a batch-mode database snapshot.
// Returns 0 when unavailable, 1 after initialization, or 2 for an existing hash.
func cacheInitToken(token Token) (int, error) {
	if !common.RedisEnabled {
		return 0, nil
	}
	if common.RDB == nil {
		return 0, common.ErrRedisNotReady
	}
	allowIps := ""
	if token.AllowIps != nil {
		allowIps = *token.AllowIps
	}
	ctx := context.Background()
	cacheKey := getTokenCacheKey(token.Key)
	// Capture the compare-and-write value before decoding. If a newer signed
	// snapshot arrives during decoding, repair must leave it in place.
	previousMAC, _ := common.RDB.HGet(ctx, cacheKey, "CacheMAC").Result()
	var existing Token
	readErr := common.RedisHGetObj(cacheKey, &existing, "Key", "DeptName", "Username")
	existing.Key = token.Key
	existingMAC, macErr := existing.cacheMAC()
	repair := readErr != nil || existing.Id != token.Id || macErr != nil ||
		!validAuthCacheMAC(existingMAC, existing.CacheMAC, existing.CacheExpiresAt)
	token.CacheExpiresAt = time.Now().Add(time.Duration(tokenCacheTTLSeconds()) * time.Second).UnixMilli()
	mac, err := token.cacheMAC()
	if err != nil {
		return 0, err
	}
	const script = `
if redis.call('EXISTS', KEYS[2]) == 1 then
  return 0
end
local exists = redis.call('EXISTS', KEYS[1])
if exists == 1 then
  local id = tonumber(redis.call('HGET', KEYS[1], 'Id') or '0')
  if id == tonumber(ARGV[1]) then
    local remain = redis.call('HGET', KEYS[1], 'RemainQuota')
    local used = redis.call('HGET', KEYS[1], 'UsedQuota')
    if not remain or not used or
        (ARGV[31] == 'true' and (not string.match(remain, '^-?%d+$') or not string.match(used, '^-?%d+$'))) then
      return 0
    end
  end
  if ARGV[21] ~= 'true' or (redis.call('HGET', KEYS[1], 'CacheMAC') or '') ~= ARGV[22] then
    redis.call('HDEL', KEYS[1], 'Key')
    redis.call('EXPIRE', KEYS[1], ARGV[18])
    return 2
  end
  if id ~= tonumber(ARGV[1]) then
    -- A quota-only or foreign-identity hash cannot supply this balance.
    redis.call('DEL', KEYS[1])
    exists = 0
  end
end
redis.call('HDEL', KEYS[1], 'DeletedAt', 'Key', 'DeptName', 'Username')
redis.call('HSET', KEYS[1],
  'Id', ARGV[1], 'UserId', ARGV[2], 'Status', ARGV[3], 'Name', ARGV[4],
  'CreatedTime', ARGV[5], 'ExpiredTime', ARGV[7],
  'UnlimitedQuota', ARGV[8], 'ModelLimitsEnabled', ARGV[9], 'ModelLimits', ARGV[10],
  'AllowIps', ARGV[11], 'Group', ARGV[12], 'CrossGroupRetry', ARGV[13],
  'AutoGroups', ARGV[14], 'AllowUserQuotaQuery', ARGV[17],
  'CacheExpiresAt', ARGV[19], 'CacheMAC', ARGV[20],
  'Groups', ARGV[23], 'SmartRouteEnabled', ARGV[24], 'DeptId', ARGV[25],
  'Remark', ARGV[26], 'RPMLimit', ARGV[27], 'ChannelRouteEnabled', ARGV[28],
  'ChannelRouteId', ARGV[29], 'TraceDisabled', ARGV[30])
for _, counter in ipairs({{'AccessedTime', ARGV[6]}, {'RemainQuota', ARGV[15]}, {'UsedQuota', ARGV[16]}}) do
  if not string.match(redis.call('HGET', KEYS[1], counter[1]) or '', '^-?%d+$') then
    redis.call('HSET', KEYS[1], counter[1], counter[2])
  end
end
redis.call('EXPIRE', KEYS[1], ARGV[18])
if exists == 1 then
  return 2
end
return 1`

	return common.RDB.Eval(ctx, script, []string{
		cacheKey, getTokenCacheFenceKey(token.Key),
	},
		token.Id, token.UserId, token.Status, token.Name,
		token.CreatedTime, token.AccessedTime, token.ExpiredTime,
		strconv.FormatBool(token.UnlimitedQuota), strconv.FormatBool(token.ModelLimitsEnabled),
		token.ModelLimits, allowIps, token.Group, strconv.FormatBool(token.CrossGroupRetry),
		token.AutoGroups, token.RemainQuota, token.UsedQuota,
		strconv.FormatBool(token.AllowUserQuotaQuery),
		tokenCacheTTLSeconds(), token.CacheExpiresAt, mac, strconv.FormatBool(repair), previousMAC,
		token.Groups, strconv.FormatBool(token.SmartRouteEnabled), token.DeptId,
		token.Remark, token.RPMLimit, strconv.FormatBool(token.ChannelRouteEnabled), token.ChannelRouteId,
		strconv.FormatBool(token.TraceDisabled), strconv.FormatBool(common.BatchUpdateEnabled),
	).Int()
}

// cacheGetTokenByKey 从缓存读取 token；不完整的哈希（如仅有配额字段）会被拒绝。
func cacheGetTokenByKey(key string) (*Token, error) {
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	if common.RDB == nil {
		return nil, common.ErrRedisNotReady
	}
	if fenced, err := common.RDB.Exists(context.Background(), getTokenCacheFenceKey(key)).Result(); err != nil {
		return nil, err
	} else if fenced > 0 {
		return nil, fmt.Errorf("token quota cache is fenced")
	}
	var token Token
	if err := common.RedisHGetObj(getTokenCacheKey(key), &token, "Key", "DeptName", "Username"); err != nil {
		return nil, err
	}
	if token.Id <= 0 {
		return nil, fmt.Errorf("token cache is incomplete")
	}
	token.Key = key
	mac, err := token.cacheMAC()
	if err != nil || !validAuthCacheMAC(mac, token.CacheMAC, token.CacheExpiresAt) {
		return nil, fmt.Errorf("token cache integrity check failed")
	}
	return &token, nil
}
