package viewer

import (
	"bytes"
	"testing"
	"time"
)

func TestResponseCacheHitMiss(t *testing.T) {
	c := newResponseCache(time.Minute, 16)
	if _, ok := c.Get("k"); ok {
		t.Fatal("空缓存不应命中")
	}
	c.Set("k", []byte(`{"ok":1}`))
	got, ok := c.Get("k")
	if !ok {
		t.Fatal("Set 后应命中")
	}
	if !bytes.Equal(got, []byte(`{"ok":1}`)) {
		t.Fatalf("body = %s", got)
	}
	// 调用方改副本不影响缓存
	got[0] = 'X'
	got2, _ := c.Get("k")
	if got2[0] == 'X' {
		t.Fatal("Get 应返回拷贝，缓存本体被改写")
	}
}

func TestResponseCacheTTL(t *testing.T) {
	c := newResponseCache(20*time.Millisecond, 8)
	c.Set("k", []byte("v"))
	if _, ok := c.Get("k"); !ok {
		t.Fatal("刚写入应命中")
	}
	time.Sleep(40 * time.Millisecond)
	if _, ok := c.Get("k"); ok {
		t.Fatal("过期后不应命中")
	}
}

func TestResponseCacheMaxEntries(t *testing.T) {
	c := newResponseCache(time.Minute, 2)
	c.Set("a", []byte("1"))
	c.Set("b", []byte("2"))
	c.Set("c", []byte("3")) // 超限淘汰一条
	if len(c.entries) > 2 {
		t.Fatalf("entries=%d，want <=2", len(c.entries))
	}
	// 至少最新写入应在
	if _, ok := c.Get("c"); !ok {
		t.Fatal("最新 key 应保留")
	}
}

func TestCacheKeysIsolate(t *testing.T) {
	// 用对齐到 bucket 边界的时间，避免秒级漂移测试干扰隔离断言
	const s, e int64 = 60, 120
	k1 := overviewCacheKey("tok-a", "s0", "", s, e)
	k2 := overviewCacheKey("tok-b", "s0", "", s, e)
	if k1 == k2 {
		t.Fatal("不同令牌 overview key 不得相同")
	}
	if overviewCacheKey("tok-a", "s0", "gpt", s, e) == k1 {
		t.Fatal("不同 model 不得相同")
	}
	l1 := logsCacheKey("tok-a", "s0", "", 2, s, e, 1, 20)
	l2 := logsCacheKey("tok-a", "s0", "", 2, s, e, 2, 20)
	if l1 == l2 {
		t.Fatal("不同 page 不得相同")
	}
	// page<=0 归一为 1
	if logsCacheKey("tok-a", "s0", "", 2, s, e, 0, 20) != l1 {
		t.Fatal("page=0 应与 page=1 同 key")
	}
	// 明文令牌不得出现在 key 中
	if bytes.Contains([]byte(k1), []byte("tok-a")) {
		t.Fatal("key 含明文令牌")
	}
}

// 前端快捷 TAB（当日/近7天）每次 resolveRange 都会用 now.unix()，
// endSec（以及 7d 的 startSec）每秒都变。若 key 用原始秒，同 TAB 回点必然 MISS。
func TestCacheKeysBucketWallClockDrift(t *testing.T) {
	// 先对齐到 60s 边界，再取桶内两点，避免 base 本身未对齐导致假失败
	base := int64(1_700_000_000)
	base -= base % 60
	startStable := base - base%86400
	end1 := base + 10
	end2 := base + 50
	if overviewCacheKey("abc", "s0", "", startStable, end1) !=
		overviewCacheKey("abc", "s0", "", startStable, end2) {
		t.Fatalf("同 60s 桶内 endSec 漂移应共享 overview key: %d vs %d", end1, end2)
	}
	// 跨过 60s 桶边界应不同
	end3 := base + 70
	if overviewCacheKey("abc", "s0", "", startStable, end1) ==
		overviewCacheKey("abc", "s0", "", startStable, end3) {
		t.Fatalf("跨桶 endSec 不得共享 key: %d vs %d", end1, end3)
	}
	// 近 N 天：start 也会每秒漂
	start1, start2 := base-7*86400+10, base-7*86400+40
	if logsCacheKey("abc", "s0", "", 2, start1, end1, 1, 20) !=
		logsCacheKey("abc", "s0", "", 2, start2, end2, 1, 20) {
		t.Fatal("同桶内 start/end 漂移应共享 logs key")
	}
}
