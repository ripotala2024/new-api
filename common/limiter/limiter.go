package limiter

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

//go:embed lua/rate_limit.lua
var rateLimitScript string

type RedisLimiter struct {
	client                 *redis.Client
	limitScriptSHA         string
	slidingWindowSHA       string
	slidingWindowCheckSHA  string
	slidingWindowRecordSHA string
}

var (
	instance *RedisLimiter
	once     sync.Once
)

func New(ctx context.Context, r *redis.Client) *RedisLimiter {
	once.Do(func() {
		limitSHA, err := r.ScriptLoad(ctx, rateLimitScript).Result()
		if err != nil {
			common.SysLog(common.LogText("Failed to load rate limit script: %v", err))
		}
		slidingSHA, err := r.ScriptLoad(ctx, slidingWindowScript).Result()
		if err != nil {
			common.SysLog(fmt.Sprintf("Failed to load sliding window script: %v", err))
		}
		slidingCheckSHA, err := r.ScriptLoad(ctx, slidingWindowCheckScript).Result()
		if err != nil {
			common.SysLog(fmt.Sprintf("Failed to load sliding window check script: %v", err))
		}
		slidingRecordSHA, err := r.ScriptLoad(ctx, slidingWindowRecordScript).Result()
		if err != nil {
			common.SysLog(fmt.Sprintf("Failed to load sliding window record script: %v", err))
		}
		instance = &RedisLimiter{
			client:                 r,
			limitScriptSHA:         limitSHA,
			slidingWindowSHA:       slidingSHA,
			slidingWindowCheckSHA:  slidingCheckSHA,
			slidingWindowRecordSHA: slidingRecordSHA,
		}
	})

	return instance
}

// SwapClientForTest 仅供单测使用：因 once.Do 单例，跨用例切换 miniredis client 时
// 需替换底层 client，且重新加载脚本（新 client 没有 SHA 缓存）。
func (rl *RedisLimiter) SwapClientForTest(ctx context.Context, c *redis.Client) {
	rl.client = c
	rl.limitScriptSHA, _ = c.ScriptLoad(ctx, rateLimitScript).Result()
	rl.slidingWindowSHA, _ = c.ScriptLoad(ctx, slidingWindowScript).Result()
	rl.slidingWindowCheckSHA, _ = c.ScriptLoad(ctx, slidingWindowCheckScript).Result()
	rl.slidingWindowRecordSHA, _ = c.ScriptLoad(ctx, slidingWindowRecordScript).Result()
}

func (rl *RedisLimiter) Allow(ctx context.Context, key string, opts ...Option) (bool, error) {
	// 默认配置
	config := &Config{
		Capacity:  10,
		Rate:      1,
		Requested: 1,
	}

	// 应用选项模式
	for _, opt := range opts {
		opt(config)
	}

	// 执行限流
	result, err := rl.client.EvalSha(
		ctx,
		rl.limitScriptSHA,
		[]string{key},
		config.Requested,
		config.Rate,
		config.Capacity,
	).Int()

	if err != nil {
		if strings.HasPrefix(err.Error(), "NOSCRIPT ") {
			result, err := rl.client.Eval(
				ctx,
				rateLimitScript,
				[]string{key},
				config.Requested,
				config.Rate,
				config.Capacity,
			).Int()
			if err != nil {
				return false, fmt.Errorf("rate limit failed: %w", err)
			}
			return result == 1, nil
		}
		return false, fmt.Errorf("rate limit failed: %w", err)
	}
	return result == 1, nil
}

// Config 配置选项模式
type Config struct {
	Capacity  int64
	Rate      int64
	Requested int64
}

type Option func(*Config)

func WithCapacity(c int64) Option {
	return func(cfg *Config) { cfg.Capacity = c }
}

func WithRate(r int64) Option {
	return func(cfg *Config) { cfg.Rate = r }
}

func WithRequested(n int64) Option {
	return func(cfg *Config) { cfg.Requested = n }
}
