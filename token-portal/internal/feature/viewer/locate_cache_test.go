package viewer

import (
	"context"
	"testing"
	"time"
)

// 这组测试钉住 locate 缓存的核心权衡：省 TokenSearch 配额，但不能让
// 「必须实时」的字段走缓存，也不能在令牌失效后继续放行。

func TestLocateCachedSkipsUpstream(t *testing.T) {
	t.Run("needFresh=false：第二次不打主站", func(t *testing.T) {
		s0 := &fakeStation{wantKey: "abc"}
		v := newViewer(t, s0)

		for i := 0; i < 3; i++ {
			if _, err := v.locateCached(context.Background(), "abc", "", false); err != nil {
				t.Fatalf("第 %d 次定位失败: %v", i+1, err)
			}
		}

		// 3 次调用只应有首次回源
		if got := s0.hits.Load(); got != 1 {
			t.Fatalf("TokenSearch 次数 = %d，想要 1（后两次应命中缓存）", got)
		}
	})

	t.Run("needFresh=true：每次都回源取最新记录", func(t *testing.T) {
		s0 := &fakeStation{wantKey: "abc"}
		v := newViewer(t, s0)

		for i := 0; i < 3; i++ {
			if _, err := v.locateCached(context.Background(), "abc", "", true); err != nil {
				t.Fatalf("第 %d 次定位失败: %v", i+1, err)
			}
		}

		// 余额/状态必须实时，故每次都打一次
		if got := s0.hits.Load(); got != 3 {
			t.Fatalf("TokenSearch 次数 = %d，想要 3（needFresh 应绕过缓存）", got)
		}
	})
}

func TestLocateCachedMultiStation(t *testing.T) {
	// 令牌在第二站。首次要遍历两站，之后缓存应把站点直接定到位，
	// 连 needFresh=true 也不该再去打第一站。
	s0 := &fakeStation{}               // 永不命中
	s1 := &fakeStation{wantKey: "abc"} // 命中
	v := newViewer(t, s0, s1)

	if _, err := v.locateCached(context.Background(), "abc", "", true); err != nil {
		t.Fatalf("首次定位失败: %v", err)
	}
	firstS0 := s0.hits.Load()
	if firstS0 != 1 {
		t.Fatalf("首次对 s0 的查询次数 = %d，想要 1", firstS0)
	}

	if _, err := v.locateCached(context.Background(), "abc", "", true); err != nil {
		t.Fatalf("二次定位失败: %v", err)
	}

	// 缓存记住了站点，第二次不该再问 s0
	if got := s0.hits.Load(); got != firstS0 {
		t.Fatalf("s0 被重复查询：%d → %d，缓存应已锁定站点", firstS0, got)
	}
	if got := s1.hits.Load(); got != 2 {
		t.Fatalf("s1 查询次数 = %d，想要 2（needFresh 每次回源）", got)
	}
}

func TestLocateCacheExpiry(t *testing.T) {
	s0 := &fakeStation{wantKey: "abc"}
	v := newViewer(t, s0)
	// 用极短 TTL 替掉默认的 5 分钟，避免测试等待
	v.locates = newLocateCache(30*time.Millisecond, 16)

	if _, err := v.locateCached(context.Background(), "abc", "", false); err != nil {
		t.Fatalf("首次定位失败: %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	if _, err := v.locateCached(context.Background(), "abc", "", false); err != nil {
		t.Fatalf("过期后定位失败: %v", err)
	}

	if got := s0.hits.Load(); got != 2 {
		t.Fatalf("TokenSearch 次数 = %d，想要 2（TTL 过期应回源）", got)
	}
}

func TestLocateCacheNotPoisonedByFailure(t *testing.T) {
	// 定位失败不能写缓存，否则错误会在整个 TTL 内粘住。
	s0 := &fakeStation{} // 永不命中
	v := newViewer(t, s0)

	for i := 0; i < 2; i++ {
		if _, err := v.locateCached(context.Background(), "nope", "", false); err == nil {
			t.Fatal("想要定位失败，实际成功")
		}
	}

	// 两次都该真的去查过，而非第二次命中一个「失败」缓存
	if got := s0.hits.Load(); got != 2 {
		t.Fatalf("TokenSearch 次数 = %d，想要 2（失败不该被缓存）", got)
	}
}

func TestLocateCacheInvalidateOnDisappear(t *testing.T) {
	// 令牌先存在（写入缓存），随后从主站消失：
	// 下一次 needFresh 回源发现不存在，必须清掉缓存，
	// 否则 needFresh=false 的接口会在剩余 TTL 内继续放行。
	s0 := &fakeStation{wantKey: "abc"}
	v := newViewer(t, s0)

	if _, err := v.locateCached(context.Background(), "abc", "", false); err != nil {
		t.Fatalf("首次定位失败: %v", err)
	}

	s0.wantKey = "" // 令牌被删除

	if _, err := v.locateCached(context.Background(), "abc", "", true); err == nil {
		t.Fatal("令牌已删除，想要定位失败，实际成功")
	}

	// 缓存应已被清掉：这次不能再命中
	if _, _, ok := v.locates.Get("abc"); ok {
		t.Fatal("令牌已失效但定位缓存仍在，会导致 TTL 内继续放行")
	}
}

func TestLocateCacheKeyedByFullToken(t *testing.T) {
	// 键是完整令牌哈希，不是 token_name —— 换一个令牌不该命中别人的条目。
	s0 := &fakeStation{wantKey: "abc"}
	v := newViewer(t, s0)

	if _, err := v.locateCached(context.Background(), "abc", "", false); err != nil {
		t.Fatalf("定位失败: %v", err)
	}
	if _, _, ok := v.locates.Get("other-token"); ok {
		t.Fatal("不同令牌命中了缓存，键不应只依赖可猜测的字段")
	}
}
