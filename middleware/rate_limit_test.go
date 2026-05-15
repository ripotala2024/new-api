package middleware

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
	// Force in-memory mode in tests; RDB is unset so Redis path would NPE.
	common.RedisEnabled = false
	// Localizer must be initialized before middleware emits i18n messages.
	_ = i18n.Init()
}

// newTokenRateLimitRouter constructs a gin engine that injects token_id and
// token_rpm_limit via a fake auth middleware, then mounts TokenRateLimit, and
// returns 200 OK on success. Useful for in-memory mode unit tests.
func newTokenRateLimitRouter(tokenId, rpm int) *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("token_id", tokenId)
		c.Set("token_rpm_limit", rpm)
		c.Next()
	})
	r.Use(TokenRateLimit())
	r.GET("/test", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	return r
}

func doGet(t *testing.T, r *gin.Engine) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

// 1. RPM == 0 → 中间件直通，应永远返回 200。
func TestTokenRateLimit_DisabledWhenRPMZero(t *testing.T) {
	r := newTokenRateLimitRouter(1001, 0)
	for i := 0; i < 1000; i++ {
		if code := doGet(t, r); code != http.StatusOK {
			t.Fatalf("iter %d: expected 200, got %d", i, code)
		}
	}
}

// 2. token_id == 0 → 中间件直通（防御逻辑）。
func TestTokenRateLimit_DisabledWhenTokenIdZero(t *testing.T) {
	r := newTokenRateLimitRouter(0, 100)
	for i := 0; i < 200; i++ {
		if code := doGet(t, r); code != http.StatusOK {
			t.Fatalf("iter %d: expected 200, got %d", i, code)
		}
	}
}

// 3. RPM == N → 前 N 个请求 200；第 N+1 个 429。
func TestTokenRateLimit_LimitEnforced(t *testing.T) {
	const rpm = 5
	r := newTokenRateLimitRouter(2002, rpm)
	for i := 0; i < rpm; i++ {
		if code := doGet(t, r); code != http.StatusOK {
			t.Fatalf("request %d expected 200 got %d", i+1, code)
		}
	}
	if code := doGet(t, r); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on request #%d, got %d", rpm+1, code)
	}
}

// 4. 不同 token_id 之间互不干扰。
func TestTokenRateLimit_PerTokenIsolation(t *testing.T) {
	const rpm = 2
	rA := newTokenRateLimitRouter(3001, rpm)
	rB := newTokenRateLimitRouter(3002, rpm)
	// A 用满
	for i := 0; i < rpm; i++ {
		if doGet(t, rA) != http.StatusOK {
			t.Fatalf("A: req %d expected 200", i+1)
		}
	}
	if doGet(t, rA) != http.StatusTooManyRequests {
		t.Fatalf("A: expected 429 after limit")
	}
	// B 不受影响
	for i := 0; i < rpm; i++ {
		if doGet(t, rB) != http.StatusOK {
			t.Fatalf("B: req %d expected 200 (isolated)", i+1)
		}
	}
}

// 5. 并发场景：N 个 goroutine 同时请求，accepted 数 == rpm。
func TestTokenRateLimit_ConcurrentSafety(t *testing.T) {
	const rpm = 10
	const total = 100
	r := newTokenRateLimitRouter(4001, rpm)
	var accepted int64
	var wg sync.WaitGroup
	wg.Add(total)
	for i := 0; i < total; i++ {
		go func() {
			defer wg.Done()
			if doGet(t, r) == http.StatusOK {
				atomic.AddInt64(&accepted, 1)
			}
		}()
	}
	wg.Wait()
	if accepted != rpm {
		t.Fatalf("expected exactly %d accepted, got %d", rpm, accepted)
	}
}
