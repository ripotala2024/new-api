# 渠道负载均衡与计费机制

本文档整理了渠道（Channel）在负载均衡、会话亲和、缓存计费等方面的现有机制，以及若干待实现的需求方向。

---

## 1. 渠道多 Key 负载均衡

当一个渠道配置了多个 API Key 时（按换行符分隔，或 JSON 数组格式），通过 `Channel.GetNextEnabledKey()` 选择 key。

### 两种模式

| 模式 | 常量 | 行为 |
|------|------|------|
| 随机 | `MultiKeyModeRandom` | 从所有启用状态的 key 中随机选一个 |
| 轮询 | `MultiKeyModePolling` | 从上次使用位置开始，依次选下一个启用的 key，指针后移 |

### 关键细节

- `ChannelInfo.IsMultiKey` 为 false 时直接返回原始 key，不走负载均衡
- 每个 key 有独立启用/禁用状态（`MultiKeyStatusList`），被禁用的 key 会被跳过
- 所有 key 都被禁用时返回错误，上层可据此禁用整个渠道
- 轮询模式下通过 `GetChannelPollingLock(channelId)` 获取 per-channel 互斥锁，保证并发安全
- 轮询索引持久化在 `ChannelInfo.MultiKeyPollingIndex`，内存缓存模式下保存在内存，否则写回数据库

### 相关代码

- `model/channel.go` — `GetKeys()`, `GetNextEnabledKey()`
- `constant/` — `MultiKeyModeRandom`, `MultiKeyModePolling`

---

## 2. API Key 会话亲和（Channel Affinity）

### 默认行为：不绑定

默认的多 key 负载均衡中不存在用户级别的亲和。每次请求根据模式（随机/轮询）选 key，与"谁发的请求"无关。

### Channel Affinity 机制

项目有一套独立的渠道亲和机制，绑定的是**渠道（Channel）**而非单个 key。

#### 流程

1. **匹配规则** — 遍历配置的 rules，按 model regex、path regex、user-agent 等条件匹配
2. **提取亲和值** — 从请求中提取标识值作为 cache key，来源支持：
   - `context_int` / `context_string`：gin context 中的值
   - `gjson`：从请求 body 中用 gjson path 提取
3. **缓存查找** — 用亲和值查 `HybridCache`，命中则返回之前绑定的 channel ID
4. **缓存写入** — 请求成功后将 `(亲和值 → channelID)` 写入缓存，TTL 默认 3600 秒
5. **SwitchOnSuccess** — 开启时（默认 true），请求经过重试后成功，会把亲和绑定更新到实际成功的渠道

#### 内置规则

| 规则名 | 模型匹配 | 路径 | 亲和值来源 |
|--------|---------|------|-----------|
| codex cli trace | `^gpt-.*$` | `/v1/responses` | `body.prompt_cache_key` |
| claude cli trace | `^claude-.*$` | `/v1/messages` | `body.metadata.user_id` |

#### 相关代码

- `setting/operation_setting/channel_affinity_setting.go` — 规则定义
- `service/channel_affinity.go` — 匹配、缓存读写、记录

---

## 3. 用户分组与渠道间负载均衡

### 分组隔离

每个 Channel 有 `Group` 字段，存储所属分组（如 `default`、`vip`）。选渠道时从 `group2model2channels[group][model]` 中查找，不同分组天然隔离。

另有 `auto` 分组机制：当 token 的分组设为 `auto` 时，按配置的 `autoGroups` 顺序依次尝试多个分组，一个分组的渠道用完后自动切换到下一个。

### 渠道间负载均衡：优先级 + 加权随机

核心在 `model/channel_cache.go` 的 `GetRandomSatisfiedChannel()`：

**第一层：优先级分级**
- 每个渠道有 `Priority` 字段，值越大优先级越高
- 所有候选渠道按优先级去重排序（降序）
- `retry=0` 选最高优先级，`retry=1` 选次高优先级，以此类推
- 请求失败重试时 retry 递增，自动降级到低优先级渠道

**第二层：加权随机**
- 同一优先级内的多个渠道，按 `Weight` 字段做加权随机
- weight 越大被选中概率越高
- 所有 weight 为 0 时退化为等概率随机
- weight 平均值过小时乘以 smoothing factor（100）提高精度

**总结**：分组隔离渠道池 → 优先级决定先用谁 → 同优先级内按权重随机分流 → 失败后降级到下一优先级重试

#### 相关代码

- `model/channel_cache.go` — `GetRandomSatisfiedChannel()`
- `model/channel.go` — `GetPriority()`, `GetWeight()`
- `service/channel_select.go` — `CacheGetRandomSatisfiedChannel()`

---

## 4. 同分组内渠道的缓存机制

### 4.1 上游 Prompt Cache

上游的 prompt cache 绑定在具体 provider 的具体 API key 上（如 Claude 的 cache 按 API key + prompt prefix 维度存储）。

同分组内多个渠道（甚至同一渠道的多个 key）之间，请求被负载均衡到不同渠道/key 后，上游 prompt cache 无法命中。这也是 Channel Affinity 机制存在的意义。

计费方面，项目对 cache tokens 有独立费率（`service/quota.go`）：

```
promptTokens（正常价）
+ cacheTokens × cacheRatio（缓存读取，通常有折扣）
+ cacheCreationTokens5m × cacheCreationRatio5m（5分钟缓存写入）
+ cacheCreationTokens1h × cacheCreationRatio1h（1小时缓存写入）
+ remainingCacheCreationTokens × cacheCreationRatio（默认缓存写入）
+ completionTokens × completionRatio
```

如果因切渠道导致 cache miss，用户会被收更多的 prompt tokens 费用（而非便宜的 cache read 费用）。

### 4.2 计费/配额缓存

渠道的 quota 消耗按渠道独立累加，不存在分组级别的聚合缓存。

每次请求完成后，`PostConsumeQuota` 扣减用户和 token 额度，各 `Post*ConsumeQuota` 函数调用 `model.UpdateChannelUsedQuota(channelId, quota)` 累加该渠道已用额度。`UpdateChannelUsedQuota` 直接对数据库做原子 `UPDATE ... SET used_quota = used_quota + ?`，无内存缓存层。

同分组内不同渠道各自独立记账，互不影响。

### 4.3 渠道列表内存缓存（`group2model2channels`）

**数据结构**：

```go
var group2model2channels map[string]map[string][]int  // group → model → []channelID
var channelsIDM map[int]*Channel                       // channelID → Channel 对象
```

**初始化**：`InitChannelCache()` 从数据库加载所有 channel 和 ability，按 `group → model → channelID[]` 构建映射并按优先级排序。

**定时刷新**：`SyncChannelCache(frequency)` 以配置频率（秒）循环调用 `InitChannelCache()`，全量从 DB 重建缓存。

**实时更新**：
- 渠道被禁用时，`CacheUpdateChannelStatus()` 立即从映射中移除
- 渠道信息变更时，`CacheUpdateChannel()` 直接替换 `channelsIDM` 中的对象
- 多 key 轮询索引在全量刷新时从旧缓存保留，避免重置

**并发控制**：读操作用 `channelSyncLock.RLock()`，写操作用 `channelSyncLock.Lock()`。

#### 相关代码

- `model/channel_cache.go` — 缓存构建、刷新、更新
- `service/quota.go` — 计费逻辑

---

## 5. 待实现需求

### 5.1 Fallback 时 Cache Creation 费用由平台承担

**场景**：分组内配置主力渠道 + fallback 渠道。主力渠道不可用时自动 fallback，备用渠道首次请求产生 cache creation tokens，希望这笔费用由平台承担，用户无感知。

**现状**：计费逻辑在 `PostClaudeConsumeQuota` 中统一处理，不区分首次命中还是 fallback 重试。但 `relayInfo.RetryIndex` 可判断是否为重试请求。

**可选方案**：

| 方案 | 思路 | 改动范围 | 优缺点 |
|------|------|---------|--------|
| A. 计费时减免 | `RetryIndex > 0` 时将 cache creation 费用从用户 quota 中扣除，差额记到平台补贴账户 | `service/quota.go` | 最小改动，但逻辑耦合在计费函数中 |
| B. 渠道级配置 | 渠道 Setting 中加 `absorbCacheCreation` 开关，开启后该渠道的 cache creation 费用由平台承担 | model + 前端 + quota | 更灵活，可按渠道独立控制 |
| C. Channel Affinity | 不改计费，通过亲和绑定减少 fallback 发生概率 | 配置调整 | 不能完全解决问题 |

### 5.2 按 Token 数量路由到不同渠道

**场景**：同一分组内，200K 以下输入走渠道 A，200K 以上走渠道 B，使用同一分组倍率。

**现状**：渠道选择逻辑（`GetRandomSatisfiedChannel`）只按 `group + model + priority/weight` 匹配，无按 token 数量路由能力。

**可选方案**：

| 方案 | 思路 | 改动范围 | 优缺点 |
|------|------|---------|--------|
| A. 拆分组 | 创建两个分组（如 `default` / `default-long`），客户端按输入长度选不同 key | 配置 | 零开发，但需要用户感知 |
| B. 渠道 token 范围 | 渠道增加 `MinInputTokens` / `MaxInputTokens` 字段，选渠道时加 token 范围过滤 | model + channel_cache + 前端 | 对用户透明，token 数在选渠道前已估算完成（`EstimateRequestToken`） |
| C. Channel Affinity 扩展 | 扩展亲和规则，支持按 token 数范围匹配 | channel_affinity | 复用现有框架，但语义不太匹配 |

### 5.3 渠道不支持缓存但对用户计费模拟缓存折扣

**场景**：上游渠道不支持 prompt cache（不返回 cache tokens），但希望对用户计费时模拟"缓存折扣"效果。

**现状**：计费完全依赖上游返回的 usage 数据。上游不返回 `cached_tokens` 时，缓存相关计费项全部为零，用户按全价计费。

**可选方案**：

| 方案 | 思路 | 改动范围 | 优缺点 |
|------|------|---------|--------|
| A. 虚拟缓存命中 | 平台侧维护 prompt 指纹缓存，判断"命中"后将部分 tokens 从 promptTokens 挪到 cacheTokens 计费 | service/quota + 新缓存模块 | 精确模拟，但实现复杂（需 prompt 指纹匹配 + TTL 缓存） |
| B. 倍率折扣 | 直接调低该分组的 `groupRatio` 或该模型的 `modelRatio`，让用户整体享受折扣价 | 配置 | 零开发，效果近似，但无法区分"首次"和"缓存命中" |
| C. 渠道级虚拟缓存率 | 渠道 Setting 中加 `virtualCacheRatio` 字段，计费时按比例将 prompt tokens 视为 cache tokens | model + quota | 中等复杂度，可按渠道独立配置 |

---

## 附录：核心代码路径索引

| 模块 | 文件 | 关键函数/结构 |
|------|------|-------------|
| 多 Key 负载均衡 | `model/channel.go` | `GetKeys()`, `GetNextEnabledKey()` |
| 渠道间负载均衡 | `model/channel_cache.go` | `GetRandomSatisfiedChannel()`, `InitChannelCache()` |
| 渠道选择入口 | `service/channel_select.go` | `CacheGetRandomSatisfiedChannel()` |
| Channel Affinity | `service/channel_affinity.go` | `GetPreferredChannelByAffinity()`, `RecordChannelAffinity()` |
| Affinity 配置 | `setting/operation_setting/channel_affinity_setting.go` | `ChannelAffinitySetting`, `ChannelAffinityRule` |
| 计费逻辑 | `service/quota.go` | `PostClaudeConsumeQuota()`, `PostConsumeQuota()` |
| 请求重试 | `controller/relay.go` | `Relay()`, `getChannel()`, `shouldRetry()` |
| 渠道状态管理 | `model/channel.go` | `UpdateChannelStatus()`, `handlerMultiKeyUpdate()` |
