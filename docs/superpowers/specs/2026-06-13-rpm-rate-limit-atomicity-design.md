# RPM 限速高并发漏洞 — 原子化修复设计

- 状态: Draft（brainstorm 收尾，待用户复核）
- 日期: 2026-06-13
- 关联 issue: [QuantumNous/new-api#2071](https://github.com/QuantumNous/new-api/issues/2071)（open / `bug` / `stale`）
- 目标分支: `claude/rpm-rate-limiting-concurrency-57aqfa`（待切）
- Owner: chb / Claude
- 范围: 仅修原子性 bug，不动语义、不动配置默认值、不引入新功能

---

## 1. 背景与问题

### 1.1 症状

设置了 RPM 限速，但高并发下不生效。单个用户/令牌远超上限（一秒 300+ 条，实测 1~2 万 RPM）。

### 1.2 根本原因

所有 Redis 后端的限速器都是「非原子的先查后写」（TOCTOU 竞态）。命中位置与症状对应表：

| 限速器 | 函数 | 路径 |
|---|---|---|
| 按令牌 RPM | `userRedisRateLimitCheck` | `middleware/rate-limit.go` |
| Web/API、Critical | `redisRateLimiter` | `middleware/rate-limit.go` |
| Search、Upload、Download（用户维度） | `userRedisRateLimiter` | `middleware/rate-limit.go` |
| 模型成功完成数 | `checkRedisRateLimit` + `recordRedisRequest` | `middleware/model-rate-limit.go` |

前 3 处是 `LLen → LPush/LIndex+Parse+LTrim` 的两次以上 RTT，并发时所有请求读到同一个旧长度，全部放行。模型成功数限速更严重 — check 与 record 之间夹着 `c.Next()`（流式可能几十秒），整个上游处理过程 in-flight 都不计数。

### 1.3 已有的正确工具

- 内存版 `common.InMemoryRateLimiter.Request` 用 `sync.Mutex` 全程加锁，原子安全（仅限单进程）
- 总请求数令牌桶 `common/limiter` + `lua/rate_limit.lua` 用 Lua，原子且正确，但默认 `ModelRequestRateLimitCount = 0` 关着
- 默认开着的恰好是坏的那条（`ModelRequestRateLimitSuccessCount = 1000`）

### 1.4 现有测试为何漏

`middleware/rate_limit_test.go:18` 的 `init()` 强制 `common.RedisEnabled = false`，并发用例 `TestTokenRateLimit_ConcurrentSafety` 只测内存版。Redis 路径完全没有并发覆盖。

---

## 2. 设计目标与决策摘要

| 维度 | 决策 | 备注 |
|---|---|---|
| 窗口语义 | 完全兼容现有 List 滑动窗口 | 不改键结构、不改键名、不改过期时间 |
| Redis 故障策略 | 全面 fail-closed（500） | 与已有主流路径一致，AI 网关误放成本高于误拒 |
| 模型成功数限速语义 | 维持「成功完成数 ≤ N」 | 不改成「入场即计数」，不改管理员配额含义 |
| 限速命中日志 | 不动 | 现状半覆盖（`TokenRateLimit`/模型限速进 syslog，IP 维度不进），本次不扩 |
| 键版本前缀 | 不加 | Lua 内对旧字符串时间戳兜底为「窗口已过期」 |
| 测试依赖 | 引入 miniredis/v2 | 纯 Go，CI 零额外配置 |
| 实施路线 | 双脚本同包独立 SHA | 不改现有 `RedisLimiter` 字段语义，回滚单 commit 即可 |
| NOSCRIPT 兜底 | 顺手做 | EVALSHA 失败时回退 EVAL，避免 Redis 重启后限速失效 |

---

## 3. 架构

### 3.1 模块边界

```
common/limiter/lua/sliding_window.lua          ← 新：原子滑动窗口（check+write 合一）
common/limiter/lua/sliding_window_check.lua    ← 新：仅检查（用于 model 成功数）
common/limiter/lua/sliding_window_record.lua   ← 新：仅记录（用于 model 成功数）
common/limiter/sliding_window.go               ← 新：3 个 helper 函数
common/limiter/limiter.go                      ← 改：RedisLimiter 加 3 个 SHA 字段
middleware/rate-limit.go                       ← 改：3 处 Redis 分支调 SlidingWindowAllow
middleware/model-rate-limit.go                 ← 改：成功数限速改为 Check + Record 两次原子调用
middleware/rate_limit_test.go                  ← 改：去掉全局 RedisEnabled=false，加 Redis 版用例
middleware/model_rate_limit_test.go            ← 新：模型限速专项测试
go.mod / go.sum                                ← 改：引入 alicebob/miniredis/v2（test 域）
```

### 3.2 调用关系

```
gin handler ─┐
             ├─→ middleware.TokenRateLimit ───────────┐
             ├─→ middleware.redisRateLimiter ─────────┤
             ├─→ middleware.userRedisRateLimiter ─────┼─→ limiter.SlidingWindowAllow
             ├─→ middleware.userRedisRateLimitCheck ──┘   (单次 EVALSHA)
             │
             └─→ middleware.redisRateLimitHandler
                   ├─→ limiter.SlidingWindowCheck    (成功数入口检查)
                   ├─→ limiter.RedisLimiter.Allow    (totalMaxCount>0 时走令牌桶，本次不动)
                   └─→ limiter.SlidingWindowRecord   (c.Next 后，仅 status<400 记录)
```

helper 不感知任何上层语义（IP / user / token），输入 `(key, max, windowSec, expireSec)`，调用方负责键名构造与错误响应。

---

## 4. Lua 脚本与 Helper 接口

### 4.1 sliding_window.lua（用于 §3.2 的 IP/用户/令牌限速）

```lua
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

#### 与现有逻辑的语义对照

| 行为分支 | 现有 Go 代码 | 新 Lua 脚本 | 是否一致 |
|---|---|---|---|
| 长度 < max | LPush + Expire | LPUSH + LTRIM + EXPIRE | 一致（LTRIM 是防御，正常路径无副作用） |
| 长度满 + 最旧仍在窗口内 | 仅刷 Expire，返 429 | 仅 EXPIRE，返 0 | 一致 |
| 长度满 + 最旧已过期 | LPush + LTrim + Expire | LPUSH + LTRIM + EXPIRE | 一致 |
| 长度满 + 最旧无法解析 | parse error → 500 | 当作过期，放行 | 改进：升级窗口期不再误伤 |

### 4.2 sliding_window_check.lua / sliding_window_record.lua（用于 §3.4 模型成功数）

`check`：仅判定可否放行，不消耗配额；遇 `tonumber == nil` 同样兜底为可放行。

```lua
local key, max, window_sec, expire_sec = KEYS[1], tonumber(ARGV[1]), tonumber(ARGV[2]), tonumber(ARGV[3])
if max == 0 then return 1 end
local now = tonumber(redis.call('TIME')[1])
local len = redis.call('LLEN', key)
if len < max then
    redis.call('EXPIRE', key, expire_sec); return 1
end
local oldest = tonumber(redis.call('LINDEX', key, -1))
if oldest == nil or (now - oldest) >= window_sec then
    redis.call('EXPIRE', key, expire_sec); return 1
end
redis.call('EXPIRE', key, expire_sec); return 0
```

`record`：单纯记录一次成功完成。

```lua
local key, max, expire_sec = KEYS[1], tonumber(ARGV[1]), tonumber(ARGV[2])
local now = tonumber(redis.call('TIME')[1])
redis.call('LPUSH', key, now)
redis.call('LTRIM', key, 0, max - 1)
redis.call('EXPIRE', key, expire_sec)
return 1
```

### 4.3 Go Helper

```go
// common/limiter/sliding_window.go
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

func (rl *RedisLimiter) SlidingWindowAllow(ctx context.Context, key string, max, windowSec, expireSec int64) (bool, error) {
    return rl.evalShaInt(ctx, rl.slidingWindowSHA, slidingWindowScript, key, max, windowSec, expireSec)
}

func (rl *RedisLimiter) SlidingWindowCheck(ctx context.Context, key string, max, windowSec, expireSec int64) (bool, error) {
    return rl.evalShaInt(ctx, rl.slidingWindowCheckSHA, slidingWindowCheckScript, key, max, windowSec, expireSec)
}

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

`limiter.go` 改动：

```go
type RedisLimiter struct {
    client                 *redis.Client
    limitScriptSHA         string  // 现有：令牌桶
    slidingWindowSHA       string  // 新增
    slidingWindowCheckSHA  string  // 新增
    slidingWindowRecordSHA string  // 新增
}
```

`once.Do` 内追加三次 `ScriptLoad`，加载失败仅 SysLog（与现有令牌桶风格一致），调用时由 NOSCRIPT 兜底兜住。

---

## 5. 调用点改造

### 5.1 `middleware.redisRateLimiter`（IP 维度）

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

键名格式不变（`rateLimit:` + mark + IP）。`fmt.Println` 顺手改为 `common.SysError`，仅本函数；其他文件不变。

### 5.2 `middleware.userRedisRateLimiter`（用户维度）

同 5.1 模板，键由调用方提供（`fmt.Sprintf("rateLimit:%s:user:%d", mark, userId)` 不变）。

### 5.3 `middleware.userRedisRateLimitCheck`（非 abort 风格，TokenRateLimit 用）

```go
func userRedisRateLimitCheck(ctx context.Context, key string, maxRequestNum int, duration int64) (allowed, ok bool) {
    expire := int64(common.RateLimitKeyExpirationDuration / time.Second)
    rl := limiter.New(ctx, common.RDB)
    a, err := rl.SlidingWindowAllow(ctx, key, int64(maxRequestNum), duration, expire)
    if err != nil {
        return false, false
    }
    return a, true
}
```

`TokenRateLimit` 调用方代码不变。

### 5.4 `middleware.redisRateLimitHandler`（模型成功数）

```go
allowed, err := rl.SlidingWindowCheck(ctx, successKey, int64(successMaxCount), duration, expire)
if err != nil {
    abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
    return
}
if !allowed {
    abortWithOpenAiMessage(c, http.StatusTooManyRequests,
        fmt.Sprintf("您已达到请求数限制：%d分钟内最多请求%d次",
            setting.ModelRequestRateLimitDurationMinutes, successMaxCount))
    return
}

// 总数令牌桶分支（totalMaxCount > 0）保持不变

c.Next()

if c.Writer.Status() < 400 {
    if err := rl.SlidingWindowRecord(ctx, successKey, int64(successMaxCount), expire); err != nil {
        common.SysError("rate limit record failed: " + err.Error())
    }
}
```

#### 关于「成功完成数」语义的说明（重要）

方案 A 的本质是「最近 duration 秒内成功完成数 ≤ N」，**不是**「同时 in-flight ≤ N」：

- check 本身原子（消除 LLen→LIndex→Parse 的 TOCTOU）
- record 本身原子
- 还存在的并发窗口：N 个请求**同时**进入 check 时，`len < max` 同时为真，会同时放行 — 这对成功数语义是允许的，因为 max 限制的是「成功完成」事件，不是入场事件
- 后续 record 一旦超过 max，下一波 check 就拒绝
- 真正的 RPM 强制（含 in-flight）需启用总数令牌桶，**不在本次范围**

旧的 `checkRedisRateLimit` / `recordRedisRequest` 函数本次确认外部无引用后删除。

### 5.5 总数令牌桶分支

`model-rate-limit.go:99-119` 的 `tb.Allow` 调用一行不动。

### 5.6 内存路径

`InMemoryRateLimiter.Request` 与 `memoryRateLimitHandler` 一行不动。

---

## 6. 测试

### 6.1 现状清理

`middleware/rate_limit_test.go:18` 的全局 `common.RedisEnabled = false` 移除。改为每个用例 `setUp(t)` 选模式：

```go
func setUpRedis(t *testing.T) *miniredis.Miniredis {
    mr := miniredis.RunT(t)
    common.RDB = redis.NewClient(&redis.Options{Addr: mr.Addr()})
    common.RedisEnabled = true
    t.Cleanup(func() { common.RDB = nil; common.RedisEnabled = false })
    return mr
}

func setUpMemory(t *testing.T) {
    common.RedisEnabled = false
    t.Cleanup(func() { common.RedisEnabled = false })
}
```

### 6.2 helper 层测试 — `common/limiter/sliding_window_test.go`

| 用例 | 断言 |
|---|---|
| `BelowMax` | 连续 push N-1 次都返回 1 |
| `AtMax_NotExpired` | 第 N+1 次返回 0 |
| `AtMax_Expired` | `mr.FastForward(window+1s)` 后新请求返回 1 |
| `LegacyStringTimestamp` | 手动 LPush 字符串时间戳填满后，新请求兜底放行不报错 |
| `Concurrent` | 100 goroutine 同打 max=10，accepted 严格 == 10 |
| `NoScriptFallback` | 调用前 `mr.FlushAll()`，第二次调用仍正确返回 |
| `CheckRecordSplit` | check 通过 N 次都不消耗配额；record N 次后 check 返 0 |

### 6.3 middleware 层测试

#### `middleware/rate_limit_test.go` 扩展（保留 5 个内存版用例）

| 新增用例 | 模式 | 断言 |
|---|---|---|
| `TestTokenRateLimit_Redis_LimitEnforced` | miniredis | 前 N 200，第 N+1 个 429 |
| `TestTokenRateLimit_Redis_Concurrent` | miniredis | 100 goroutine 打 rpm=10，accepted 严格 == 10 |
| `TestTokenRateLimit_Redis_PerTokenIsolation` | miniredis | A 用满后 B 不受影响 |
| `TestTokenRateLimit_Redis_FailClosed` | miniredis（用例内 `mr.Close()`） | 返 500 而非放行 |

#### `middleware/model_rate_limit_test.go`（新建）

| 用例 | 模式 | 断言 |
|---|---|---|
| `TestModelRateLimit_Redis_SuccessCountAtomic` | miniredis | 100 goroutine 打 successCount=10，所有 200 响应总数 ≤ 10 |
| `TestModelRateLimit_Redis_RecordOnlyOn200` | miniredis | handler 返 500 时不消耗配额 |
| `TestModelRateLimit_Redis_FailClosed` | miniredis 关闭后 | 返 500 |

### 6.4 验证命令

```sh
go test ./middleware/... ./common/limiter/...
go test -race ./middleware/... ./common/limiter/...
go build ./...
```

`-race` 必跑。

### 6.5 不在测试范围

- 真 Redis 网络抖动场景（miniredis 不模拟网络）
- 多副本分布式行为（部署侧问题，非脚本问题）
- 性能压测（限速器单次成本 3 RTT → 1 RTT，正向）

---

## 7. 实施粒度

### 7.1 分支与 worktree

切到 `claude/rpm-rate-limiting-concurrency-57aqfa`，全程在 worktree（路径建议 `../new-api.rpm-rate-limit`）内执行。`main` 不动。

### 7.2 提交序列

#### Commit 1 — `feat(common/limiter): 新增滑动窗口原子限速器`

- 新增 `common/limiter/lua/sliding_window.lua`
- 新增 `common/limiter/lua/sliding_window_check.lua`
- 新增 `common/limiter/lua/sliding_window_record.lua`
- 新增 `common/limiter/sliding_window.go`
- 改 `common/limiter/limiter.go`：3 个 SHA 字段 + `once.Do` ScriptLoad
- 加 `common/limiter/sliding_window_test.go`（§6.2 全部用例）
- `go.mod` 引入 `github.com/alicebob/miniredis/v2`

自验：`go test ./common/limiter/... -race` 通过。

#### Commit 2 — `fix(middleware/rate-limit): Redis 限速器原子化，消除 TOCTOU`

- 改造 `redisRateLimiter` / `userRedisRateLimiter` / `userRedisRateLimitCheck` 三处
- 移除 `rate_limit_test.go:18` 的全局 `RedisEnabled=false`
- 新增 §6.3 的 4 个 `TestTokenRateLimit_Redis_*` 用例

自验：`go test ./middleware/... -race` 通过。Redis 版并发用例严格 `accepted == 10`。

#### Commit 3 — `fix(middleware/model-rate-limit): 成功数限速 check/record 原子化`

- `redisRateLimitHandler` 改用 `SlidingWindowCheck` / `SlidingWindowRecord`
- 删除 `checkRedisRateLimit` / `recordRedisRequest`
- 新增 `model_rate_limit_test.go`（§6.3 三个用例）

自验：`go test ./middleware/... -race` 通过。

#### Commit 4 — `docs(rate-limit): CHANGELOG`

- `CHANGELOG.md` 加修复条目
- 设计文档已在 brainstorm 阶段提交，本 commit 仅补 changelog

自验：`go build ./...`。

### 7.3 回滚

任一 commit 出问题，`git revert` 单 commit 即可恢复。Commit 1 自包含，Commit 2/3 即便回滚仅恢复旧 TOCTOU 实现，不修 bug 但语义已知。

### 7.4 上线观察

- syslog：异常 500 增多 = fail-closed 触发，配置 / Redis 健康度待查
- Redis `MEMORY USAGE rateLimit:*` 抽样：键大小应略小（整数 vs 字符串）
- 高并发 RPM 测试：实测 RPM 应 ≈ 配置值（之前是 1~2 万）

---

## 8. 不在范围

- 总数令牌桶默认开关（`ModelRequestRateLimitCount = 0`）— 运维决策，另行讨论
- ZSET 严格滑动窗口算法 — 行为与现状不同
- 渠道级并发限制（[#1730](https://github.com/QuantumNous/new-api/issues/1730) / [#3349](https://github.com/QuantumNous/new-api/issues/3349)）— 新功能
- 令牌桶脚本 `lua/rate_limit.lua:42` 被注释的 `EXPIRE` — 留给令牌桶专项
- Search/Upload/Download 等的 `fmt.Println` 风格统一 — 不属本次 bug 范围
- 限速命中落消费日志表 — 新功能

---

## 9. 待复核要点（用户阅读时建议重点看）

1. §5.4 「成功完成数」语义说明：方案 A 不强制 in-flight，仅约束「成功完成数」
2. §4.1 旧字符串时间戳兜底为「过期放行」：升级窗口期最多有一拨残留请求被刷掉一次
3. §7.2 提交序列：Commit 1 自包含，Commit 2/3 互不依赖
4. §6.3 `_FailClosed` 用例：通过 `mr.Close()` 模拟 Redis 故障，断言 500
