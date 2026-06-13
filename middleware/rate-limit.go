package middleware

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/gin-gonic/gin"
)

var timeFormat = "2006-01-02T15:04:05.000Z"

var inMemoryRateLimiter common.InMemoryRateLimiter

var defNext = func(c *gin.Context) {
	c.Next()
}

func redisRateLimiter(c *gin.Context, maxRequestNum int, duration int64, mark string) {
	ctx := context.Background()
	key := "rateLimit:" + mark + c.ClientIP()
	expire := int64(common.RateLimitKeyExpirationDuration / time.Second)
	rl := limiter.New(ctx, common.RDB)
	allowed, err := rl.SlidingWindowAllow(ctx, key, int64(maxRequestNum), duration, expire)
	if err != nil {
		common.SysError("rate limit check failed: " + err.Error())
		c.Status(http.StatusInternalServerError)
		c.Abort()
		return
	}
	if !allowed {
		c.Status(http.StatusTooManyRequests)
		c.Abort()
	}
}

func memoryRateLimiter(c *gin.Context, maxRequestNum int, duration int64, mark string) {
	key := mark + c.ClientIP()
	if !inMemoryRateLimiter.Request(key, maxRequestNum, duration) {
		c.Status(http.StatusTooManyRequests)
		c.Abort()
		return
	}
}

func rateLimitFactory(maxRequestNum int, duration int64, mark string) func(c *gin.Context) {
	if common.RedisEnabled {
		return func(c *gin.Context) {
			redisRateLimiter(c, maxRequestNum, duration, mark)
		}
	} else {
		// It's safe to call multi times.
		inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
		return func(c *gin.Context) {
			memoryRateLimiter(c, maxRequestNum, duration, mark)
		}
	}
}

func GlobalWebRateLimit() func(c *gin.Context) {
	if common.GlobalWebRateLimitEnable {
		return rateLimitFactory(common.GlobalWebRateLimitNum, common.GlobalWebRateLimitDuration, "GW")
	}
	return defNext
}

func GlobalAPIRateLimit() func(c *gin.Context) {
	if common.GlobalApiRateLimitEnable {
		return rateLimitFactory(common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration, "GA")
	}
	return defNext
}

func CriticalRateLimit() func(c *gin.Context) {
	if common.CriticalRateLimitEnable {
		return rateLimitFactory(common.CriticalRateLimitNum, common.CriticalRateLimitDuration, "CT")
	}
	return defNext
}

func DownloadRateLimit() func(c *gin.Context) {
	return rateLimitFactory(common.DownloadRateLimitNum, common.DownloadRateLimitDuration, "DW")
}

func UploadRateLimit() func(c *gin.Context) {
	return rateLimitFactory(common.UploadRateLimitNum, common.UploadRateLimitDuration, "UP")
}

// userRateLimitFactory creates a rate limiter keyed by authenticated user ID
// instead of client IP, making it resistant to proxy rotation attacks.
// Must be used AFTER authentication middleware (UserAuth).
func userRateLimitFactory(maxRequestNum int, duration int64, mark string) func(c *gin.Context) {
	if common.RedisEnabled {
		return func(c *gin.Context) {
			userId := c.GetInt("id")
			if userId == 0 {
				c.Status(http.StatusUnauthorized)
				c.Abort()
				return
			}
			key := fmt.Sprintf("rateLimit:%s:user:%d", mark, userId)
			userRedisRateLimiter(c, maxRequestNum, duration, key)
		}
	}
	// It's safe to call multi times.
	inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
	return func(c *gin.Context) {
		userId := c.GetInt("id")
		if userId == 0 {
			c.Status(http.StatusUnauthorized)
			c.Abort()
			return
		}
		key := fmt.Sprintf("%s:user:%d", mark, userId)
		if !inMemoryRateLimiter.Request(key, maxRequestNum, duration) {
			c.Status(http.StatusTooManyRequests)
			c.Abort()
			return
		}
	}
}

// userRedisRateLimiter is like redisRateLimiter but accepts a pre-built key
// (to support user-ID-based keys).
func userRedisRateLimiter(c *gin.Context, maxRequestNum int, duration int64, key string) {
	ctx := context.Background()
	expire := int64(common.RateLimitKeyExpirationDuration / time.Second)
	rl := limiter.New(ctx, common.RDB)
	allowed, err := rl.SlidingWindowAllow(ctx, key, int64(maxRequestNum), duration, expire)
	if err != nil {
		common.SysError("rate limit check failed: " + err.Error())
		c.Status(http.StatusInternalServerError)
		c.Abort()
		return
	}
	if !allowed {
		c.Status(http.StatusTooManyRequests)
		c.Abort()
	}
}

// SearchRateLimit returns a per-user rate limiter for search endpoints.
// Configurable via SEARCH_RATE_LIMIT_ENABLE / SEARCH_RATE_LIMIT / SEARCH_RATE_LIMIT_DURATION.
func SearchRateLimit() func(c *gin.Context) {
	if !common.SearchRateLimitEnable {
		return defNext
	}
	return userRateLimitFactory(common.SearchRateLimitNum, common.SearchRateLimitDuration, "SR")
}

// userRedisRateLimitCheck is a non-aborting variant of userRedisRateLimiter.
// Returns (allowed, ok) where ok=false means infrastructure failure (caller decides fallback).
// Caller is responsible for emitting the response on disallowed/error.
func userRedisRateLimitCheck(ctx context.Context, key string, maxRequestNum int, duration int64) (allowed bool, ok bool) {
	expire := int64(common.RateLimitKeyExpirationDuration / time.Second)
	rl := limiter.New(ctx, common.RDB)
	a, err := rl.SlidingWindowAllow(ctx, key, int64(maxRequestNum), duration, expire)
	if err != nil {
		return false, false
	}
	return a, true
}

// TokenRateLimit returns a per-token RPM limiter.
// Reads token id and rpm limit from gin context (set by TokenAuth).
// When rpm <= 0 (default), the middleware is a no-op.
// Window is fixed 60s. Exceeding the limit aborts with 429.
func TokenRateLimit() func(c *gin.Context) {
	return func(c *gin.Context) {
		tokenId := c.GetInt("token_id")
		rpm := c.GetInt("token_rpm_limit")
		if tokenId <= 0 || rpm <= 0 {
			c.Next()
			return
		}
		const window int64 = 60
		if common.RedisEnabled {
			key := fmt.Sprintf("rateLimit:TR:token:%d", tokenId)
			allowed, ok := userRedisRateLimitCheck(context.Background(), key, rpm, window)
			if !ok {
				abortWithOpenAiMessage(c, http.StatusInternalServerError,
					i18n.T(c, i18n.MsgRetryLater))
				return
			}
			if !allowed {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests,
					i18n.T(c, i18n.MsgTokenRPMLimitExceeded, map[string]any{"Max": rpm}))
				return
			}
			return
		}
		inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
		key := fmt.Sprintf("TR:token:%d", tokenId)
		if !inMemoryRateLimiter.Request(key, rpm, window) {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests,
				i18n.T(c, i18n.MsgTokenRPMLimitExceeded, map[string]any{"Max": rpm}))
			return
		}
	}
}
