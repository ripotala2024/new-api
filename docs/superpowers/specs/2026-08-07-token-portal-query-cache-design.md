# token-portal 令牌查询 60s 进程内响应缓存

**日期**: 2026-08-07  
**状态**: 设计已批准  
**范围**: `token-portal` 服务端 `/api/overview`、`/api/logs`

## 1. 背景与目标

令牌查询页频繁请求会连带打到主站：

- 每次 overview/logs 都先 `locate`（主站 `/api/token/all/search`）
- overview 再打 `/api/log/stat`
- logs 再打 `/api/log/`

用户原话提到「Redis 缓存、60 秒内命中」。对齐后真实目标是 **少打主站**，不是少打 portal 本身，也不是多实例共享缓存。

### 成功标准

1. 同一令牌 + 同一筛选（logs 再加分页）在 60s 内重复请求 overview/logs，**不重复**触发主站 TokenSearch / LogStat / LogList。
2. 不引入 Redis、数据库、Go 第三方依赖；保持 token-portal「无状态、零依赖」铁律。
3. 缓存 key 不以 `token_name` / `username` 为身份，避免伪造读他人数据。
4. 错误响应不缓存；「刷新」按钮 60s 内仍走缓存。

### 非目标

- 前端本地缓存 / 防抖
- Redis / 跨实例共享缓存
- 强制刷新绕过（`force` 参数）
- 缓存 `/api/login`
- 缓存失败/限流响应
- singleflight（同 key 并发合并；可后续增强）
- 缓存 `locate` 身份映射（仍按现有安全注释，每次成功路径在 MISS 时真实校验）

## 2. 决策摘要

| 决策点 | 结论 |
|--------|------|
| 缓存落点 | 服务端进程内，非整站 Redis |
| 接口范围 | `/api/overview` + `/api/logs` |
| TTL | 固定 60s |
| 刷新行为 | 不绕过缓存 |
| 缓存粒度 | 成功响应整包 JSON |
| Key 身份维度 | `sha256(完整令牌)`，非 token_name |
| 多实例 | 不共享，可接受 |

## 3. 架构

### 3.1 数据流

```
POST /api/overview|/api/logs
  → decode body + 校验 token 非空
  → clampRange(start, end)
  → build cache key
  → HIT: 直接 write 缓存 JSON，结束
  → MISS: 现有 locate + 上游查询
       → 仅 HTTP 200 成功体序列化后写入缓存（TTL 60s）
       → 原样返回
```

错误路径（401/403/429/502/5xx）**不写缓存**，与现有 `writeLocateErr` 行为一致。

### 3.2 与现有安全注释的关系

`viewer.go` 明确：**不缓存「令牌 → 身份」映射来跳过 TokenSearch**，原因是若只靠前端回传的 token_name/username，伪造成本远低于猜完整令牌。

本设计不违反该约束：

- 缓存的是「完整令牌哈希 + 查询参数 → 整包成功响应」
- 调用方必须持有完整令牌才能生成相同 key
- MISS 时仍走真实 `locate`，由主站校验令牌

HIT 时 60s 内不重新校验令牌状态（禁用/过期/耗尽）。可接受：自助查询页允许最多 60s 延迟；被禁用令牌最坏多展示 60s 旧数据。

### 3.3 组件

在 `token-portal/internal/feature/viewer` 内新增小型缓存（不新开跨包依赖）：

| 单元 | 职责 |
|------|------|
| `responseCache` | 线程安全 map：`key → {body []byte, expireAt}`；Get/Set；TTL 过期；容量上限淘汰 |
| key 构造 | overview/logs 各自函数，输入 token + 筛选字段 |
| handler 接入 | `handleOverview` / `handleLogs` 入口查缓存、成功后写缓存 |

建议文件：

- `token-portal/internal/feature/viewer/cache.go` — 缓存结构与 key
- 改动 `api.go` — 两处 handler 接入
- 测试：`cache_test.go` 与/或扩展 `viewer_test.go`

`Viewer` 持有一个 `responseCache` 实例（`New` 时创建）。

## 4. 缓存 Key

明文令牌**不得**出现在 key 字符串中（避免日志/调试外泄）。使用 SHA-256 hex。

```
overview:v1:{sha256(token)}:{station}:{model}:{start}:{end}
logs:v1:{sha256(token)}:{station}:{type}:{model}:{start}:{end}:{page}:{pageSize}
```

规则：

1. `token` 先 `normalizeKey`（TrimSpace），再 hash。
2. `start`/`end` 使用 **clampRange 之后** 的值，再压到 **与 TTL 同宽的时间桶**（`sec - sec%60`，0 保留）。  
   原因：前端快捷 TAB（当日/近 N 天）每次 `resolveRange` 用 `now.unix()`，秒级漂移会使同 TAB 回点全 MISS。
3. `station` 用请求体中的 preferred station 字符串（可空）；与现有请求参数一致即可。
4. `page` 对 logs 使用 `max(page, 1)` 与响应口径一致。
5. `model` / 空字段保持原字符串，不做模糊匹配。
6. key 版本前缀 `v1`，响应结构变更时可升 `v2` 自然失效旧缓存。

## 5. 缓存行为细节

### 5.1 TTL 与容量

- TTL：固定 `60 * time.Second`（本版不引入 env 配置）。
- 容量上限：约 **1024** 条；超出时淘汰（优先过期条目，其次任意/最旧一条即可，不要求严格 LRU）。
- 无后台 GC 协程要求：Get 时惰性过期；Set 时顺带清理亦可。

### 5.2 存储内容

- 存 **已序列化的 JSON 字节**（与 `writeJSON` 输出等价），HIT 时设 `Content-Type: application/json` 后直接写 body。
- 不存 HTTP status（仅成功路径入库，隐含 200）。

### 5.3 并发

- `sync.Mutex` 保护 map 即可（查询 QPS 低，无需分片）。
- 本版不做 singleflight：并发 MISS 可能短暂重复打主站，可接受。

### 5.4 刷新按钮

前端 `refreshAll` 仍调用现有 API，**无** `force` 参数；60s 内命中服务端缓存。

## 6. 铁律符合性

| 铁律 | 本设计 |
|------|--------|
| Go 零第三方依赖 | 仅 `crypto/sha256`、`sync`、标准库 |
| 无状态（不连 DB/Redis、不写盘） | 进程内存；重启即清空 |
| 与其他项目无耦合 | 仅改 token-portal |
| 令牌不落盘、不进日志 | key 用 hash；日志不得打印明文 token 或完整 key 中的敏感段（hash 可记） |
| 管理员 SK 不下发 | 不变 |

**为何不用 Redis**：用户动机是减主站压力；进程内 TTL 已满足。Redis 会破无状态与零依赖，且 token-portal 无现成 Redis 配置面。

## 7. 测试计划

标准库 `testing`（保持零依赖）：

1. **命中**：同一 overview 请求两次，第二次不触发上游 TokenSearch/LogStat（用 fake upstream 计数）。
2. **隔离**：不同 token / 不同 model / 不同时间窗 / 不同 page 不互相命中。
3. **过期**：将 TTL 在测试中可注入（构造 `responseCache` 时传 duration），短 TTL 后回源。
4. **错误不缓存**：上游 429/502 后，下一次仍会再次请求上游。
5. **logs 分页**：page=1 与 page=2 key 不同。

实现提示：为便于测 TTL，`newResponseCache(ttl, maxEntries)` 可注入；生产 `New` 用 60s / 1024。

## 8. 实现步骤（供计划阶段）

1. 新增 `responseCache` + key 构造 + 单测。
2. `Viewer` 持有 cache；`handleOverview` / `handleLogs` 接入 HIT/MISS。
3. 扩展 viewer HTTP 测试：假上游调用次数断言。
4. 跑 `go test ./...`、`go vet ./...`（token-portal 目录）。
5. 文档：`token-portal/CLAUDE.md` / README 可补一句「查询响应进程内缓存 60s」（可选，若行为对运维可见则补）。

## 9. 风险与后续

| 风险 | 缓解 |
|------|------|
| 令牌禁用后 60s 内仍可见旧数据 | 接受；文档注明 |
| 多副本各自缓存，减负不均 | 接受；真要共享再评估 Redis（需破铁律专项） |
| 并发 MISS 打穿 | 可后续加 singleflight |
| 内存膨胀 | maxEntries 上限 + 短 TTL |

## 10. 已否决方案

1. **Redis 60s**：破无状态/零依赖，非当前目标。
2. **仅缓存 LogStat/LogList**：仍每次 locate，省流有限。
3. **前端 60s 缓存**：不解决多用户/多标签对主站的压力；本版不做。
4. **强制刷新绕过**：用户选择刷新仍走缓存。
