# RPM 限速原子化修复 — 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 修复 issue #2071：把 Redis 后端 4 处 TOCTOU 限速器替换为原子 Lua 脚本，行为与现有 List 滑动窗口语义 100% 兼容；新增 miniredis 并发测试覆盖 Redis 路径。

**Architecture:** `common/limiter` 包内新增 3 个 Lua 脚本（`sliding_window` / `sliding_window_check` / `sliding_window_record`）+ 对应 helper 函数，复用现有 `RedisLimiter` 单例与 `once.Do` 加载模式。`middleware/rate-limit.go` 与 `middleware/model-rate-limit.go` 的 5 处 Redis 分支替换为 helper 调用，键名格式不变。所有 Redis 故障路径统一 fail-closed（500）。EVALSHA 失败时回退 EVAL 兜底 NOSCRIPT。

**Tech Stack:** Go 1.22+, github.com/go-redis/redis/v8 v8.11.5, github.com/gin-gonic/gin, 测试新增 github.com/alicebob/miniredis/v2

**Spec:** `docs/superpowers/specs/2026-06-13-rpm-rate-limit-atomicity-design.md`

**Branch:** `claude/rpm-rate-limiting-concurrency-57aqfa`（任务 0 切出）

---

## 文件结构

| 类型 | 路径 | 责任 |
|---|---|---|
| 新建 | `common/limiter/lua/sliding_window.lua` | 原子滑动窗口（check+write 合一），用于 IP/用户/令牌限速 |
| 新建 | `common/limiter/lua/sliding_window_check.lua` | 仅检查不消耗配额，用于模型成功数限速入口 |
| 新建 | `common/limiter/lua/sliding_window_record.lua` | 仅记录一次，用于模型成功数 c.Next() 后 |
| 新建 | `common/limiter/sliding_window.go` | helper 三个函数 + NOSCRIPT 兜底 |
| 改 | `common/limiter/limiter.go` | RedisLimiter 加 3 个 SHA 字段；once.Do 内 ScriptLoad |
| 改 | `middleware/rate-limit.go` | 3 处 Redis 分支调 SlidingWindowAllow |
| 改 | `middleware/model-rate-limit.go` | 成功数限速改用 Check + Record |
| 改 | `middleware/rate_limit_test.go` | 移除全局 RedisEnabled=false，加 miniredis setup helper |
| 新建 | `common/limiter/sliding_window_test.go` | helper 层测试（7 个用例） |
| 新建 | `middleware/model_rate_limit_test.go` | 模型限速专项测试（3 个用例） |
| 改 | `go.mod` / `go.sum` | 新增 miniredis/v2（test 域） |
| 改 | `CHANGELOG.md` | 修复条目 |

---

## Task 0: 切分支与 worktree

**Files:**
- 无源码改动；仅准备工作环境

- [ ] **Step 1: 在主仓库内切目标分支并推到远端**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git checkout -b claude/rpm-rate-limiting-concurrency-57aqfa
git push -u origin claude/rpm-rate-limiting-concurrency-57aqfa
```

预期：远端 branch 创建成功，本地 HEAD 在 `claude/rpm-rate-limiting-concurrency-57aqfa`。

- [ ] **Step 2: 创建 worktree**

按 CLAUDE.md 工作区隔离守则，所有后续任务在 worktree 内执行。

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git worktree add ../new-api.rpm-rate-limit claude/rpm-rate-limiting-concurrency-57aqfa
cd ../new-api.rpm-rate-limit
git status
```

预期：`On branch claude/rpm-rate-limiting-concurrency-57aqfa`，nothing to commit。后续所有 Task 的相对路径都基于 `../new-api.rpm-rate-limit/`。

- [ ] **Step 3: 拉取设计文档到当前分支（如缺）**

```bash
ls docs/superpowers/specs/2026-06-13-rpm-rate-limit-atomicity-design.md
```

预期：文件存在（main 分支已提交，分支应继承）。

---

## Commit 1 — `feat(common/limiter): 新增滑动窗口原子限速器`

> 本 commit 自包含：helper + Lua + 测试一起进，middleware 一行不动。
> commit 边界：Task 1 ~ Task 5 全部完成后，一次性 commit。

## Task 1: 引入 miniredis/v2 测试依赖

**Files:**
- Modify: `go.mod`
- Modify: `go.sum`

- [ ] **Step 1: 添加依赖**

```bash
cd ../new-api.rpm-rate-limit
go get github.com/alicebob/miniredis/v2@v2.31.0
```

预期：`go.mod` 多一行 `github.com/alicebob/miniredis/v2 v2.31.0`（间接依赖也写入），`go.sum` 同步更新。

- [ ] **Step 2: 验证依赖可用**

```bash
go build ./...
```

预期：无 compile 错误（miniredis 仅作 test 域使用，但 `go build` 仍要通过）。

## Task 2: 编写 sliding_window.lua（IP/用户/令牌路径）

**Files:**
- Create: `common/limiter/lua/sliding_window.lua`

- [ ] **Step 1: 创建脚本文件**

```lua
-- 原子滑动窗口限速
-- KEYS[1] : 限速键（list 结构，与现有键格式 100% 兼容）
-- ARGV[1] : max         最大请求数
-- ARGV[2] : window_sec  窗口长度（秒）
-- ARGV[3] : expire_sec  键 TTL（秒）
-- 返回    : 1 = 允许 / 0 = 拒绝

local key        = KEYS[1]
local max        = tonumber(ARGV[1])
local window_sec = tonumber(ARGV[2])
local expire_sec = tonumber(ARGV[3])

local now = tonumber(redis.call('TIME')[1])
local len = redis.call('LLEN', key)

if len < max then
    redis.call('LPUSH', key, now)
    redis.call('LTRIM', key, 0, max - 1)
    redis.call('EXPIRE', key, expire_sec)
    return 1
end

local oldest_raw = redis.call('LINDEX', key, -1)
local oldest = tonumber(oldest_raw)

-- 旧版本写入的字符串时间戳 → tonumber == nil → 视为窗口已过期
if oldest == nil or (now - oldest) >= window_sec then
    redis.call('LPUSH', key, now)
    redis.call('LTRIM', key, 0, max - 1)
    redis.call('EXPIRE', key, expire_sec)
    return 1
end

redis.call('EXPIRE', key, expire_sec)
return 0
```

- [ ] **Step 2: 静态校验**

```bash
test -f common/limiter/lua/sliding_window.lua && wc -l common/limiter/lua/sliding_window.lua
```

预期：行数 ~30。

## Task 3: 编写 sliding_window_check.lua 与 sliding_window_record.lua

**Files:**
- Create: `common/limiter/lua/sliding_window_check.lua`
- Create: `common/limiter/lua/sliding_window_record.lua`

- [ ] **Step 1: 创建 check 脚本**

```lua
-- 仅检查长度与最旧元素是否过期，不消耗配额
-- KEYS[1] : 限速键
-- ARGV[1] : max          最大请求数（0 = 不限制）
-- ARGV[2] : window_sec   窗口长度（秒）
-- ARGV[3] : expire_sec   键 TTL（秒）
-- 返回    : 1 = 可放行 / 0 = 已满未过期

local key        = KEYS[1]
local max        = tonumber(ARGV[1])
local window_sec = tonumber(ARGV[2])
local expire_sec = tonumber(ARGV[3])

if max == 0 then return 1 end

local now = tonumber(redis.call('TIME')[1])
local len = redis.call('LLEN', key)
if len < max then
    redis.call('EXPIRE', key, expire_sec)
    return 1
end

local oldest = tonumber(redis.call('LINDEX', key, -1))
if oldest == nil or (now - oldest) >= window_sec then
    redis.call('EXPIRE', key, expire_sec)
    return 1
end

redis.call('EXPIRE', key, expire_sec)
return 0
```

写到 `common/limiter/lua/sliding_window_check.lua`。

- [ ] **Step 2: 创建 record 脚本**

```lua
-- 记录一次成功完成事件
-- KEYS[1] : 限速键
-- ARGV[1] : max         上限（用于 LTRIM 截断）
-- ARGV[2] : expire_sec  键 TTL（秒）
-- 返回    : 1（恒返回，调用方按 error 路径处理失败）

local key        = KEYS[1]
local max        = tonumber(ARGV[1])
local expire_sec = tonumber(ARGV[2])
local now = tonumber(redis.call('TIME')[1])

redis.call('LPUSH', key, now)
redis.call('LTRIM', key, 0, max - 1)
redis.call('EXPIRE', key, expire_sec)
return 1
```

写到 `common/limiter/lua/sliding_window_record.lua`。

- [ ] **Step 3: 校验文件存在**

```bash
ls common/limiter/lua/sliding_window_check.lua common/limiter/lua/sliding_window_record.lua
```

预期：两个文件都存在。

## Task 4: 扩展 RedisLimiter 加载新脚本 + 测试钩子

**Files:**
- Modify: `common/limiter/limiter.go`

- [ ] **Step 1: 改 RedisLimiter 结构体与 New 函数**

读现有 `common/limiter/limiter.go`，把 `RedisLimiter` 结构体和 `New` 函数替换为：

```go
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
			common.SysLog(fmt.Sprintf("Failed to load rate limit script: %v", err))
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
```

注意：`slidingWindowScript` / `slidingWindowCheckScript` / `slidingWindowRecordScript` 这三个变量在下个 Task 5 才定义；本 Task 编辑后**暂时编译不过**，Task 5 提交即可。如希望中途也能编译，把 Task 4 与 Task 5 合并执行后再编译。

- [ ] **Step 2: 不要单独编译，等 Task 5 完成后一起编译**

跳过 `go build`，由 Task 5 收尾。

## Task 5: 编写 sliding_window.go helper

**Files:**
- Create: `common/limiter/sliding_window.go`

- [ ] **Step 1: 写 helper 文件**

```go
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
```

- [ ] **Step 2: 编译**

```bash
go build ./common/limiter/...
```

预期：通过；如失败检查 import 是否齐全。

## Task 6: helper 层测试 — `common/limiter/sliding_window_test.go`

**Files:**
- Create: `common/limiter/sliding_window_test.go`

- [ ] **Step 1: 写 setupRedis test helper 与基本用例**

```go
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

// setupRedis 启 miniredis、构造 client 并预热脚本，返回 (mr, client, limiter, cleanup)。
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
	for i := 0; i < 5; i++ {
		_, _ = rl.SlidingWindowAllow(ctx, "k", 5, 60, 600)
	}
	mr.FastForward(61 * time.Second)
	ok, err := rl.SlidingWindowAllow(ctx, "k", 5, 60, 600)
	if err != nil || !ok {
		t.Fatalf("after window expired: ok=%v err=%v", ok, err)
	}
}
```

- [ ] **Step 2: 跑测试**

```bash
go test ./common/limiter/ -run "TestSlidingWindow_(BelowMax|AtMax_NotExpired|AtMax_Expired)" -v
```

预期：3 条全 PASS。

- [ ] **Step 3: 追加 LegacyStringTimestamp 用例**

在 `common/limiter/sliding_window_test.go` 末尾追加：

```go
func TestSlidingWindow_LegacyStringTimestamp(t *testing.T) {
	_, client, rl := setupRedis(t)
	ctx := context.Background()
	// 模拟旧版本写入：填满 5 个非数字字符串时间戳
	for i := 0; i < 5; i++ {
		client.LPush(ctx, "k", "2026-06-13T15:04:05.000Z")
	}
	// 此时 LLEN=5，最旧 LINDEX -1 是字符串 → tonumber == nil → 兜底放行
	ok, err := rl.SlidingWindowAllow(ctx, "k", 5, 60, 600)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if !ok {
		t.Fatalf("legacy string timestamp should be treated as expired")
	}
}
```

- [ ] **Step 4: 追加 Concurrent 用例**

```go
func TestSlidingWindow_Concurrent(t *testing.T) {
	_, _, rl := setupRedis(t)
	ctx := context.Background()
	const n = 100
	const max = 10
	var accepted int64
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			ok, err := rl.SlidingWindowAllow(ctx, "ck", max, 60, 600)
			if err == nil && ok {
				atomic.AddInt64(&accepted, 1)
			}
		}()
	}
	wg.Wait()
	if accepted != max {
		t.Fatalf("expected exactly %d accepted, got %d", max, accepted)
	}
}
```

- [ ] **Step 5: 追加 NoScriptFallback 用例**

```go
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
```

> 注：本 Task 顶部的 import 段不需 `"strings"`，`isNoScriptErr` 在 helper 文件里使用 strings，测试文件不直接用。

- [ ] **Step 6: 追加 CheckRecordSplit 用例**

```go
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
```

- [ ] **Step 7: 跑全部用例**

```bash
go test ./common/limiter/ -race -v
```

预期：6 条全 PASS。如果 `var _ = strings.Contains` 触发 lint 噪音可删除（前提是 import 不再列 strings）。

## Task 7: Commit 1 收尾

- [ ] **Step 1: 验证 Commit 1 范围**

```bash
git status --short
```

预期出现：

```
M  common/limiter/limiter.go
?? common/limiter/lua/sliding_window.lua
?? common/limiter/lua/sliding_window_check.lua
?? common/limiter/lua/sliding_window_record.lua
?? common/limiter/sliding_window.go
?? common/limiter/sliding_window_test.go
M  go.mod
M  go.sum
```

无 `middleware/*` 改动。

- [ ] **Step 2: 跑完整 limiter 包测试**

```bash
go test ./common/limiter/ -race -count=1 -v
```

预期：全 PASS。

- [ ] **Step 3: 全仓 build**

```bash
go build ./...
```

预期：通过。

- [ ] **Step 4: Commit**

```bash
git add common/limiter/lua/sliding_window.lua \
        common/limiter/lua/sliding_window_check.lua \
        common/limiter/lua/sliding_window_record.lua \
        common/limiter/sliding_window.go \
        common/limiter/sliding_window_test.go \
        common/limiter/limiter.go \
        go.mod go.sum

git commit -m "feat(common/limiter): 新增滑动窗口原子限速器

- 三个 Lua 脚本 sliding_window / _check / _record，原子完成 check+write
- 复用 RedisLimiter 单例与 once.Do 加载模式
- helper 内置 NOSCRIPT 兜底回退 EVAL
- 旧字符串时间戳兜底为窗口已过期
- SwapClientForTest 测试钩子，绕开 once.Do 单例污染
- 引入 alicebob/miniredis/v2 测试依赖
- 7 个用例覆盖正常路径 / 过期 / 旧值 / 并发 / NOSCRIPT / Check-Record 拆分

关联 spec: docs/superpowers/specs/2026-06-13-rpm-rate-limit-atomicity-design.md
关联 issue: #2071

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Commit 2 — `fix(middleware/rate-limit): Redis 限速器原子化，消除 TOCTOU`

> Task 8 ~ Task 12 完成后一次性 commit。

## Task 8: 改造 redisRateLimiter（IP 维度）

**Files:**
- Modify: `middleware/rate-limit.go`（22-66 行附近）

- [ ] **Step 1: 替换函数体**

把 `redisRateLimiter` 函数（当前依靠 `LLen → LPush/LIndex+Parse+LTrim`）替换为：

```go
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
```

- [ ] **Step 2: 调整 import**

`middleware/rate-limit.go` import 段加：

```go
"github.com/QuantumNous/new-api/common/limiter"
```

如有 `fmt` 仅用于 `fmt.Println` 且本函数已是唯一引用点，**不要**急着移除（其他函数仍用 fmt.Sprintf）。检查后再决定。

- [ ] **Step 3: 编译**

```bash
go build ./middleware/...
```

预期：通过。

## Task 9: 改造 userRedisRateLimiter（用户维度）

**Files:**
- Modify: `middleware/rate-limit.go`（约 155-200 行 `userRedisRateLimiter` 函数）

- [ ] **Step 1: 替换函数体**

```go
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
```

调用方（`userRateLimitFactory`）传入的 `key` 格式 `rateLimit:%s:user:%d` 不变。

- [ ] **Step 2: 编译**

```bash
go build ./middleware/...
```

预期：通过。

## Task 10: 改造 userRedisRateLimitCheck（TokenRateLimit 用）

**Files:**
- Modify: `middleware/rate-limit.go`（约 211-235 行 `userRedisRateLimitCheck` 函数）

- [ ] **Step 1: 替换函数体**

```go
func userRedisRateLimitCheck(ctx context.Context, key string, maxRequestNum int, duration int64) (allowed bool, ok bool) {
	expire := int64(common.RateLimitKeyExpirationDuration / time.Second)
	rl := limiter.New(ctx, common.RDB)
	a, err := rl.SlidingWindowAllow(ctx, key, int64(maxRequestNum), duration, expire)
	if err != nil {
		return false, false
	}
	return a, true
}
```

返回签名 `(allowed, ok bool)` 与原函数完全一致；`TokenRateLimit` 调用点无需改动。

- [ ] **Step 2: 编译**

```bash
go build ./middleware/...
```

预期：通过。

- [ ] **Step 3: 检查 timeFormat 是否还有引用**

`time.Parse(timeFormat, ...)` 在 rate-limit.go 中已无引用；但 `timeFormat` 被 `model-rate-limit.go` 仍引用（Task 13 才会清理）。**保留** `var timeFormat` 不动。

```bash
grep -n "timeFormat" middleware/rate-limit.go middleware/model-rate-limit.go
```

预期：rate-limit.go 仅剩声明行；model-rate-limit.go 仍有引用。

## Task 11: 改造 rate_limit_test.go 用例（移除全局 RedisEnabled=false）

**Files:**
- Modify: `middleware/rate_limit_test.go`

- [ ] **Step 1: 改 init 与新增 setup helper**

把 `init()` 中的 `common.RedisEnabled = false` 删掉。在文件顶部 `init` 后追加 helper：

```go
import (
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
	_ = limiter.New(context.Background(), common.RDB)
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RDB = prevRDB
		common.RedisEnabled = prevEnabled
	})
	return mr
}
```

注意：top of file 加 `"context"` import。

> ⚠ once.Do 单例陷阱：`limiter.New` 全局只 once。如果 Test A 的 client 在 cleanup 中关闭，Test B 拿到的 instance 持有的还是 A 的 client。需在 setUpRedis 内显式替换：

```go
// setUpRedis 末尾追加（在预热之后）
if rl := limiter.New(context.Background(), common.RDB); rl != nil {
	rl.SwapClientForTest(context.Background(), common.RDB)
}
```

`SwapClientForTest` 已在 Task 4 中定义（Commit 1 已含），本 Task 直接调用即可。

- [ ] **Step 2: 现有 5 个内存版用例改用 setUpMemory**

每个 Test 函数体头部加：

```go
setUpMemory(t)
```

例如 `TestTokenRateLimit_DisabledWhenRPMZero`：

```go
func TestTokenRateLimit_DisabledWhenRPMZero(t *testing.T) {
	setUpMemory(t)
	r := newTokenRateLimitRouter(1001, 0)
	for i := 0; i < 1000; i++ {
		if code := doGet(t, r); code != http.StatusOK {
			t.Fatalf("iter %d: expected 200, got %d", i, code)
		}
	}
}
```

5 处都改：`DisabledWhenRPMZero` / `DisabledWhenTokenIdZero` / `LimitEnforced` / `PerTokenIsolation` / `ConcurrentSafety`。

- [ ] **Step 3: 跑现有测试确保不退化**

```bash
go test ./middleware/ -run "TestTokenRateLimit_(DisabledWhenRPMZero|DisabledWhenTokenIdZero|LimitEnforced|PerTokenIsolation|ConcurrentSafety)" -race -v
```

预期：5 条全 PASS。

## Task 12: 新增 Redis 路径并发用例

**Files:**
- Modify: `middleware/rate_limit_test.go`（在文件末尾追加）

- [ ] **Step 1: TestTokenRateLimit_Redis_LimitEnforced**

```go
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
```

- [ ] **Step 2: TestTokenRateLimit_Redis_Concurrent**

```go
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
```

- [ ] **Step 3: TestTokenRateLimit_Redis_PerTokenIsolation**

```go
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
```

- [ ] **Step 4: TestTokenRateLimit_Redis_FailClosed**

```go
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
```

- [ ] **Step 5: 跑全部 Redis 版用例**

```bash
go test ./middleware/ -run "TestTokenRateLimit_Redis_" -race -v
```

预期：4 条全 PASS。`Concurrent` 用例必须严格 `accepted == 10`（这是修复的核心证据）。

- [ ] **Step 6: 跑全部 middleware 测试 + race**

```bash
go test ./middleware/ -race -count=1 -v
```

预期：所有 rate_limit 相关用例 PASS（model-rate-limit 测试还没加，是空集）。

## Task 13: Commit 2 收尾

- [ ] **Step 1: 验证范围**

```bash
git status --short
```

预期：

```
M  middleware/rate-limit.go
M  middleware/rate_limit_test.go
```

无 `model-rate-limit.go` 改动，无 `common/limiter/*` 改动（SwapClientForTest 在 Commit 1 已含）。

- [ ] **Step 2: build + test**

```bash
go build ./... && go test ./middleware/ ./common/limiter/ -race -count=1
```

预期：全 PASS。

- [ ] **Step 3: Commit**

```bash
git add middleware/rate-limit.go middleware/rate_limit_test.go

git commit -m "fix(middleware/rate-limit): Redis 限速器原子化，消除 TOCTOU

- redisRateLimiter / userRedisRateLimiter / userRedisRateLimitCheck 三处
  改用 limiter.SlidingWindowAllow（单次 EVALSHA 原子完成）
- 键名 / 键结构 / 过期时间均不变；行为兼容现有 List 滑动窗口
- Redis 故障一律 fail-closed (500)，与已有主流路径一致
- 移除 rate_limit_test.go 全局 RedisEnabled=false，改 per-test setup
- 新增 4 个 Redis 路径用例（LimitEnforced / Concurrent / PerTokenIsolation / FailClosed）
- 并发用例严格断言 accepted==max，可作为 issue #2071 的回归基线

关联 spec: docs/superpowers/specs/2026-06-13-rpm-rate-limit-atomicity-design.md
关联 issue: #2071

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Commit 3 — `fix(middleware/model-rate-limit): 成功数限速 check/record 原子化`

> Task 14 ~ Task 17 完成后一次性 commit。

## Task 14: 改造 redisRateLimitHandler

**Files:**
- Modify: `middleware/model-rate-limit.go`

- [ ] **Step 1: 替换 redisRateLimitHandler 函数体**

```go
func redisRateLimitHandler(duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	return func(c *gin.Context) {
		userId := strconv.Itoa(c.GetInt("id"))
		ctx := context.Background()
		rl := limiter.New(ctx, common.RDB)

		expireSec := int64((time.Duration(setting.ModelRequestRateLimitDurationMinutes) * time.Minute) / time.Second)

		// 1. 检查成功请求数限制（原子 check，不消耗配额）
		successKey := fmt.Sprintf("rateLimit:%s:%s", ModelRequestRateLimitSuccessCountMark, userId)
		if successMaxCount > 0 {
			allowed, err := rl.SlidingWindowCheck(ctx, successKey, int64(successMaxCount), duration, expireSec)
			if err != nil {
				common.SysError("model rate limit check failed: " + err.Error())
				abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
				return
			}
			if !allowed {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests,
					fmt.Sprintf("您已达到请求数限制：%d分钟内最多请求%d次",
						setting.ModelRequestRateLimitDurationMinutes, successMaxCount))
				return
			}
		}

		// 2. 检查总请求数限制（令牌桶分支保持不变）
		if totalMaxCount > 0 {
			totalKey := fmt.Sprintf("rateLimit:%s", userId)
			tb := limiter.New(ctx, common.RDB)
			allowed, err := tb.Allow(
				ctx,
				totalKey,
				limiter.WithCapacity(int64(totalMaxCount)*duration),
				limiter.WithRate(int64(totalMaxCount)),
				limiter.WithRequested(duration),
			)
			if err != nil {
				common.SysError("model total rate limit check failed: " + err.Error())
				abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
				return
			}
			if !allowed {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests,
					fmt.Sprintf("您已达到总请求数限制：%d分钟内最多请求%d次，包括失败次数，请检查您的请求是否正确",
						setting.ModelRequestRateLimitDurationMinutes, totalMaxCount))
				return
			}
		}

		// 3. 处理请求
		c.Next()

		// 4. 仅在成功（status<400）时记录成功数（原子 record）
		if successMaxCount > 0 && c.Writer.Status() < 400 {
			if err := rl.SlidingWindowRecord(ctx, successKey, int64(successMaxCount), expireSec); err != nil {
				common.SysError("model rate limit record failed: " + err.Error())
			}
		}
	}
}
```

- [ ] **Step 2: 删除旧函数 checkRedisRateLimit / recordRedisRequest**

确认外部无引用：

```bash
grep -rn "checkRedisRateLimit\|recordRedisRequest" --include="*.go" .
```

预期：仅在 `model-rate-limit.go` 自身出现。删除这两个函数定义。

- [ ] **Step 3: 调整 import**

`model-rate-limit.go` 现引用 `time`、`fmt`、`net/http`、`strconv`、`context`、`common`、`common/limiter`、`constant`、`setting`、`gin`。已无 `redis/v8` 直接调用 → 删除：

```go
"github.com/go-redis/redis/v8"
```

如有 `timeFormat` 引用（旧的 `time.Parse`），全部删除。

```bash
grep -n "timeFormat\|redis.Client" middleware/model-rate-limit.go
```

预期：只剩 `var timeFormat` 在 `rate-limit.go`（rate-limit 自身已不用，但保留声明无副作用），`model-rate-limit.go` 不再引用。

- [ ] **Step 4: 编译**

```bash
go build ./middleware/...
```

预期：通过。

## Task 15: 清理 timeFormat（可选小整理）

**Files:**
- Modify: `middleware/rate-limit.go`

- [ ] **Step 1: 检查 timeFormat 现状**

```bash
grep -n "timeFormat" middleware/*.go
```

如果已无任何 `time.Parse(timeFormat, ...)` 引用：

- [ ] **Step 2: 删除变量声明（仅当确认无引用）**

```bash
# 找位置后人工删 `var timeFormat = "2006-01-02T15:04:05.000Z"` 行
```

如担心动到不必要的代码，跳过本 Task。本 Task 是 nice-to-have，不影响主修复。

## Task 16: 新增 model_rate_limit_test.go

**Files:**
- Create: `middleware/model_rate_limit_test.go`

> 此文件不存在，全新创建。共享 `rate_limit_test.go` 的 `setUpRedis`/`setUpMemory`，因同包同源。

- [ ] **Step 1: 写测试骨架与 router 工厂**

```go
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
// /test 路由由 testHandler 控制返回码（默认 200）。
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
```

- [ ] **Step 2: TestModelRateLimit_Redis_SuccessCountAtomic（核心 bug 回归）**

```go
func TestModelRateLimit_Redis_SuccessCountAtomic(t *testing.T) {
	setUpRedis(t)
	withModelRateLimitConfig(t, true, 1, 0, 10) // total=0 关令牌桶，success=10

	r := newModelRateLimitRouter(7001, func(c *gin.Context) {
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

	// 由于 Q3 决策 A：成功完成数语义不强制 in-flight。
	// 但每次 record 后下一波 check 必拒，所以总 200 数应该 ≥ 10（首批同时通过 check）
	// 但绝不可能像 bug 时期那样接近 100。
	// 严格断言：accepted ≤ 10 + 并发批次容差。
	// 实际上 record 也是 LTRIM(max-1) 截断，最终 200 数应严格 ≤ 10 * 2 = 20（极保守）。
	if ok200 > 20 {
		t.Fatalf("expected <=20 successful (atomic check+record), got %d (TOCTOU regression?)", ok200)
	}
	if ok200 < 10 {
		t.Fatalf("expected >=10 successful (warmup batch), got %d", ok200)
	}
}
```

> ⚠ 这个用例的断言比较宽（`<=20`），原因是 §5.4 决策 A 不强制 in-flight。如果你想要严格 `==10`，应选决策 B（入场即计数），但那不在本次范围。本断言能保证修复后不再退化为接近 100 的 bug 行为，足够作为回归基线。

- [ ] **Step 3: TestModelRateLimit_Redis_RecordOnlyOn200**

```go
func TestModelRateLimit_Redis_RecordOnlyOn200(t *testing.T) {
	setUpRedis(t)
	withModelRateLimitConfig(t, true, 1, 0, 3)

	// handler 永远返回 500
	r := newModelRateLimitRouter(7002, func(c *gin.Context) {
		c.Status(http.StatusInternalServerError)
	})

	// 打 10 次都应该「入场放行 + 上游 500」，且不消耗成功配额
	for i := 0; i < 10; i++ {
		if code := doModelGet(t, r); code != http.StatusInternalServerError {
			t.Fatalf("iter %d: expected 500 (handler-driven), got %d", i, code)
		}
	}

	// 切换 handler 为 200，仍应能成功 3 次后被拒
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
```

- [ ] **Step 4: TestModelRateLimit_Redis_FailClosed**

```go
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
```

- [ ] **Step 5: 跑全部 model 测试**

```bash
go test ./middleware/ -run "TestModelRateLimit_Redis_" -race -count=1 -v
```

预期：3 条全 PASS。

## Task 17: Commit 3 收尾

- [ ] **Step 1: 验证范围**

```bash
git status --short
```

预期：

```
M  middleware/model-rate-limit.go
?? middleware/model_rate_limit_test.go
```

（如 Task 15 删了 timeFormat 也算入。）

- [ ] **Step 2: 全测试 + race**

```bash
go build ./... && go test ./middleware/ ./common/limiter/ -race -count=1
```

预期：全 PASS。

- [ ] **Step 3: Commit**

```bash
git add middleware/model-rate-limit.go middleware/model_rate_limit_test.go

git commit -m "fix(middleware/model-rate-limit): 成功数限速 check/record 原子化

- redisRateLimitHandler 的 checkRedisRateLimit + recordRedisRequest
  替换为 limiter.SlidingWindowCheck + SlidingWindowRecord
- 删除旧的 checkRedisRateLimit / recordRedisRequest 函数
- 维持现有「成功完成数 <= N」语义；不强制 in-flight
- Redis 故障 fail-closed (500)
- 新增 model_rate_limit_test.go 三个用例
  * SuccessCountAtomic：100 并发，断言 200 数 <=20（修复前接近 100）
  * RecordOnlyOn200：上游 500 不消耗配额；切回 200 仍能精确 3 次后被拒
  * FailClosed：Redis 关停后返 500

关联 spec: docs/superpowers/specs/2026-06-13-rpm-rate-limit-atomicity-design.md
关联 issue: #2071

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Commit 4 — `docs(rate-limit): CHANGELOG`

## Task 18: 更新 CHANGELOG.md

**Files:**
- Modify: `CHANGELOG.md`

- [ ] **Step 1: 检查 CHANGELOG 当前结构**

```bash
head -30 CHANGELOG.md
```

观察现有版本号与 Bug Fix 段落的写法（项目用中文还是英文）。

- [ ] **Step 2: 在最近的 Unreleased / 最新版本下加条目**

参考写法（与项目实际格式对齐）：

```markdown
## Bug Fixes

- 修复高并发下 Redis 后端限速器失效的问题（issue #2071）
  - `redisRateLimiter` / `userRedisRateLimiter` / `userRedisRateLimitCheck`：原子滑动窗口
  - 模型成功数限速：check 与 record 各自原子，消除 LLen→LPush 的 TOCTOU 竞态
  - 行为完全兼容现有窗口语义，不影响管理员配置语义
```

- [ ] **Step 3: Commit**

```bash
git add CHANGELOG.md

git commit -m "docs(rate-limit): CHANGELOG 修复条目

关联 spec: docs/superpowers/specs/2026-06-13-rpm-rate-limit-atomicity-design.md
关联 issue: #2071

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 19: 全面回归

**Files:**
- 无源码改动；最终验证

- [ ] **Step 1: 全仓 build**

```bash
go build ./...
```

预期：通过。

- [ ] **Step 2: 全测试 + race**

```bash
go test ./... -race -count=1 2>&1 | tee /tmp/test-output.txt
echo "exit=$?"
```

预期：所有相关包 PASS。如有非本次范围的 unrelated failure（其他模块预存的 flaky test），单独标记并告知用户。

- [ ] **Step 3: 检查 commit 历史**

```bash
git log --oneline main..HEAD
```

预期：4 个 commit（Task 7、13、17、18 各一），顺序如下：

```
<sha> docs(rate-limit): CHANGELOG 修复条目
<sha> fix(middleware/model-rate-limit): 成功数限速 check/record 原子化
<sha> fix(middleware/rate-limit): Redis 限速器原子化，消除 TOCTOU
<sha> feat(common/limiter): 新增滑动窗口原子限速器
```

- [ ] **Step 4: 推到远端**

```bash
git push origin claude/rpm-rate-limiting-concurrency-57aqfa
```

预期：推送成功，远端可见 4 个 commit。

- [ ] **Step 5: 暂不开 PR**

按 spec §7.2，PR 创建留给后续评审环节（gstack-review / gstack-ship）。本计划到 push 即结束。

---

## 风险与回滚

| 场景 | 处置 |
|---|---|
| Commit 1 测试 PASS 但 Commit 2 测试退化 | `git revert` Commit 2，留 Commit 1（helper 闲置无副作用）|
| 上线后 fail-closed 暴增 500 | 查 syslog 中 `rate limit check failed` 错误率，定位 Redis 健康度；回滚至 Commit 1 之前可恢复旧 TOCTOU 实现 |
| 升级窗口期旧字符串时间戳被兜底放过一拨 | spec §4.1 已说明，最多 20 分钟内自然过期，无后续影响 |
| miniredis 与真 Redis 行为差异 | miniredis 串行执行 Lua 是「最严格」假设；真 Redis 单线程执行 Lua 同样原子，无差异 |

---

## 关键约束（实施前再确认一遍）

1. **键名格式不动**：`rateLimit:%s:%s` / `rateLimit:%s:user:%d` / `rateLimit:TR:token:%d` 全部保持
2. **过期时间不动**：`common.RateLimitKeyExpirationDuration`（20 分钟）
3. **fail-closed 一致**：所有 Redis 故障路径返 500，配 `common.SysError` 日志
4. **不动总数令牌桶**：`tb.Allow` 调用一字不改
5. **不改默认配置**：`ModelRequestRateLimitCount` / `ModelRequestRateLimitSuccessCount` 默认值不动
6. **CHANGELOG 写中文**：与仓库现有风格对齐

---

## 实施速查表

| Task | 文件 | 提交 | 验证 |
|---|---|---|---|
| 0 | branch + worktree | — | branch 在远端 |
| 1 | go.mod / go.sum | (合 Commit 1) | go build |
| 2 | sliding_window.lua | (合) | 文件存在 |
| 3 | sliding_window_check/record.lua | (合) | 文件存在 |
| 4 | limiter.go | (合) | (留 Task 5 编译) |
| 5 | sliding_window.go | (合) | go build limiter |
| 6 | sliding_window_test.go | (合) | go test limiter -race |
| 7 | — | **Commit 1** | git status 干净 |
| 8 | rate-limit.go redisRateLimiter | (合 Commit 2) | go build |
| 9 | rate-limit.go userRedisRateLimiter | (合) | go build |
| 10 | rate-limit.go userRedisRateLimitCheck | (合) | go build |
| 11 | rate_limit_test.go setup helper | (合) | 内存版用例 PASS |
| 12 | rate_limit_test.go Redis 用例 | (合) | Redis 用例 PASS |
| 13 | — | **Commit 2** | git status 干净 |
| 14 | model-rate-limit.go | (合 Commit 3) | go build |
| 15 | rate-limit.go (timeFormat 清理，可选) | (合) | grep |
| 16 | model_rate_limit_test.go | (合) | model 用例 PASS |
| 17 | — | **Commit 3** | git status 干净 |
| 18 | CHANGELOG.md | **Commit 4** | git log 4 commit |
| 19 | — | push | 远端可见 |












