package limiter

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

// setupRedis 启 miniredis、构造 client 并预热脚本，返回 (mr, client, limiter)。
// 每个用例用独立的 miniredis 实例，避免 once.Do 共享单例导致的串扰。
func setupRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client, *RedisLimiter) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})

	// 不能用 New() 因 once 单例污染，直接构造 RedisLimiter
	ctx := context.Background()
	rl := &RedisLimiter{client: client}
	var err error
	if rl.slidingWindowSHA, err = client.ScriptLoad(ctx, slidingWindowScript).Result(); err != nil {
		t.Fatalf("load sliding_window: %v", err)
	}
	if rl.slidingWindowCheckSHA, err = client.ScriptLoad(ctx, slidingWindowCheckScript).Result(); err != nil {
		t.Fatalf("load sliding_window_check: %v", err)
	}
	if rl.slidingWindowRecordSHA, err = client.ScriptLoad(ctx, slidingWindowRecordScript).Result(); err != nil {
		t.Fatalf("load sliding_window_record: %v", err)
	}
	return mr, client, rl
}

func TestSlidingWindow_BelowMax(t *testing.T) {
	_, _, rl := setupRedis(t)
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		ok, err := rl.SlidingWindowAllow(ctx, "k", 5, 60, 600)
		if err != nil || !ok {
			t.Fatalf("iter %d: ok=%v err=%v", i, ok, err)
		}
	}
}

func TestSlidingWindow_AtMax_NotExpired(t *testing.T) {
	_, _, rl := setupRedis(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if ok, _ := rl.SlidingWindowAllow(ctx, "k", 5, 60, 600); !ok {
			t.Fatalf("warmup iter %d should pass", i)
		}
	}
	ok, err := rl.SlidingWindowAllow(ctx, "k", 5, 60, 600)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if ok {
		t.Fatalf("expected rejected at N+1, got allowed")
	}
}

func TestSlidingWindow_AtMax_Expired(t *testing.T) {
	mr, _, rl := setupRedis(t)
	ctx := context.Background()
	// miniredis 的 FastForward 只推进 key TTL，不影响 Lua redis.call('TIME')；
	// 用 SetTime 显式控制 TIME 返回值，模拟窗口外的请求。
	t0 := time.Now()
	mr.SetTime(t0)
	for i := 0; i < 5; i++ {
		_, _ = rl.SlidingWindowAllow(ctx, "k", 5, 60, 600)
	}
	mr.SetTime(t0.Add(61 * time.Second))
	ok, err := rl.SlidingWindowAllow(ctx, "k", 5, 60, 600)
	if err != nil || !ok {
		t.Fatalf("after window expired: ok=%v err=%v", ok, err)
	}
}

func TestSlidingWindow_Concurrent(t *testing.T) {
	_, _, rl := setupRedis(t)
	ctx := context.Background()
	const max = 10
	const total = 100
	var accepted int64
	var wg sync.WaitGroup
	wg.Add(total)
	for i := 0; i < total; i++ {
		go func() {
			defer wg.Done()
			if ok, err := rl.SlidingWindowAllow(ctx, "k", max, 60, 600); err == nil && ok {
				atomic.AddInt64(&accepted, 1)
			}
		}()
	}
	wg.Wait()
	if accepted != max {
		t.Fatalf("expected exactly %d accepted, got %d", max, accepted)
	}
}

func TestSlidingWindow_NoScriptFallback(t *testing.T) {
	mr, _, rl := setupRedis(t)
	ctx := context.Background()
	if ok, err := rl.SlidingWindowAllow(ctx, "k", 5, 60, 600); err != nil || !ok {
		t.Fatalf("warmup: ok=%v err=%v", ok, err)
	}
	// 模拟 SCRIPT FLUSH：脚本 SHA 失效（同时清掉 key）
	mr.FlushAll()
	// 第二次调用应触发 NOSCRIPT → fallback 到 EVAL，仍能正确返回
	ok, err := rl.SlidingWindowAllow(ctx, "k", 5, 60, 600)
	if err != nil {
		t.Fatalf("after FlushAll, expected fallback success, got err=%v", err)
	}
	if !ok {
		t.Fatalf("after FlushAll, expected allowed (clean state), got rejected")
	}
}

func TestSlidingWindow_CheckRecordSplit(t *testing.T) {
	_, _, rl := setupRedis(t)
	ctx := context.Background()
	// check 重复 N 次都不应消耗配额
	for i := 0; i < 100; i++ {
		ok, err := rl.SlidingWindowCheck(ctx, "ck", 3, 60, 600)
		if err != nil || !ok {
			t.Fatalf("check iter %d: ok=%v err=%v", i, ok, err)
		}
	}
	// record N 次后，check 才会拒
	for i := 0; i < 3; i++ {
		if err := rl.SlidingWindowRecord(ctx, "ck", 3, 600); err != nil {
			t.Fatalf("record iter %d: err=%v", i, err)
		}
	}
	ok, err := rl.SlidingWindowCheck(ctx, "ck", 3, 60, 600)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if ok {
		t.Fatalf("expected check to reject after 3 records")
	}
}
