package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// 原上游用例 TestModelRedisRateLimitUsesUTCRegardlessOfLocalTimezone 断言
// checkRedisRateLimit / recordRedisRequest 在非 UTC 主机上也按 UTC 记时。那两个
// 函数已被原子滑动窗口取代，时间戳由 redis.call('TIME') 在服务端生成，不经过
// 客户端时区。这里把同一条不变量（宿主时区不得影响限速判定）直接钉在新实现上。
func TestModelRedisRateLimitIgnoresHostTimezone(t *testing.T) {
	_, redisClient := useRateLimitMiniRedis(t)
	previousLocation := time.Local
	time.Local = time.FixedZone("test-utc-plus-eight", 8*60*60)
	t.Cleanup(func() { time.Local = previousLocation })

	ctx := context.Background()
	rl := limiter.New(ctx, redisClient)
	key := "rateLimit:model-tz"

	// 窗口 60s、上限 2：记满两次后第三次必须被拒，与宿主时区无关。
	for i := range 2 {
		allowed, err := rl.SlidingWindowCheck(ctx, key, 2, 60, 120)
		require.NoError(t, err)
		require.True(t, allowed, "第 %d 次检查应放行", i+1)
		require.NoError(t, rl.SlidingWindowRecord(ctx, key, 2, 120))
	}

	allowed, err := rl.SlidingWindowCheck(ctx, key, 2, 60, 120)
	require.NoError(t, err)
	assert.False(t, allowed, "窗口内已记满两次，第三次必须被限速")

	// 存盘的是 Redis 服务端 epoch 秒，不是格式化后的本地时间字符串。
	newest, err := redisClient.LIndex(ctx, key, 0).Result()
	require.NoError(t, err)
	recordedAt, err := strconv.ParseInt(newest, 10, 64)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), time.Unix(recordedAt, 0), 5*time.Second)
}

var modelRateLimitTestUsers atomic.Int64

func TestModelRateLimitStreamFailuresDoNotConsumeSuccessLimit(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, backend := range []string{"memory", "redis"} {
		for _, totalLimit := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s/total=%d", backend, totalLimit), func(t *testing.T) {
				subject := strconv.Itoa(7200000 + int(modelRateLimitTestUsers.Add(1)))
				handler := memoryRateLimitHandler(subject, 60, totalLimit, 1)
				if backend == "redis" {
					useRateLimitMiniRedis(t)
					handler = redisRateLimitHandler(subject, 60, totalLimit, 1)
				}
				router := gin.New()
				router.GET("/:outcome", handler, func(c *gin.Context) {
					status := relaycommon.NewStreamStatus()
					if c.Param("outcome") == "failed" {
						status.MarkFailed("server_error", "", 0)
					} else {
						status.MarkCompleted()
					}
					common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
					c.Status(http.StatusOK)
				})
				assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/failed", "127.0.0.1:1000").Code)
				if totalLimit > 0 {
					assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/failed", "127.0.0.1:1000").Code)
				} else {
					assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
				}
				assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
			})
		}
	}
}

func TestModelMemoryRateLimitReservesConcurrentSuccessAdmission(t *testing.T) {
	require.NoError(t, i18n.Init())
	subject := strconv.Itoa(7200000 + int(modelRateLimitTestUsers.Add(1)))
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	router := gin.New()
	router.GET("/:outcome", memoryRateLimitHandler(subject, 60, 0, 1), func(c *gin.Context) {
		if c.Param("outcome") == "failed" {
			close(entered)
			<-release
			status := relaycommon.NewStreamStatus()
			status.MarkFailed("server_error", "", 0)
			common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
		}
		c.Status(http.StatusOK)
	})
	go func() {
		defer close(finished)
		assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/failed", "127.0.0.1:1000").Code)
	}()
	<-entered
	assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
	close(release)
	<-finished
	assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
	assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
}

// The memory limiter answers like the Redis limiter: an OpenAI error body
// naming the limit that was reached, not an empty 429.
func TestModelMemoryRateLimitRejectionsReturnOpenAIError(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		name                     string
		totalLimit, successLimit int
		messageKey               string
	}{
		{name: "total", totalLimit: 1, messageKey: i18n.MsgRateLimitTotalReached},
		{name: "success", successLimit: 1, messageKey: i18n.MsgRateLimitReached},
	} {
		t.Run(tc.name, func(t *testing.T) {
			subject := strconv.Itoa(7200000 + int(modelRateLimitTestUsers.Add(1)))
			router := gin.New()
			router.GET("/", func(c *gin.Context) {
				c.Set(common.RequestIdKey, "req-limited")
			}, memoryRateLimitHandler(subject, 60, tc.totalLimit, tc.successLimit), func(c *gin.Context) {
				c.Status(http.StatusOK)
			})
			require.Equal(t, http.StatusOK, performRateLimitRequest(router, "/", "127.0.0.1:1000").Code)

			resp := performRateLimitRequest(router, "/", "127.0.0.1:1000")
			assert.Equal(t, http.StatusTooManyRequests, resp.Code)
			message := i18n.Translate("", tc.messageKey, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": 1})
			want, err := common.Marshal(gin.H{"error": gin.H{
				"message": common.MessageWithRequestId(message, "req-limited"),
				"type":    "new_api_error",
				"code":    "",
			}})
			require.NoError(t, err)
			assert.JSONEq(t, string(want), resp.Body.String())
		})
	}
}

// A group with its own limit counts each user's requests on its own; groups
// without one keep sharing the user's global limit.
func TestModelRateLimitCountsConfiguredGroupsSeparately(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousEnabled, previousMinutes := setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes
	previousTotal, previousSuccess := setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount
	previousGroups, previousRedisEnabled := setting.ModelRequestRateLimitGroup, common.RedisEnabled
	t.Cleanup(func() {
		setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = previousEnabled, previousMinutes
		setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = previousTotal, previousSuccess
		setting.ModelRequestRateLimitGroup, common.RedisEnabled = previousGroups, previousRedisEnabled
	})
	setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = true, 1
	common.RedisEnabled = false

	// Groups a and b have their own limits; c and d have none and share the global one.
	steps := []struct {
		group string
		want  int
	}{
		{"a", http.StatusOK}, {"a", http.StatusTooManyRequests},
		{"b", http.StatusOK}, {"b", http.StatusTooManyRequests},
		{"c", http.StatusOK}, {"d", http.StatusTooManyRequests},
	}
	// The Redis token bucket binds to the first Redis client it sees and another
	// test already drives it, so the total limit runs on the memory backend only.
	for _, tc := range []struct {
		backend, limit string
		counts         [2]int // [total, success] for groups a and b and for the global limit
	}{
		{"memory", "success", [2]int{0, 1}},
		{"redis", "success", [2]int{0, 1}},
		{"memory", "total", [2]int{1, 1000}},
	} {
		t.Run(tc.backend+"/"+tc.limit, func(t *testing.T) {
			if tc.backend == "redis" {
				useRateLimitMiniRedis(t)
			}
			setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = tc.counts[0], tc.counts[1]
			setting.ModelRequestRateLimitGroup = map[string][2]int{"a": tc.counts, "b": tc.counts}
			userID := 7200000 + int(modelRateLimitTestUsers.Add(1))
			router := gin.New()
			router.GET("/:group", func(c *gin.Context) {
				c.Set("id", userID)
				common.SetContextKey(c, constant.ContextKeyTokenGroup, c.Param("group"))
			}, ModelRequestRateLimit(), func(c *gin.Context) {
				c.Status(http.StatusOK)
			})

			for _, step := range steps {
				assert.Equal(t, step.want, performRateLimitRequest(router, "/"+step.group, "127.0.0.1:1000").Code, "group %s", step.group)
			}
		})
	}
}
