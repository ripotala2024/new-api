package limiter

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
)

//go:embed lua/sliding_window.lua
var slidingWindowScript string

//go:embed lua/sliding_window_check.lua
var slidingWindowCheckScript string

//go:embed lua/sliding_window_record.lua
var slidingWindowRecordScript string

// SlidingWindowAllow 原子滑动窗口判定。
// allowed=false 表示被限速；err != nil 表示 Redis/Lua 故障，调用方按各自 fail-closed 策略处理。
func (rl *RedisLimiter) SlidingWindowAllow(ctx context.Context, key string, max, windowSec, expireSec int64) (bool, error) {
	return rl.evalShaInt(ctx, rl.slidingWindowSHA, slidingWindowScript, key, max, windowSec, expireSec)
}

// SlidingWindowCheck 仅检查不消耗配额（用于 model 成功数限速入口）。
func (rl *RedisLimiter) SlidingWindowCheck(ctx context.Context, key string, max, windowSec, expireSec int64) (bool, error) {
	return rl.evalShaInt(ctx, rl.slidingWindowCheckSHA, slidingWindowCheckScript, key, max, windowSec, expireSec)
}

// SlidingWindowRecord 记录一次成功完成（用于 model 成功数 c.Next() 后）。
func (rl *RedisLimiter) SlidingWindowRecord(ctx context.Context, key string, max, expireSec int64) error {
	_, err := rl.evalShaInt(ctx, rl.slidingWindowRecordSHA, slidingWindowRecordScript, key, max, expireSec)
	return err
}

func (rl *RedisLimiter) evalShaInt(ctx context.Context, sha, script, key string, args ...interface{}) (bool, error) {
	keys := []string{key}
	result, err := rl.client.EvalSha(ctx, sha, keys, args...).Int()
	if err != nil && isNoScriptErr(err) {
		result, err = rl.client.Eval(ctx, script, keys, args...).Int()
	}
	if err != nil {
		return false, fmt.Errorf("rate limit script failed: %w", err)
	}
	return result == 1, nil
}

func isNoScriptErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "NOSCRIPT")
}
