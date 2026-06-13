package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

func init() {
	gin.SetMode(gin.TestMode)
	// Localizer must be initialized before middleware emits i18n messages.
	_ = i18n.Init()
}

// setUpMemory 配置内存模式：仅写测试本地状态，不做全局污染（依靠 t.Cleanup 还原）。
func setUpMemory(t *testing.T) {
	t.Helper()
	prev := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = prev })
}

// setUpRedis 启 miniredis，注入 common.RDB，预热 limiter 单例脚本。
// 注意：limiter.New 的 once.Do 是全局的；多个用例顺序执行时，第一个用例预热后续用例
// 已 cached SHA。这没问题，因为 SHA 与 client 无关，client 切换后仍能 EvalSha
// （miniredis 兼容真实 Redis 的脚本缓存语义）。
func setUpRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr := miniredis.RunT(t)
	prevRDB := common.RDB
	prevEnabled := common.RedisEnabled
	common.RDB = redis.NewClient(&redis.Options{Addr: mr.Addr()})
	common.RedisEnabled = true
	// 预热（确保脚本在当前 client 已 LOAD）
	if rl := limiter.New(context.Background(), common.RDB); rl != nil {
		rl.SwapClientForTest(context.Background(), common.RDB)
	}
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RDB = prevRDB
		common.RedisEnabled = prevEnabled
	})
	return mr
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
	setUpMemory(t)
	r := newTokenRateLimitRouter(1001, 0)
	for i := 0; i < 1000; i++ {
		if code := doGet(t, r); code != http.StatusOK {
			t.Fatalf("iter %d: expected 200, got %d", i, code)
		}
	}
}

// 2. token_id == 0 → 中间件直通（防御逻辑）。
func TestTokenRateLimit_DisabledWhenTokenIdZero(t *testing.T) {
	setUpMemory(t)
	r := newTokenRateLimitRouter(0, 100)
	for i := 0; i < 200; i++ {
		if code := doGet(t, r); code != http.StatusOK {
			t.Fatalf("iter %d: expected 200, got %d", i, code)
		}
	}
}

// 3. RPM == N → 前 N 个请求 200；第 N+1 个 429。
func TestTokenRateLimit_LimitEnforced(t *testing.T) {
	setUpMemory(t)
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
	setUpMemory(t)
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
	setUpMemory(t)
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

// ---- Redis 路径用例（miniredis 后端，覆盖原子滑动窗口 + fail-closed）----

func TestTokenRateLimit_Redis_LimitEnforced(t *testing.T) {
	setUpRedis(t)
	const rpm = 5
	r := newTokenRateLimitRouter(5001, rpm)
	for i := 0; i < rpm; i++ {
		if code := doGet(t, r); code != http.StatusOK {
			t.Fatalf("req %d expected 200 got %d", i+1, code)
		}
	}
	if code := doGet(t, r); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on req #%d, got %d", rpm+1, code)
	}
}

func TestTokenRateLimit_Redis_Concurrent(t *testing.T) {
	setUpRedis(t)
	const rpm = 10
	const total = 100
	r := newTokenRateLimitRouter(5002, rpm)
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
		t.Fatalf("expected exactly %d accepted, got %d (Redis path TOCTOU regression?)", rpm, accepted)
	}
}

func TestTokenRateLimit_Redis_PerTokenIsolation(t *testing.T) {
	setUpRedis(t)
	const rpm = 2
	rA := newTokenRateLimitRouter(5101, rpm)
	rB := newTokenRateLimitRouter(5102, rpm)
	for i := 0; i < rpm; i++ {
		if doGet(t, rA) != http.StatusOK {
			t.Fatalf("A req %d expected 200", i+1)
		}
	}
	if doGet(t, rA) != http.StatusTooManyRequests {
		t.Fatalf("A expected 429 after limit")
	}
	for i := 0; i < rpm; i++ {
		if doGet(t, rB) != http.StatusOK {
			t.Fatalf("B req %d expected 200 (isolated)", i+1)
		}
	}
}

func TestTokenRateLimit_Redis_FailClosed(t *testing.T) {
	mr := setUpRedis(t)
	r := newTokenRateLimitRouter(5201, 5)
	// 模拟 Redis 故障：关掉 miniredis
	mr.Close()
	// 此时 client 调用应失败 → fail-closed 500（TokenRateLimit 走 abortWithOpenAiMessage）
	code := doGet(t, r)
	if code != http.StatusInternalServerError {
		t.Fatalf("expected 500 (fail-closed), got %d", code)
	}
}
