package middleware

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
)

// newModelRateLimitRouter 构造 gin engine：注入 user id，挂 ModelRequestRateLimit，
// /test 路由由 testHandler 控制返回码。
func newModelRateLimitRouter(userId int, testHandler gin.HandlerFunc) *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("id", userId)
		c.Next()
	})
	r.Use(ModelRequestRateLimit())
	r.GET("/test", testHandler)
	return r
}

func doModelGet(t *testing.T, r *gin.Engine) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

// withModelRateLimitConfig 临时覆盖全局 setting，用 t.Cleanup 还原。
func withModelRateLimitConfig(t *testing.T, enabled bool, durationMin, total, success int) {
	t.Helper()
	prevE := setting.ModelRequestRateLimitEnabled
	prevD := setting.ModelRequestRateLimitDurationMinutes
	prevT := setting.ModelRequestRateLimitCount
	prevS := setting.ModelRequestRateLimitSuccessCount
	setting.ModelRequestRateLimitEnabled = enabled
	setting.ModelRequestRateLimitDurationMinutes = durationMin
	setting.ModelRequestRateLimitCount = total
	setting.ModelRequestRateLimitSuccessCount = success
	t.Cleanup(func() {
		setting.ModelRequestRateLimitEnabled = prevE
		setting.ModelRequestRateLimitDurationMinutes = prevD
		setting.ModelRequestRateLimitCount = prevT
		setting.ModelRequestRateLimitSuccessCount = prevS
	})
}

// 成功数限速：record 落地后 check 能精确拒绝（验证 check/record 原子序列）。
// 注意 spec §「成功完成数」语义：N 个请求同时 check 时可同时放行（max 是「已完成数」
// 上限，不是 in-flight 上限）。因此这里串行打满配额，验证配额满后的拒绝行为，
// 而非并发首批拦截率。真正的 in-flight RPM 强制由总数令牌桶负责，不在本次范围。
func TestModelRateLimit_Redis_SuccessCountEnforced(t *testing.T) {
	setUpRedis(t)
	withModelRateLimitConfig(t, true, 1, 0, 5) // total=0 关令牌桶，success=5

	r := newModelRateLimitRouter(7001, func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	// 串行打满 5 个成功（每次 c.Next() 返回 200 → record 落地）
	for i := 0; i < 5; i++ {
		if code := doModelGet(t, r); code != http.StatusOK {
			t.Fatalf("warmup req %d expected 200, got %d", i+1, code)
		}
	}
	// 第 6 个请求：check 时已完成数 == max 且未过期 → 拒绝 429
	if code := doModelGet(t, r); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after %d successes, got %d", 5, code)
	}
}

// 并发安全：仅验证原子 check/record 在 -race 下不崩、不 panic，
// 且通过数有上界（受 record 落地节流，不会全部放行后还能无限继续）。
func TestModelRateLimit_Redis_ConcurrentNoRace(t *testing.T) {
	setUpRedis(t)
	withModelRateLimitConfig(t, true, 1, 0, 10)

	r := newModelRateLimitRouter(7011, func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	const total = 100
	var ok200 int64
	var wg sync.WaitGroup
	wg.Add(total)
	for i := 0; i < total; i++ {
		go func() {
			defer wg.Done()
			if doModelGet(t, r) == http.StatusOK {
				atomic.AddInt64(&ok200, 1)
			}
		}()
	}
	wg.Wait()

	// 并发首批可全部通过 check（spec 允许），但运行无 race / panic 即达标。
	// 再补一个串行请求，确认配额已满后能正确拒绝。
	if ok200 == 0 {
		t.Fatalf("expected some requests to pass, got 0")
	}
	if code := doModelGet(t, r); code != http.StatusTooManyRequests {
		t.Fatalf("after %d concurrent successes (>=max=10), expected 429, got %d", ok200, code)
	}
}

// 上游 500 不消耗成功配额；切回 200 仍能精确 3 次后被拒。
func TestModelRateLimit_Redis_RecordOnlyOn200(t *testing.T) {
	setUpRedis(t)
	withModelRateLimitConfig(t, true, 1, 0, 3)

	r := newModelRateLimitRouter(7002, func(c *gin.Context) {
		c.Status(http.StatusInternalServerError)
	})
	for i := 0; i < 10; i++ {
		if code := doModelGet(t, r); code != http.StatusInternalServerError {
			t.Fatalf("iter %d: expected 500 (handler-driven), got %d", i, code)
		}
	}

	r2 := newModelRateLimitRouter(7002, func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	pass := 0
	for i := 0; i < 5; i++ {
		if doModelGet(t, r2) == http.StatusOK {
			pass++
		}
	}
	if pass != 3 {
		t.Fatalf("expected 3 successes (record only on 2xx), got %d", pass)
	}
}

// Redis 故障 fail-closed (500)。
func TestModelRateLimit_Redis_FailClosed(t *testing.T) {
	mr := setUpRedis(t)
	withModelRateLimitConfig(t, true, 1, 0, 5)

	r := newModelRateLimitRouter(7003, func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	mr.Close() // 模拟 Redis 故障
	code := doModelGet(t, r)
	if code != http.StatusInternalServerError {
		t.Fatalf("expected 500 (fail-closed), got %d", code)
	}
}
