# 渠道并发限流实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 为每个渠道添加并发连接数上限配置，超出时返回 429，保护上游 API 不被打爆。

**Architecture:** 在 Distribute() 中间件选定渠道后，通过 semaphore 机制控制并发数。Redis 模式用 Lua 脚本实现分布式计数，内存模式用 Go channel 实现本地 semaphore。

**Tech Stack:** Go 1.22+, Redis (go-redis), Gin, GORM, React 18, Semi Design

---

## Task 1: 数据库迁移 - 增加 max_concurrency 字段

**Files:**
- Create: `model/migration_add_channel_max_concurrency.go`
- Modify: `model/channel.go:21-58`

**Step 1: 修改 Channel 模型定义**

在 `model/channel.go` 的 `Channel` struct 中增加字段：

```go
type Channel struct {
    // ... 现有字段（Id 到 ChannelInfo）
    MaxConcurrency *int `json:"max_concurrency" gorm:"default:0"`
    
    OtherSettings string `json:"settings" gorm:"column:settings"`
    // ... 其余字段
}
```

插入位置：在 `ChannelInfo` 字段之后，`OtherSettings` 字段之前。

**Step 2: 创建数据库迁移文件**

创建 `model/migration_add_channel_max_concurrency.go`：

```go
package model

func MigrateAddChannelMaxConcurrency() error {
    if DB == nil {
        return nil
    }
    
    // 检查字段是否已存在
    if DB.Migrator().HasColumn(&Channel{}, "max_concurrency") {
        return nil
    }
    
    // 添加字段
    return DB.Migrator().AddColumn(&Channel{}, "max_concurrency")
}
```

**Step 3: 在迁移入口调用**

在 `model/main.go` 的 `InitDB()` 函数中，找到其他迁移调用的位置，添加：

```go
err = MigrateAddChannelMaxConcurrency()
if err != nil {
    common.FatalLog("failed to migrate channel max_concurrency: " + err.Error())
}
```

**Step 4: 测试迁移**

```bash
# 启动服务，观察日志确认迁移成功
go run main.go

# 或者运行测试
go test ./model -run TestMigration -v
```

预期：日志中无错误，数据库 channels 表新增 `max_concurrency` 列。

**Step 5: 提交**

```bash
git add model/channel.go model/migration_add_channel_max_concurrency.go model/main.go
git commit -m "feat(model): add max_concurrency field to Channel"
```

---

## Task 2: 并发控制器 - Redis Lua 脚本

**Files:**
- Create: `common/channel_concurrency/lua/acquire.lua`
- Create: `common/channel_concurrency/lua/release.lua`

**Step 1: 创建目录结构**

```bash
mkdir -p common/channel_concurrency/lua
```

**Step 2: 编写 acquire.lua 脚本**

创建 `common/channel_concurrency/lua/acquire.lua`：

```lua
-- KEYS[1]: channel:concurrency:{channelID}
-- ARGV[1]: maxConcurrency
-- 返回: 1=成功, 0=失败

local key = KEYS[1]
local max = tonumber(ARGV[1])

local current = redis.call('INCR', key)
redis.call('EXPIRE', key, 300)

if current <= max then
    return 1
else
    redis.call('DECR', key)
    return 0
end
```

**Step 3: 编写 release.lua 脚本**

创建 `common/channel_concurrency/lua/release.lua`：

```lua
-- KEYS[1]: channel:concurrency:{channelID}
-- 返回: 当前计数

local key = KEYS[1]
local current = redis.call('DECR', key)

if current < 0 then
    redis.call('DEL', key)
    return 0
end

redis.call('EXPIRE', key, 300)
return current
```

**Step 4: 验证 Lua 脚本语法**

```bash
# 使用 redis-cli 测试脚本
redis-cli --eval common/channel_concurrency/lua/acquire.lua , 10
redis-cli --eval common/channel_concurrency/lua/release.lua
```

预期：无语法错误。

**Step 5: 提交**

```bash
git add common/channel_concurrency/lua/
git commit -m "feat(concurrency): add Redis Lua scripts for channel concurrency control"
```

---

## Task 3: 并发控制器 - Redis 实现

**Files:**
- Create: `common/channel_concurrency/redis.go`

**Step 1: 编写 Redis 实现骨架**

创建 `common/channel_concurrency/redis.go`：

```go
package channel_concurrency

import (
    "context"
    _ "embed"
    "fmt"
    "time"

    "github.com/QuantumNous/new-api/common"
    "github.com/go-redis/redis/v8"
)

//go:embed lua/acquire.lua
var acquireScript string

//go:embed lua/release.lua
var releaseScript string

var (
    acquireScriptSHA string
    releaseScriptSHA string
)

// InitRedisScripts 预加载 Lua 脚本
func InitRedisScripts(ctx context.Context, rdb *redis.Client) error {
    var err error
    acquireScriptSHA, err = rdb.ScriptLoad(ctx, acquireScript).Result()
    if err != nil {
        return fmt.Errorf("failed to load acquire script: %w", err)
    }
    
    releaseScriptSHA, err = rdb.ScriptLoad(ctx, releaseScript).Result()
    if err != nil {
        return fmt.Errorf("failed to load release script: %w", err)
    }
    
    return nil
}

func redisKey(channelID int) string {
    return fmt.Sprintf("channel:concurrency:%d", channelID)
}
```

**Step 2: 实现 tryAcquireRedis**

在同一文件中添加：

```go
func tryAcquireRedis(ctx context.Context, channelID int, maxConcurrency int) (func(), bool) {
    rdb := common.RDB
    key := redisKey(channelID)
    
    result, err := rdb.EvalSha(ctx, acquireScriptSHA, []string{key}, maxConcurrency).Int()
    if err != nil {
        common.SysError(fmt.Sprintf("redis acquire failed for channel %d: %v", channelID, err))
        return nil, false
    }
    
    if result == 1 {
        release := func() {
            releaseCtx := context.Background()
            _, err := rdb.EvalSha(releaseCtx, releaseScriptSHA, []string{key}).Result()
            if err != nil {
                common.SysError(fmt.Sprintf("redis release failed for channel %d: %v", channelID, err))
            }
        }
        return release, true
    }
    
    return nil, false
}
```

**Step 3: 提交**

```bash
git add common/channel_concurrency/redis.go
git commit -m "feat(concurrency): implement Redis-based channel concurrency control"
```

---

## Task 4: 并发控制器 - 内存实现

**Files:**
- Create: `common/channel_concurrency/memory.go`

**Step 1: 编写内存管理器结构**

创建 `common/channel_concurrency/memory.go`：

```go
package channel_concurrency

import (
    "sync"
)

type ChannelConcurrencyManager struct {
    mu         sync.RWMutex
    semaphores map[int]chan struct{}
}

var memoryManager = &ChannelConcurrencyManager{
    semaphores: make(map[int]chan struct{}),
}
```

**Step 2: 实现 getOrCreateSemaphore**

在同一文件中添加：

```go
func (m *ChannelConcurrencyManager) getOrCreateSemaphore(channelID int, capacity int) chan struct{} {
    m.mu.RLock()
    sem, exists := m.semaphores[channelID]
    m.mu.RUnlock()
    
    if exists {
        return sem
    }
    
    m.mu.Lock()
    defer m.mu.Unlock()
    
    // Double-check
    if sem, exists := m.semaphores[channelID]; exists {
        return sem
    }
    
    sem = make(chan struct{}, capacity)
    m.semaphores[channelID] = sem
    return sem
}
```

**Step 3: 实现 tryAcquireMemory**

在同一文件中添加：

```go
func tryAcquireMemory(channelID int, maxConcurrency int) (func(), bool) {
    sem := memoryManager.getOrCreateSemaphore(channelID, maxConcurrency)
    
    select {
    case sem <- struct{}{}:
        release := func() {
            <-sem
        }
        return release, true
    default:
        return nil, false
    }
}
```

**Step 4: 提交**

```bash
git add common/channel_concurrency/memory.go
git commit -m "feat(concurrency): implement memory-based channel concurrency control"
```

---

## Task 5: 并发控制器 - 统一接口

**Files:**
- Create: `common/channel_concurrency/concurrency.go`

**Step 1: 编写统一接口**

创建 `common/channel_concurrency/concurrency.go`：

```go
package channel_concurrency

import (
    "context"

    "github.com/QuantumNous/new-api/common"
)

// TryAcquire 尝试获取渠道并发槽位
// 返回 release 函数和是否成功
func TryAcquire(ctx context.Context, channelID int, maxConcurrency int) (release func(), ok bool) {
    if maxConcurrency <= 0 {
        return func() {}, true
    }
    
    if common.RedisEnabled {
        return tryAcquireRedis(ctx, channelID, maxConcurrency)
    }
    
    return tryAcquireMemory(channelID, maxConcurrency)
}
```

**Step 2: 在 common/init.go 中初始化 Redis 脚本**

在 `common/init.go` 的 `Init()` 函数中，Redis 初始化之后添加：

```go
if RedisEnabled {
    ctx := context.Background()
    err := channel_concurrency.InitRedisScripts(ctx, RDB)
    if err != nil {
        SysError("failed to init channel concurrency redis scripts: " + err.Error())
    }
}
```

需要在文件顶部添加 import：

```go
import (
    // ... 现有 imports
    "github.com/QuantumNous/new-api/common/channel_concurrency"
)
```

**Step 3: 提交**

```bash
git add common/channel_concurrency/concurrency.go common/init.go
git commit -m "feat(concurrency): add unified TryAcquire interface"
```

---

## Task 6: Middleware 集成 - 并发检查

**Files:**
- Modify: `middleware/distributor.go:30-436`

**Step 1: 在 Distribute() 中添加并发检查逻辑**

在 `middleware/distributor.go` 的 `Distribute()` 函数中，找到 `SetupContextForSelectedChannel()` 调用之后，`c.Next()` 之前的位置，插入：

```go
// 并发控制检查
if channel.MaxConcurrency != nil && *channel.MaxConcurrency > 0 {
    release, ok := channel_concurrency.TryAcquire(
        c.Request.Context(),
        channel.Id,
        *channel.MaxConcurrency,
    )
    if !ok {
        logger.LogWarn(c, fmt.Sprintf(
            "channel %d concurrency limit reached (max: %d)",
            channel.Id,
            *channel.MaxConcurrency,
        ))
        abortWithOpenAiMessage(
            c,
            http.StatusTooManyRequests,
            i18n.T(c, i18n.MsgChannelConcurrencyLimitReached),
        )
        return
    }
    defer release()
}
```

**Step 2: 添加必要的 import**

在文件顶部添加：

```go
import (
    // ... 现有 imports
    "github.com/QuantumNous/new-api/common/channel_concurrency"
    "github.com/QuantumNous/new-api/logger"
)
```

**Step 3: 添加国际化 key**

在 `i18n/keys.go` 中添加：

```go
const (
    // ... 现有常量
    MsgChannelConcurrencyLimitReached = "msg.channel.concurrency_limit_reached"
)
```

**Step 4: 添加国际化文案**

在 `i18n/locales/zh.json` 中添加：

```json
{
    "msg.channel.concurrency_limit_reached": "渠道并发数已达上限，请稍后重试"
}
```

在 `i18n/locales/en.json` 中添加：

```json
{
    "msg.channel.concurrency_limit_reached": "Channel concurrency limit reached, please retry later"
}
```

**Step 5: 测试中间件集成**

```bash
# 启动服务
go run main.go

# 使用 curl 测试（需要先配置一个渠道的 max_concurrency）
curl -X POST http://localhost:3000/v1/chat/completions \
  -H "Authorization: Bearer YOUR_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-3.5-turbo","messages":[{"role":"user","content":"test"}]}'
```

预期：正常请求返回 200，超出并发数时返回 429。

**Step 6: 提交**

```bash
git add middleware/distributor.go i18n/keys.go i18n/locales/zh.json i18n/locales/en.json
git commit -m "feat(middleware): integrate channel concurrency control in Distribute"
```

---

## Task 7: 单元测试 - Redis 模式

**Files:**
- Create: `common/channel_concurrency/redis_test.go`

**Step 1: 编写测试骨架**

创建 `common/channel_concurrency/redis_test.go`：

```go
package channel_concurrency

import (
    "context"
    "testing"
    "time"

    "github.com/QuantumNous/new-api/common"
    "github.com/go-redis/redis/v8"
    "github.com/stretchr/testify/assert"
)

func setupRedisTest(t *testing.T) *redis.Client {
    if !common.RedisEnabled {
        t.Skip("Redis not enabled")
    }
    
    ctx := context.Background()
    rdb := common.RDB
    
    // 清理测试数据
    rdb.FlushDB(ctx)
    
    // 加载脚本
    err := InitRedisScripts(ctx, rdb)
    assert.NoError(t, err)
    
    return rdb
}
```

**Step 2: 测试基本获取和释放**

在同一文件中添加：

```go
func TestRedisAcquireRelease(t *testing.T) {
    setupRedisTest(t)
    ctx := context.Background()
    
    // 获取成功
    release, ok := tryAcquireRedis(ctx, 1, 2)
    assert.True(t, ok)
    assert.NotNil(t, release)
    
    // 释放
    release()
    
    // 再次获取成功
    release2, ok2 := tryAcquireRedis(ctx, 1, 2)
    assert.True(t, ok2)
    assert.NotNil(t, release2)
    
    release2()
}
```

**Step 3: 测试并发上限**

在同一文件中添加：

```go
func TestRedisConcurrencyLimit(t *testing.T) {
    setupRedisTest(t)
    ctx := context.Background()
    
    maxConcurrency := 3
    channelID := 2
    
    // 获取 3 次应该都成功
    releases := make([]func(), 0, maxConcurrency)
    for i := 0; i < maxConcurrency; i++ {
        release, ok := tryAcquireRedis(ctx, channelID, maxConcurrency)
        assert.True(t, ok, "acquire %d should succeed", i+1)
        releases = append(releases, release)
    }
    
    // 第 4 次应该失败
    release4, ok4 := tryAcquireRedis(ctx, channelID, maxConcurrency)
    assert.False(t, ok4)
    assert.Nil(t, release4)
    
    // 释放一个
    releases[0]()
    
    // 再次获取应该成功
    release5, ok5 := tryAcquireRedis(ctx, channelID, maxConcurrency)
    assert.True(t, ok5)
    assert.NotNil(t, release5)
    
    // 清理
    for _, r := range releases[1:] {
        r()
    }
    release5()
}
```

**Step 4: 运行测试**

```bash
go test ./common/channel_concurrency -run TestRedis -v
```

预期：所有测试通过。

**Step 5: 提交**

```bash
git add common/channel_concurrency/redis_test.go
git commit -m "test(concurrency): add Redis mode unit tests"
```

---

## Task 8: 单元测试 - 内存模式

**Files:**
- Create: `common/channel_concurrency/memory_test.go`

**Step 1: 编写测试基本获取和释放**

创建 `common/channel_concurrency/memory_test.go`：

```go
package channel_concurrency

import (
    "testing"

    "github.com/stretchr/testify/assert"
)

func TestMemoryAcquireRelease(t *testing.T) {
    channelID := 100
    maxConcurrency := 2
    
    // 获取成功
    release, ok := tryAcquireMemory(channelID, maxConcurrency)
    assert.True(t, ok)
    assert.NotNil(t, release)
    
    // 释放
    release()
    
    // 再次获取成功
    release2, ok2 := tryAcquireMemory(channelID, maxConcurrency)
    assert.True(t, ok2)
    assert.NotNil(t, release2)
    
    release2()
}
```

**Step 2: 测试并发上限**

在同一文件中添加：

```go
func TestMemoryConcurrencyLimit(t *testing.T) {
    channelID := 101
    maxConcurrency := 3
    
    // 获取 3 次应该都成功
    releases := make([]func(), 0, maxConcurrency)
    for i := 0; i < maxConcurrency; i++ {
        release, ok := tryAcquireMemory(channelID, maxConcurrency)
        assert.True(t, ok, "acquire %d should succeed", i+1)
        releases = append(releases, release)
    }
    
    // 第 4 次应该失败
    release4, ok4 := tryAcquireMemory(channelID, maxConcurrency)
    assert.False(t, ok4)
    assert.Nil(t, release4)
    
    // 释放一个
    releases[0]()
    
    // 再次获取应该成功
    release5, ok5 := tryAcquireMemory(channelID, maxConcurrency)
    assert.True(t, ok5)
    assert.NotNil(t, release5)
    
    // 清理
    for _, r := range releases[1:] {
        r()
    }
    release5()
}
```

**Step 3: 测试并发安全性**

在同一文件中添加：

```go
func TestMemoryConcurrentSafety(t *testing.T) {
    channelID := 102
    maxConcurrency := 10
    goroutines := 50
    
    successCount := 0
    done := make(chan bool, goroutines)
    
    for i := 0; i < goroutines; i++ {
        go func() {
            release, ok := tryAcquireMemory(channelID, maxConcurrency)
            if ok {
                successCount++
                time.Sleep(10 * time.Millisecond)
                release()
            }
            done <- true
        }()
    }
    
    for i := 0; i < goroutines; i++ {
        <-done
    }
    
    // 最终所有槽位应该被释放
    for i := 0; i < maxConcurrency; i++ {
        release, ok := tryAcquireMemory(channelID, maxConcurrency)
        assert.True(t, ok, "final acquire %d should succeed", i+1)
        if ok {
            release()
        }
    }
}
```

**Step 4: 运行测试**

```bash
go test ./common/channel_concurrency -run TestMemory -v
```

预期：所有测试通过。

**Step 5: 提交**

```bash
git add common/channel_concurrency/memory_test.go
git commit -m "test(concurrency): add memory mode unit tests"
```

---

## Task 9: 前端 - 渠道编辑页面增加字段

**Files:**
- Modify: `web/src/pages/Channel/EditChannel.jsx` (或对应组件)
- Modify: `web/src/i18n/locales/zh.json`
- Modify: `web/src/i18n/locales/en.json`

**Step 1: 找到渠道编辑表单组件**

```bash
# 查找渠道编辑相关文件
find web/src -name "*Channel*" -o -name "*channel*" | grep -i edit
```

**Step 2: 在表单中添加 max_concurrency 字段**

在渠道编辑表单中，找到其他配置字段（如 Priority、AutoBan）的位置，添加：

```jsx
<Form.InputNumber
    field="max_concurrency"
    label={t('最大并发数')}
    placeholder="0"
    min={0}
    style={{ width: '100%' }}
    extraText={t('限制该渠道同时处理的请求数，0 表示不限制。超出时返回 429 错误。')}
/>
```

**Step 3: 添加中文文案**

在 `web/src/i18n/locales/zh.json` 中添加：

```json
{
    "最大并发数": "最大并发数",
    "限制该渠道同时处理的请求数，0 表示不限制。超出时返回 429 错误。": "限制该渠道同时处理的请求数，0 表示不限制。超出时返回 429 错误。"
}
```

**Step 4: 添加英文文案**

在 `web/src/i18n/locales/en.json` 中添加：

```json
{
    "最大并发数": "Max Concurrency",
    "限制该渠道同时处理的请求数，0 表示不限制。超出时返回 429 错误。": "Limit concurrent requests for this channel. 0 means unlimited. Returns 429 when exceeded."
}
```

**Step 5: 测试前端界面**

```bash
cd web
bun install
bun run dev
```

访问渠道编辑页面，验证字段显示正常。

**Step 6: 提交**

```bash
git add web/src/pages/Channel/EditChannel.jsx web/src/i18n/locales/zh.json web/src/i18n/locales/en.json
git commit -m "feat(frontend): add max_concurrency field to channel edit form"
```

---

## Task 10: 集成测试 - 端到端验证

**Files:**
- Create: `tests/integration/channel_concurrency_test.go`

**Step 1: 编写集成测试骨架**

创建 `tests/integration/channel_concurrency_test.go`：

```go
package integration

import (
    "context"
    "net/http"
    "net/http/httptest"
    "strings"
    "sync"
    "testing"

    "github.com/QuantumNous/new-api/model"
    "github.com/QuantumNous/new-api/router"
    "github.com/stretchr/testify/assert"
)

func setupTestChannel(t *testing.T, maxConcurrency int) *model.Channel {
    channel := &model.Channel{
        Name:           "test-concurrency-channel",
        Type:           1,
        Key:            "test-key",
        Status:         1,
        MaxConcurrency: &maxConcurrency,
    }
    
    err := model.DB.Create(channel).Error
    assert.NoError(t, err)
    
    return channel
}
```

**Step 2: 测试并发限制生效**

在同一文件中添加：

```go
func TestChannelConcurrencyLimit(t *testing.T) {
    // 设置测试环境
    channel := setupTestChannel(t, 2)
    defer model.DB.Delete(channel)
    
    router := router.SetupRouter()
    
    // 并发发送 5 个请求
    var wg sync.WaitGroup
    results := make([]int, 5)
    
    for i := 0; i < 5; i++ {
        wg.Add(1)
        go func(index int) {
            defer wg.Done()
            
            req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{
                "model": "gpt-3.5-turbo",
                "messages": [{"role": "user", "content": "test"}]
            }`))
            req.Header.Set("Authorization", "Bearer test-token")
            req.Header.Set("Content-Type", "application/json")
            
            w := httptest.NewRecorder()
            router.ServeHTTP(w, req)
            
            results[index] = w.Code
        }(i)
    }
    
    wg.Wait()
    
    // 统计 429 响应数量
    count429 := 0
    for _, code := range results {
        if code == http.StatusTooManyRequests {
            count429++
        }
    }
    
    // 应该有至少 3 个请求被拒绝（因为并发上限是 2）
    assert.GreaterOrEqual(t, count429, 3, "should have at least 3 requests rejected")
}
```

**Step 3: 测试配置为 0 时不限制**

在同一文件中添加：

```go
func TestChannelConcurrencyUnlimited(t *testing.T) {
    channel := setupTestChannel(t, 0)
    defer model.DB.Delete(channel)
    
    router := router.SetupRouter()
    
    // 并发发送 10 个请求
    var wg sync.WaitGroup
    results := make([]int, 10)
    
    for i := 0; i < 10; i++ {
        wg.Add(1)
        go func(index int) {
            defer wg.Done()
            
            req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{
                "model": "gpt-3.5-turbo",
                "messages": [{"role": "user", "content": "test"}]
            }`))
            req.Header.Set("Authorization", "Bearer test-token")
            req.Header.Set("Content-Type", "application/json")
            
            w := httptest.NewRecorder()
            router.ServeHTTP(w, req)
            
            results[index] = w.Code
        }(i)
    }
    
    wg.Wait()
    
    // 不应该有 429 响应
    for _, code := range results {
        assert.NotEqual(t, http.StatusTooManyRequests, code, "should not reject any request")
    }
}
```

**Step 4: 运行集成测试**

```bash
go test ./tests/integration -run TestChannelConcurrency -v
```

预期：所有测试通过。

**Step 5: 提交**

```bash
git add tests/integration/channel_concurrency_test.go
git commit -m "test(integration): add channel concurrency e2e tests"
```

---

## Task 11: 文档更新

**Files:**
- Modify: `README.md`
- Create: `docs/features/channel-concurrency-limit.md`

**Step 1: 创建功能文档**

创建 `docs/features/channel-concurrency-limit.md`：

```markdown
# 渠道并发限流

## 功能说明

为每个渠道配置并发连接数上限，保护上游 API 不被打爆。

## 使用方法

1. 进入渠道编辑页面
2. 找到"最大并发数"字段
3. 输入并发上限（0 表示不限制）
4. 保存

## 行为说明

- 当渠道同时处理的请求数达到上限时，新请求会立即返回 429 Too Many Requests
- 默认值为 0（不限制）
- 支持 Redis 分布式部署和单机内存模式

## 环境变量

无需额外配置，自动根据 `REDIS_CONN_STRING` 选择存储模式。

## 监控

查看日志中的 warn 级别消息：

```
channel {id} concurrency limit reached (max: {limit})
```

## 注意事项

- 多 key 渠道按 channel ID 限流，不按 key index
- Redis key 过期时间为 5 分钟，防止计数泄漏
- 内存模式仅适用于单机部署
```

**Step 2: 更新 README.md**

在 `README.md` 的功能列表中添加：

```markdown
- ✅ 渠道并发限流：为每个渠道配置并发连接数上限
```

**Step 3: 提交**

```bash
git add docs/features/channel-concurrency-limit.md README.md
git commit -m "docs: add channel concurrency limit documentation"
```

---

## 执行建议

**推荐执行顺序：**
1. Task 1-5：后端核心实现（数据库 + 并发控制器）
2. Task 6：中间件集成
3. Task 7-8：单元测试
4. Task 9：前端界面
5. Task 10：集成测试
6. Task 11：文档

**测试策略：**
- 每完成一个 Task 立即运行相关测试
- Task 6 完成后进行手动测试
- Task 10 完成后进行压测验证

**回滚方案：**
- 数据库字段可以保留（不影响现有功能）
- 中间件逻辑可以通过配置 `max_concurrency=0` 禁用
