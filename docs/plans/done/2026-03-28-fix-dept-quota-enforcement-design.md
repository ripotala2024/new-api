# 修复部门（TokenDept）额度限制失效

## 问题描述

部门的消耗（used_quota）已远超配置的额度上限（quota_limit），但部门下的 key 仍能继续使用，部门额度限制形同虚设。

## 根因分析

### 根因 1（最核心）：新计费路径缺失部门额度更新

普通 chat/completion 请求走 `PostTextConsumeQuota` → `SettleBilling` → `BillingSession.Settle`，这条新路径只更新了钱包/订阅和令牌额度，**完全没有更新部门的 used_quota**。

同样受影响的路径：
- `PostAudioConsumeQuota` → `SettleBilling` → `BillingSession.Settle`（缺失部门更新）
- `PostWssConsumeQuota`（既没调用 SettleBilling 也没调用 PostConsumeQuota，完全缺失）

只有旧路径 `PostConsumeQuota`（MJ Proxy、违规费用等）中有部门额度更新逻辑。

### 根因 2：Trust Bypass 跳过部门额度预检查

`billing_session.go` 的 `preConsume()` 中，`shouldTrust()` 返回 true 时 `effectiveQuota = 0`，导致 `PreConsumeTokenQuota`（含部门额度检查）被完全跳过。

trust 阈值仅 ¥10（硬编码 `10 * QuotaPerUnit`），几乎所有正常用户都会命中。

### 根因 3：Redis 缓存过期静默丢弃增量

`common/redis.go` 的 `RedisHIncrBy` 在 key TTL ≤ 0 时直接 `return nil`，导致 `CacheIncrTokenDeptUsedQuota` 增量丢失。缓存重建时从 DB 读取，但 DB 值在 `BatchUpdateEnabled` 模式下也可能滞后。

## 修复方案（方案 C）

采用最小改动策略，不触碰 BillingSession 核心结算流程。

### 修复 1：在各 PostXxxConsumeQuota 中补充部门额度更新

提取部门额度更新为公共函数 `postUpdateTokenDeptQuota`，在以下三处调用：

- `PostTextConsumeQuota`：在 `SettleBilling` 调用之后
- `PostAudioConsumeQuota`：在 `SettleBilling` 调用之后
- `PostWssConsumeQuota`：在现有逻辑之后

逻辑与现有 `PostConsumeQuota` 中的部门更新一致：
1. `BatchUpdateEnabled` 时走批量队列，否则直接 DB 更新
2. Redis 启用时同步 `HINCRBY` 更新缓存
3. 更新后检查是否超限并记录告警日志

### 修复 2：在 preConsume 中添加部门额度硬检查

在 `BillingSession.preConsume()` 的 trust 判断之前，加入部门额度检查：

```go
// ---- 部门额度硬限制（不受信任旁路影响）----
if s.relayInfo.TokenDeptId > 0 {
    dept, err := model.GetTokenDeptCache(s.relayInfo.TokenDeptId)
    if err != nil { ... }
    if dept.QuotaLimit > 0 && dept.UsedQuota+quota > dept.QuotaLimit { ... }
}
```

此检查独立于 trust bypass，确保部门额度始终被校验。

### 修复 3（防御加固）：RedisHIncrBy 过期 key 处理

`RedisHIncrBy` 在 TTL ≤ 0 时返回特定错误（如 `ErrKeyExpired`），让调用方感知缓存失效。调用方可选择忽略（当前行为）或触发缓存重建。

需评估影响范围：`RedisHIncrBy` 还被 `CacheIncrUserQuota` 和 `CacheIncrTokenQuota` 调用，修改需确保这些调用方也能正确处理。

### 修复 4：统一额度检查逻辑

middleware 层 `auth.go:404` 用 `>=`（已用 >= 上限），`PreConsumeTokenQuota` 用 `+quota >`（已用+本次 > 上限）。统一为 `+quota >` 语义，允许刚好用完但不允许超出。

## 影响范围

| 文件 | 改动 |
|------|------|
| `service/quota.go` | 提取 `postUpdateTokenDeptQuota` 公共函数；PostAudioConsumeQuota、PostWssConsumeQuota 中调用 |
| `service/text_quota.go` | PostTextConsumeQuota 中调用 `postUpdateTokenDeptQuota` |
| `service/billing_session.go` | preConsume 中添加部门额度硬检查 |
| `common/redis.go` | RedisHIncrBy 过期 key 返回错误（可选） |
| `middleware/auth.go` | 统一额度检查条件为 `+quota >` |

## 性能影响

- 读：`GetTokenDeptCache` 走 Redis，微秒级，middleware 层已预热缓存
- 写：与现有 `UpdateUserUsedQuotaAndRequestCount`、`UpdateChannelUsedQuota` 同一量级
- 支持 `BatchUpdateEnabled` 批量模式，高频场景无压力

## 测试要点

1. 部门额度接近上限时，请求应被正确拦截
2. trust bypass 用户也应受部门额度限制
3. 普通 text/audio/wss 请求后，部门 used_quota 应正确递增
4. Redis 缓存过期后，部门额度检查仍应正确工作（回退 DB）
5. BatchUpdate 模式下，部门额度更新应正确入队
