package model

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
)

func getTokenCacheKey(key string) string {
	return fmt.Sprintf("token:%s", common.GenerateHMAC(key))
}

func getTokenCacheFenceKey(key string) string {
	return fmt.Sprintf("token:fence:%s", common.GenerateHMAC(key))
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

// cacheInitToken publishes a database snapshot only when no mutation fence is
// active and the hash is cold. An existing hash only gets its TTL refreshed:
// its RemainQuota may already be ahead of this snapshot because atomic
// pre-consume decrements Redis first. Backfill missing metadata only; never
// overwrite existing live fields.
// 返回值：0=被 fence 拦截，1=完成初始化，2=哈希已存在，仅刷新 TTL。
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
	const script = `
if redis.call('EXISTS', KEYS[2]) == 1 then
  return 0
end
if redis.call('EXISTS', KEYS[1]) == 1 then
  local id = tonumber(redis.call('HGET', KEYS[1], 'Id') or '0')
  if id == tonumber(ARGV[1]) then
    if redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0 or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
      -- Never synthesize an incomplete live quota snapshot or prolong its TTL.
      return 0
    end
    local metadata = {'UserId','Status','Name','CreatedTime','AccessedTime','ExpiredTime','UnlimitedQuota','ModelLimitsEnabled','ModelLimits','AllowIps','Group','CrossGroupRetry','AutoGroups'}
    for i, field in ipairs(metadata) do
      redis.call('HSETNX', KEYS[1], field, ARGV[i+1])
    end
    redis.call('HSETNX', KEYS[1], 'AllowUserQuotaQuery', ARGV[17])
    local private = {'Groups','SmartRouteEnabled','DeptId','Remark','RPMLimit','ChannelRouteEnabled','ChannelRouteId','TraceDisabled'}
    for i, field in ipairs(private) do
      redis.call('HSETNX', KEYS[1], field, ARGV[i+18])
    end
    redis.call('HDEL', KEYS[1], 'Key')
    redis.call('EXPIRE', KEYS[1], ARGV[18])
    return 2
  end
  -- A quota-only or foreign-identity hash is not authoritative.
  redis.call('DEL', KEYS[1])
end
redis.call('HSET', KEYS[1],
  'Id', ARGV[1], 'UserId', ARGV[2], 'Status', ARGV[3], 'Name', ARGV[4],
  'CreatedTime', ARGV[5], 'AccessedTime', ARGV[6], 'ExpiredTime', ARGV[7],
  'UnlimitedQuota', ARGV[8], 'ModelLimitsEnabled', ARGV[9], 'ModelLimits', ARGV[10],
  'AllowIps', ARGV[11], 'Group', ARGV[12], 'CrossGroupRetry', ARGV[13],
  'AutoGroups', ARGV[14], 'RemainQuota', ARGV[15], 'UsedQuota', ARGV[16],
  'AllowUserQuotaQuery', ARGV[17], 'Groups', ARGV[19], 'SmartRouteEnabled', ARGV[20],
  'DeptId', ARGV[21], 'Remark', ARGV[22], 'RPMLimit', ARGV[23],
  'ChannelRouteEnabled', ARGV[24], 'ChannelRouteId', ARGV[25], 'TraceDisabled', ARGV[26])
redis.call('EXPIRE', KEYS[1], ARGV[18])
return 1`

	return common.RDB.Eval(context.Background(), script, []string{
		getTokenCacheKey(token.Key), getTokenCacheFenceKey(token.Key),
	},
		token.Id, token.UserId, token.Status, token.Name,
		token.CreatedTime, token.AccessedTime, token.ExpiredTime,
		strconv.FormatBool(token.UnlimitedQuota), strconv.FormatBool(token.ModelLimitsEnabled),
		token.ModelLimits, allowIps, token.Group, strconv.FormatBool(token.CrossGroupRetry),
		token.AutoGroups, token.RemainQuota, token.UsedQuota,
		strconv.FormatBool(token.AllowUserQuotaQuery),
		tokenCacheTTLSeconds(), token.Groups, strconv.FormatBool(token.SmartRouteEnabled), token.DeptId,
		token.Remark, token.RPMLimit, strconv.FormatBool(token.ChannelRouteEnabled), token.ChannelRouteId,
		strconv.FormatBool(token.TraceDisabled),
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
	return &token, nil
}
