# 会话轨迹「一个会话一个文件」设计

日期：2026-08-10
分支：`worktree-token-session-trace`
Tier：2（触及发布路径与并发写入，走 Superpowers 计划模式）

## 背景

当前 `cmd/trace-uploader` 每次 flush 都用 `PutObject` 写一个新的 OSS 对象，key 形如：

```
traces/{token_id}/{session_id}/{YYYY-MM-DD-HH}-{instance}-{unixNano}-{seq}.jsonl
```

一个长会话因此散落成多个分片文件。目标是改为一个会话对应一个 OSS 文件，并在文件命名上贴近参考样本 `session_866083c0-5036-4967-bf09-ddde403d2713.jsonl`。

## 参考样本分析

参考文件 6.6 MB / 49 行，每行是一个完整请求-响应轮次，顶层仅四个键：

| 键 | 类型 | 说明 |
| --- | --- | --- |
| `request` | object | 完整上行请求体（`model` / `messages` / `system` / `tools` / `metadata` / `max_tokens` / `thinking` / `output_config` / `stream`） |
| `response` | object | 成功时为完整 message（`id` / `type` / `role` / `model` / `stop_reason` / `stop_sequence` / `usage` / `content`）；失败时为 `{"error": {...}}` |
| `flow_id` | string | UUID |
| `duration` | number | 秒，浮点 |

`session_id` 藏在 `request.metadata.user_id` 的 JSON 字符串里，文件名本身也带 session UUID。

## 格式对齐范围（已确认）

不做键级严格对齐。理由与边界：

1. **JSONL 内容**：保持现状，每轮保存完整 `messages` 与对应 response。历史 thinking 后续可能被清理，不能只依赖增量节点恢复，所以不改成增量结构。
2. **流式响应**：SSE chunk 重组为完整 response 后保存，与非流式统一。此逻辑已在 `middleware/trace_interceptor.go` 通过 `helper.NewStreamCollector()` 实现，本次无需改动。
3. **客户端本地字段**（`cwd` / `gitBranch` / `parentUuid`）：网关拿不到，不强行补齐。
4. **保留的额外顶层键**：`token_id` / `session_id` / `timestamp` / `instance_id` / `status` 全部保留。参考格式的消费方按需读取四个键即可，多余键不影响其解析；删掉它们会让 `controller/trace_query.go` 的过滤、排序、去重全部失效。

后续统一转 Harbor/ATIF 时再做格式收敛。

## 设计

### 1. AppendObject 单文件写入

`cmd/trace-uploader/uploader.go`：

- OSS key 改为 `traces/{token_id}/session_{session_id}.jsonl`，去掉 date-hour / instance / unixNano / seq 后缀，`uploadSeq` 字段随之删除。
- `PutObject` 改为 `AppendObject`。追加位置每次从 OSS 现取：`GetObjectDetailedMeta(key)` 读 `Content-Length`；对象不存在（404）则 position = 0。不做本地或 Redis 缓存，OSS 是唯一真相源，进程重启与换 pod 天然正确。
- `session_id` 为空时落 `session_unknown.jsonl`，不丢数据。

### 2. Redis 分布式锁串行化追加

多实例并发追加同一对象会触发 OSS `PositionNotEqualToLength`（409）。

- 追加前取锁 `trace:lock:{token_id}:{session_id}`，`SET NX EX 60`，value 为随机 token。
- 拿不到锁则跳过本轮该 session：不 ack、不 `aggregator.Remove`，records 留在 aggregator 与 processing list，下一轮 tick 重试。`GetStaleSessions` 会持续返回它，不会饿死。at-least-once 语义不变。
- 释放锁时校验 value 再删，避免误释放他人的锁。
- 保留原有 3 次重试；遇 409 时重新 HEAD 取 position 后重试，覆盖锁过期的极端窗口。

`Consumer` 已持有 `*redis.Client`，注入 `Uploader` 复用，不新增连接。

### 3. 查询侧适配

`controller/trace_query.go`：

- `readTracesWithRange` 从头部读改为尾部读：`oss.NormalizedRange("-{maxBytes}")`。单文件可超过 8 MiB 读取上限（参考样本 49 轮即 6.6 MB），从头读只能看到最老记录，最新的永远读不到。
- Range 读会切断首行，`scanTraceJSONL` 需丢弃第一行；Range 失败回退全量读时不跳行。
- `listTracesFromOSS` 的 prefix 逻辑不变，`traces/{tid}/` 仍能列到 `session_*.jsonl`。`sort.Slice(objs, key >)` 语义从「最新分片优先」变为「session_id 逆序」，不影响正确性，`matchTraceFilter` + `dedupTraces` 仍按记录字段过滤去重。
- 删除 `findLatestTraceFile`：无调用点的死代码，且 `filename[:13]` 的 date-hour 解析在新命名下必然失效。

### 4. 历史数据

忽略 OSS 上已存在的旧分片，测试阶段统一清理。不写迁移脚本。

## 主链路影响（已确认无关）

约束：全流程不能影响正常调用。

本次改动全部位于 `cmd/trace-uploader`（独立进程）与 `controller/trace_query.go`（管理端查询接口），relay 请求路径不改一行。新增的 Redis 锁、`GetObjectDetailedMeta`、`AppendObject` 都在 uploader 进程内。该约束天然满足。

### 附：审计中发现的主链路现存问题（仅记录，不在本次范围）

以下三项均在 `TraceInterceptor`（注册于 `router/relay-router.go:77`，覆盖 `/v1` 全量流量），与本次格式对齐/单文件改造无因果关系，另开任务处理。

**P1 · ants 池满会阻塞请求 goroutine。** `common/trace_writer.go:17` 建池时只给了 `WithPreAlloc(true)`，未给 `WithNonblocking(true)`。ants 默认语义是池满时 `Submit` 阻塞等待（`ants.go:532` 仅在 `Nonblocking` 或 `MaxBlockingTasks` 时返回 `ErrPoolOverload`）。100 个 worker 全部卡在 Redis 2 秒超时上时，第 101 个请求会在 `AsyncWriteTraceToRedis` 内同步等待，「异步写」退化为同步阻塞。建议修法：加 `ants.WithNonblocking(true)`，`Submit` 返回 `ErrPoolOverload` 时丢弃该条 trace 并记日志。丢一条轨迹换不阻塞请求。

**P2 · SSE 流式响应全量驻留内存。** `traceResponseWriter` 将整个响应体累积进 `bytes.Buffer`，长上下文流式回答可达数十 MB，且响应结束前无法释放。并发数百路长回答时是明确的 OOM 面。

**P3 · 请求体二次读取。** `io.ReadAll(c.Request.Body)` 将请求体全读进内存后 `Unmarshal`。影响小于 P2，但大 payload 同样翻倍占用。

## 测试

- `cmd/trace-uploader/uploader_test.go`：现有测试断言旧 key 格式，需改写。新增 key 格式断言（`traces/7/session_abc.jsonl`）。
- 为可测性抽两个小接口：`traceObjectStore`（`AppendObject` / `GetObjectDetailedMeta`）与 `sessionLocker`（`Lock` / `Unlock`），用 fake 实现覆盖：首次写（position 0）、追加（position > 0）、锁被占（跳过且不 ack）、409 重取 position 后成功。
- `controller/trace_query_test.go`：新增尾部读取与首行截断丢弃的用例。
- 按 AGENTS.md，Go 测试使用 `testify/require` 做 setup 与致命断言，`testify/assert` 做值检查。
