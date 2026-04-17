# 渠道并发限流设计文档

## 1. 背景与目标

### 1.1 现状分析

当前系统已有多层限流机制：
- **全局 API/Web 限流**：基于 IP 的全局请求频率限制
- **模型请求限流**：基于用户 ID + 分组的 QPM 限制
- **搜索限流**：基于用户 ID 的搜索请求限制
- **排行查询并发控制**：用 semaphore 限制 SQL 并发数

**缺失能力**：无法限制单个渠道的同时在途请求数（并发连接数）。

### 1.2 需求描述

**核心需求**：支持为每个渠道单独配置并发连接数上限，保护上游 API 不被打爆。

**具体场景**：
- 某个 OpenAI 渠道最多同时处理 10 个请求
- 超出并发数时直接返回 429 Too Many Requests
- 全局默认不限制，需要时在渠道页面单独配置

**技术要求**：
- 自适应存储：Redis 优先（支持分布式），回退到内存（单机）
- 早拒绝策略：在中间件层拦截，避免无效计算
- 零侵入：不修改 relay 核心逻辑

---

## 2. 方案选型

### 2.1 候选方案对比

| 方案 | 拦截点 | 优点 | 缺点 | 评分 |
|------|--------|------|------|------|
| **方案 1：Middleware 层** | `Distribute()` 选定渠道后 | 拦截点早、实现简单、零侵入 relay | 需增加中间件逻辑 | ⭐⭐⭐⭐⭐ |
| 方案 2：Relay Helper 层 | `TextHelper()` 等入口 | 接近请求发起点 | 需修改多个 helper | ⭐⭐⭐ |
| 方案 3：HTTP Client 层 | `http.Do()` 前 | 最底层拦截 | 过度设计、难以区分渠道 | ⭐⭐ |

### 2.2 最终方案

**选择方案 1（Middleware 层 Semaphore 拦截）**

**理由**：
1. `Distribute()` 中间件已选定渠道，此时加并发控制最自然
2. 复用 `ranking.go` 的 semaphore 模式，代码量小
3. 所有请求都经过 `Distribute()`，不会遗漏
4. 早拒绝，避免无效的 token 计数和价格计算

---

## 3. 详细设计

### 3.1 数据模型变更

#### Channel 表增加字段

```go
type Channel struct {
    // ... 现有字段
    MaxConcurrency *int `json:"max_concurrency" gorm:"default:0"` 
    // 0 或 nil = 不限制，> 0 = 并发上限
}
```

#### 数据库迁移

```sql
-- SQLite / MySQL / PostgreSQL 通用
ALTER TABLE channels ADD COLUMN max_concurrency INTEGER DEFAULT 0;
```

**字段语义**：
- `0` 或 `NULL`：不限制并发
- `> 0`：并发上限值

---

### 3.2 并发控制器实现

#### 新建 `common/channel_concurrency.go`

**核心接口**：

```go
// TryAcquire 尝试获取渠道并发槽位
// 返回 release 函数和是否成功
func TryAcquire(ctx context.Context, channelID int, maxConcurrency int) (release func(), ok bool)
```

**实现策略**：

```go
func TryAcquire(ctx context.Context, channelID int, maxConcurrency int) (func(), bool) {
    if common.RedisEnabled {
        return tryAcquireRedis(ctx, channelID, maxConcurrency)
    }
    return tryAcquireMemory(channelID, maxConcurrency)
}
```

#### Redis 模式实现

**Key 设计**：
```
channel:concurrency:{channelID}
```

**操作流程**：

1. **TryAcquire**：
   ```lua
   -- Lua 原子脚本
   local key = KEYS[1]
   local max = tonumber(ARGV[1])
   local current = redis.call('INCR', key)
   redis.call('EXPIRE', key, 300)  -- 5分钟过期
   
   if current <= max then
       return 1  -- 成功
   else
       redis.call('DECR', key)  -- 回退
       return 0  -- 失败
   end
   ```

2. **Release**：
   ```go
   rdb.Decr(ctx, key)
   rdb.Expire(ctx, key, 5*time.Minute)
   ```

**Why Lua 脚本**：避免 INCR + 检查 + DECR 的竞态条件。

#### 内存模式实现

**数据结构**：

```go
type ChannelConcurrencyManager struct {
    mu         sync.RWMutex
    semaphores map[int]chan struct{} // channelID -> semaphore
}

var memoryManager = &ChannelConcurrencyManager{
    semaphores: make(map[int]chan struct{}),
}
```

**操作流程**：

```go
func tryAcquireMemory(channelID int, maxConcurrency int) (func(), bool) {
    sem := memoryManager.getOrCreateSemaphore(channelID, maxConcurrency)
    
    select {
    case sem <- struct{}{}:
        return func() { <-sem }, true  // 成功，返回 release 函数
    default:
        return nil, false  // 失败
    }
}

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

---

### 3.3 Middleware 集成

#### 修改 `middleware/distributor.go`

**插入位置**：`SetupContextForSelectedChannel()` 之后，`c.Next()` 之前

```go
func Distribute() func(c *gin.Context) {
    return func(c *gin.Context) {
        // ... 现有渠道选择逻辑 ...
        
        err = SetupContextForSelectedChannel(c, channel, modelRequest.Model)
        if err != nil {
            abortWithOpenAiMessage(c, http.StatusServiceUnavailable, err.Error())
            return
        }
        
        // ========== 新增：并发控制 ==========
        if channel.MaxConcurrency != nil && *channel.MaxConcurrency > 0 {
            release, ok := common.TryAcquireChannelConcurrency(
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
        // ====================================
        
        c.Next()
    }
}
```

**关键点**：
- 使用 `defer release()` 确保异常时也能释放
- 返回 429 状态码，符合 HTTP 语义
- 记录 warn 日志，便于监控

---

### 3.4 前端界面

#### 渠道编辑页面增加字段

**位置**：`web/src/pages/Channel/EditChannel.jsx`（或对应组件）

**字段配置**：

```jsx
<Form.InputNumber
    field="max_concurrency"
    label={t('最大并发数')}
    placeholder="0"
    min={0}
    style={{ width: '100%' }}
    suffix={
        <Tooltip content={t('限制该渠道同时处理的请求数，0 表示不限制。超出时返回 429 错误。')}>
            <IconHelpCircle />
        </Tooltip>
    }
/>
```

**国际化文案**：

```json
{
    "最大并发数": "Max Concurrency",
    "限制该渠道同时处理的请求数，0 表示不限制。超出时返回 429 错误。": "Limit concurrent requests for this channel. 0 means unlimited. Returns 429 when exceeded."
}
```

**默认值**：0（不限制）

---

## 4. 边界情况处理

### 4.1 多 key 渠道

**问题**：多 key 渠道（`is_multi_key=true`）如何限流？

**方案**：按 `channel.Id` 限流，而非按 key index。

**理由**：
- 多个 key 本质上是同一个上游账号的负载均衡
- 上游 API 的并发限制是账号级别的
- 按 channel ID 限流更符合业务语义

### 4.2 渠道切换与重试

**问题**：并发限制导致 429 时，是否触发渠道切换？

**方案**：**不触发自动重试**。

**理由**：
- 429 是资源耗尽，不是渠道故障
- 重试会导致雪崩（所有渠道都打满）
- 应该让客户端感知到限流，主动降速

**实现**：在错误响应中标记 `skip_retry: true`（如果有重试机制）。

### 4.3 异常释放保障

**问题**：进程崩溃或 panic 导致计数泄漏？

**方案**：
- **Go 层面**：使用 `defer release()` 确保 panic 时也能释放
- **Redis 层面**：设置 key 过期时间（5 分钟），防止进程崩溃导致永久占用

### 4.4 配置热更新

**问题**：修改 `MaxConcurrency` 后何时生效？

**方案**：立即生效（通过缓存刷新）。

**行为**：
- 从 10 改为 5：新请求按 5 限制，已占用的 10 个槽位自然释放
- 从 5 改为 0：立即取消限制
- 从 0 改为 5：立即启用限制

---

## 5. 监控与可观测性

### 5.1 日志记录

**记录内容**：
- **获取失败**：`logger.LogWarn(c, "channel %d concurrency limit reached (%d/%d)")`
- **不记录成功**：避免日志爆炸

### 5.2 指标暴露（可选后续优化）

**Prometheus 指标**：

```go
// 当前并发数
channel_concurrency_current{channel_id="123"} 8

// 拒绝次数
channel_concurrency_rejected_total{channel_id="123"} 42
```

### 5.3 管理后台展示（可选）

**渠道列表增加列**：
- 当前并发数 / 上限
- 示例：`8 / 10`

---

## 6. 测试策略

### 6.1 单元测试

**测试文件**：`common/channel_concurrency_test.go`

**测试用例**：
1. Redis 模式：并发获取/释放的正确性
2. 内存模式：并发获取/释放的正确性
3. 边界条件：maxConcurrency = 1 时的互斥性
4. 异常场景：release 多次调用的幂等性

### 6.2 集成测试

**测试场景**：
1. 配置 `max_concurrency=3`，并发发送 5 个请求，验证 2 个返回 429
2. 释放后可以继续获取
3. 配置为 0 时不限制

### 6.3 压测验证

**工具**：`ab` 或 `wrk`

**验证点**：
```bash
# 配置渠道并发上限为 10
# 并发 20 个请求
ab -n 100 -c 20 http://localhost:3000/v1/chat/completions

# 预期：实际并发数不超过 10，部分请求返回 429
```

---

## 7. 实施计划

### 7.1 开发阶段

1. **数据库迁移**：增加 `max_concurrency` 字段
2. **后端实现**：
   - `common/channel_concurrency.go`（并发控制器）
   - `middleware/distributor.go`（集成并发检查）
   - 单元测试
3. **前端实现**：
   - 渠道编辑页面增加字段
   - 国际化文案
4. **集成测试**：端到端验证

### 7.2 上线步骤

1. **灰度发布**：先在测试环境验证
2. **监控观察**：关注 429 错误率和日志
3. **文档更新**：更新用户手册和 API 文档
4. **全量发布**：无异常后全量上线

---

## 8. 风险与缓解

| 风险 | 影响 | 缓解措施 |
|------|------|----------|
| Redis 故障导致限流失效 | 高 | 回退到内存模式（单机仍可用） |
| 计数泄漏导致渠道永久不可用 | 高 | Redis key 设置过期时间（5 分钟） |
| 配置错误导致所有请求被拒绝 | 中 | 默认值为 0（不限制），需主动配置 |
| 多实例部署时内存模式不准确 | 低 | 文档说明内存模式仅适用于单机 |

---

## 9. 后续优化方向

1. **动态调整**：根据渠道响应时间自动调整并发数
2. **排队机制**：429 时支持短暂排队（可选）
3. **指标监控**：接入 Prometheus，实时监控并发数
4. **管理后台**：展示当前并发数和历史趋势

---

## 10. 参考资料

- 现有限流实现：`middleware/rate-limit.go`、`middleware/model-rate-limit.go`
- Semaphore 模式参考：`controller/ranking.go`
- Redis Lua 脚本：`common/limiter/lua/rate_limit.lua`
