package main

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newLockTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	srv := miniredis.RunT(t)
	return redis.NewClient(&redis.Options{Addr: srv.Addr()})
}

func TestSessionLock_SecondHolderIsRejectedUntilRelease(t *testing.T) {
	rdb := newLockTestRedis(t)
	defer rdb.Close()

	locker := newRedisSessionLocker(rdb)
	ctx := context.Background()

	release, acquired := locker.Lock(ctx, "7/sess-a")
	require.True(t, acquired, "首个持有者必须拿到锁")

	_, blocked := locker.Lock(ctx, "7/sess-a")
	assert.False(t, blocked, "锁未释放前第二个持有者必须被拒绝")

	release()

	release2, reacquired := locker.Lock(ctx, "7/sess-a")
	require.True(t, reacquired, "释放后必须可以重新获取")
	release2()
}

func TestSessionLock_DifferentSessionsDoNotContend(t *testing.T) {
	rdb := newLockTestRedis(t)
	defer rdb.Close()

	locker := newRedisSessionLocker(rdb)
	ctx := context.Background()

	releaseA, okA := locker.Lock(ctx, "7/sess-a")
	require.True(t, okA)
	defer releaseA()

	releaseB, okB := locker.Lock(ctx, "7/sess-b")
	assert.True(t, okB, "不同 session 之间不应互斥")
	releaseB()
}

// 持有者 A 的锁过期后被 B 抢到；此时 A 迟到的 release 不能删掉 B 的锁。
func TestSessionLock_ReleaseDoesNotDropAnotherHoldersLock(t *testing.T) {
	srv := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer rdb.Close()

	locker := newRedisSessionLocker(rdb)
	ctx := context.Background()

	releaseA, okA := locker.Lock(ctx, "7/sess-a")
	require.True(t, okA)

	// 让 A 的锁自然过期
	srv.FastForward(sessionLockTTL + time.Second)

	releaseB, okB := locker.Lock(ctx, "7/sess-a")
	require.True(t, okB, "A 的锁过期后 B 必须能获取")

	releaseA() // A 迟到的释放

	_, stolen := locker.Lock(ctx, "7/sess-a")
	assert.False(t, stolen, "A 的迟到释放不能让第三方拿到 B 仍持有的锁")

	releaseB()
}

func TestSessionLock_UnavailableRedisIsTreatedAsNotAcquired(t *testing.T) {
	srv := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer rdb.Close()
	srv.Close() // 模拟 Redis 不可用

	locker := newRedisSessionLocker(rdb)
	release, acquired := locker.Lock(context.Background(), "7/sess-a")

	assert.False(t, acquired, "Redis 故障必须按拿不到锁处理，不能放行并发写入")
	require.NotNil(t, release, "release 必须非 nil，调用方可无条件 defer")
	release() // 不得 panic
}
