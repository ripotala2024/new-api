package main

import (
	"context"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

const (
	// sessionLockTTL 必须明显长于一次追加（含 HEAD 重取与 3 次重试）的耗时，
	// 否则持有者仍在写时锁已过期，另一个实例会抢进来撞 409。
	sessionLockTTL = 60 * time.Second
	// sessionLockPrefix 与 trace:queue / trace:processing:* 同处一个命名空间。
	sessionLockPrefix = "trace:lock:"
)

// sessionLocker 串行化同一会话的追加写入。
type sessionLocker interface {
	// Lock 尝试获取 key 的独占权。acquired 为 false 时 release 是空操作，
	// 但始终非 nil，调用方可以无条件 defer release()。
	Lock(ctx context.Context, key string) (release func(), acquired bool)
}

type redisSessionLocker struct {
	rdb *redis.Client
}

func newRedisSessionLocker(rdb *redis.Client) *redisSessionLocker {
	return &redisSessionLocker{rdb: rdb}
}

// releaseScript 只在 value 仍是自己写入的 token 时删除，
// 避免锁过期后被他人获取、而自己迟到的释放误删对方的锁。
var releaseScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
    return redis.call('DEL', KEYS[1])
end
return 0
`)

func (l *redisSessionLocker) Lock(ctx context.Context, key string) (func(), bool) {
	noop := func() {}

	redisKey := sessionLockPrefix + key
	token := uuid.New().String()

	acquired, err := l.rdb.SetNX(ctx, redisKey, token, sessionLockTTL).Result()
	if err != nil {
		// Redis 故障按拿不到锁处理：宁可本轮不写，也不放行并发追加。
		fmt.Printf("Failed to acquire trace session lock %s: %v\n", redisKey, err)
		return noop, false
	}
	if !acquired {
		return noop, false
	}

	return func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := releaseScript.Run(releaseCtx, l.rdb, []string{redisKey}, token).Err(); err != nil {
			// 释放失败不是致命错误：TTL 会兜底。
			fmt.Printf("Failed to release trace session lock %s: %v\n", redisKey, err)
		}
	}, true
}
