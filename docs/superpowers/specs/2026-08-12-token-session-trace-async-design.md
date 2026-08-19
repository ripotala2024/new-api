# 会话轨迹旁路隔离与有界异步设计

**日期**：2026-08-12
**状态**：待用户评审
**适用分支**：`worktree-token-session-trace`

## 1. 目标与非目标

### 1.1 目标

会话轨迹是旁路可观测能力，必须遵守以下优先级：

1. 主业务请求正确性与可用性；
2. 主业务延迟与资源稳定性；
3. 轨迹完整性。

具体目标：

- 轨迹功能关闭时，只进行进程内开关判断，不读取请求体、不缓冲响应、不访问 Redis 或数据库。
- 用户关闭轨迹时，复用 `TokenAuth` 已写入 Gin context 的用户设置，不重复访问 Redis 或数据库。
- 请求 goroutine 不执行 trace Redis、OSS 或数据库 I/O。
- Worker 池饱和时立即丢弃轨迹，不等待空闲 worker。
- trace 自身 panic、序列化失败、Redis 故障和 OSS 故障不改变主业务响应。
- 请求与响应捕获均有明确字节上限；trace-uploader 同时具备单会话和全局内存上限。
- Redis processing list 与 OSS 写入采用 at-least-once 语义，重复记录可识别并在查询侧去重。
- 所有性能和容量结论通过 benchmark、故障注入和运行指标验证，而不是写死未经测量的数字。

### 1.2 非目标

- 不保证开启轨迹后绝对零 CPU、零内存、零延迟开销。捕获字节必然存在有界拷贝和分配。
- 不保证资源饱和或依赖故障时轨迹零丢失。轨迹允许丢弃，主业务不允许因等待轨迹资源而阻塞。
- 不在本次改造中引入 gzip、采样策略、完整的指标平台或新的查询产品功能。
- 不重构与轨迹旁路无关的 relay、计费或日志业务。

## 2. 已验证的现状

本节仅记录由当前分支代码或实测数据确认的事实。

### 2.1 请求链路

`router/relay-router.go` 的顺序为：

```text
TokenAuth → TraceInterceptor → TokenRateLimit → Distribute → Relay
```

`TokenAuth` 已经调用 `GetUserCache`，并通过 `UserBase.WriteContext` 把完整 `dto.UserSetting` 写入 `constant.ContextKeyUserSetting`。当前 `TraceInterceptor` 再调用 `model.GetUserSetting` 是重复读取。

### 2.2 主站 trace writer

`common/trace_writer.go` 当前创建容量为 100 的 ants pool，但未启用 `WithNonblocking(true)`。ants 默认在池满时等待 worker，因而 `Submit` 可能阻塞请求 goroutine。

当前 Redis 写入发生在 worker 中，并带 2 秒 context timeout；但它使用全局 `common.RDB`，与业务缓存和其他 Redis 操作共享客户端及连接池。

### 2.3 Redis 与 Aggregator 的真实状态

trace-uploader 使用 at-least-once 消费：

```text
trace:queue
  └─ 原子 claim → trace:processing:<instance>
                        ├─ 原始 JSON 继续保留在 Redis
                        └─ 解析后加入进程内 Aggregator
```

只有 OSS 上传成功后，`AckRecords` 才从 processing list 删除原始 JSON。因此，上传前同一记录会同时存在于：

- Redis `trace:processing:<instance>`；
- Aggregator 的 `RawItems`；
- Aggregator 的已解析 `TraceRecord` 及其嵌套 map。

### 2.4 OSS 已有追加能力

当前实现已经使用阿里云 OSS `AppendObject`：

- `traceObjectStore.Size` 查询下一追加位置；
- `traceObjectStore.Append` 按 position 追加；
- Redis session lock 串行化同一会话写入；
- position mismatch 最多重试 3 次；
- 已有测试验证两批记录追加到同一 JSONL。

本设计继续使用该实现，不引入 GET 整个对象后 PUT 覆盖的方案。

### 2.5 当前超时与资源配置

代码、Docker Compose 和 K8s 示例的默认值为：

- `TRACE_UPLOAD_INTERVAL=3600` 秒；
- `TRACE_SESSION_TIMEOUT=1800` 秒；
- trace-uploader K8s memory request：128 MiB；
- trace-uploader K8s memory limit：512 MiB。

### 2.6 样本体积

`/Users/sirius/Downloads/session/*.jsonl` 共 39 条样本：

| 指标 | 完整记录 | request | response |
|---|---:|---:|---:|
| 平均 | 99,589 B | 97,484 B | 1,543 B |
| 中位数 | 104,527 B | 102,890 B | 986 B |
| P95 | 167,866 B | 166,153 B | 3,318 B |
| 最大 | 175,599 B | 174,161 B | 8,166 B |

这些样本显示 request 是主要体积来源，但样本量不足以证明生产 P99，也不能证明某个 response cap 覆盖 99% 请求。

### 2.7 历史 relay 流量

2026 年 4～6 月消费与错误日志统计：

| 月份 | 日均 relay 日志 | 最大日 relay 日志 |
|---|---:|---:|
| 4 月 | 63,592 | 212,901 |
| 5 月 | 46,112 | 87,417 |
| 6 月 | 41,720 | 72,459 |

请求 `use_time`：平均 18.4 秒、P50 6 秒、P95 62 秒、P99 218 秒。根据该时间范围累计 `use_time` 推算的平均并发约 10.74。异常错误风暴可在单分钟内产生数千条错误日志，因此日志数不能直接等同于在途请求数。

## 3. 设计原则

### 3.1 Fail-open 只适用于 trace 自身

- trace 前置检查或后处理失败：记录错误并跳过轨迹。
- `c.Next()` 中的业务 panic：必须继续交给全局 Gin recovery，TraceInterceptor 不得吞掉。

### 3.2 请求线程只做有界、进程内操作

允许：

- 原子/内存开关读取；
- Gin context 读取；
- 有界响应拷贝；
- 组装不含 `*gin.Context` 的快照；
- nonblocking worker submit。

禁止：

- trace Redis/OSS/数据库 I/O；
- JSON/SSE 重组；
- 无上限 body 读取或复制；
- 等待 worker 空闲。

### 3.3 资源必须有两级上限

- 主站：单请求捕获上限、worker 并发上限。
- uploader：单 session buffer 上限、全局 Aggregator 上限。

达到上限时不能无限增长；必须 flush、暂停 claim 或丢弃，并产生可观测信号。

### 3.4 隔离依赖资源

若目标是 trace Redis 故障或压力不影响业务 Redis，则 trace 必须使用独立客户端；生产推荐使用独立 Redis 实例。仅使用同一实例的不同 DB 无法隔离 CPU、内存、网络和事件循环压力。

## 4. 目标架构

```text
主请求进程
┌──────────────────────────────────────────────┐
│ TokenAuth                                    │
│  └─ 用户设置已写入 Gin context              │
│                                              │
│ TraceInterceptor                             │
│  ├─ 全局开关（进程内）                       │
│  ├─ 用户开关（Gin context）                  │
│  ├─ 安装有界 response writer                 │
│  ├─ c.Next()                                 │
│  ├─ 创建不含 Gin context 的不可变快照        │
│  └─ nonblocking Submit                       │
│       ├─ accepted → trace worker             │
│       └─ overloaded → 丢弃 + 计数 + 限频日志 │
│                                              │
│ trace worker                                 │
│  ├─ trace 自身 recover                       │
│  ├─ JSON/SSE 解析                            │
│  ├─ 构造 TraceRecord                         │
│  └─ 独立 trace Redis client RPUSH            │
└──────────────────────────────────────────────┘
                         │
                         ▼
独立 Trace Redis（生产推荐）
┌──────────────────────────────────────────────┐
│ trace:queue                                  │
│ trace:processing:<instance>                  │
│ trace:heartbeat:<instance>                   │
│ trace:lock:<token>/<session>                 │
└──────────────────────────────────────────────┘
                         │
                         ▼
trace-uploader
┌──────────────────────────────────────────────┐
│ Consumer：受全局内存水位控制的 batch claim  │
│ Aggregator：按 session 保存 raw JSON         │
│ Flush：条数/字节/idle/global watermark       │
│ Uploader：现有 OSS AppendObject              │
│ ACK：OSS 成功后精确删除 processing 记录      │
└──────────────────────────────────────────────┘
```

## 5. 主请求链路设计

### 5.1 开关读取

#### 全局开关

继续使用进程内 `common.TraceEnabled()`，不访问外部依赖。因其会被运行时配置更新并被多个 goroutine 读取，实施时应使用 `atomic.Bool` 或等价同步机制，消除 data race。

#### 用户开关

从 `constant.ContextKeyUserSetting` 读取 `dto.UserSetting`：

```go
userSetting, ok := common.GetContextKeyType[dto.UserSetting](
    c,
    constant.ContextKeyUserSetting,
)
if ok && !userSetting.RecordTrace {
    c.Next()
    return
}
```

策略：

- context 中存在设置：以设置为准；
- context 缺失：fail-open 到主业务，即跳过 trace，不补查 Redis/DB；
- 不把用户开关检查移入 worker，因为那会让已关闭 trace 的用户仍承担捕获成本。

### 5.2 请求捕获

不再在 TraceInterceptor 前置阶段直接 `io.ReadAll(c.Request.Body)`。

优先级：

1. relay 已生成的最终上游请求原始 JSON bytes；
2. 若该 relay 路径不能提供最终请求 bytes，则使用 BodyStorage 的只读快照；
3. 无安全快照时跳过 request 字段，不影响主请求。

改造 `storeModifiedRequestToContext`：

- 不在请求 goroutine 内把 `jsonData` 解析成 `map[string]interface{}`；
- 保存不可变 `[]byte` 副本或明确所有权转移后的 bytes；
- 快照创建后不再引用会被下游修改的 buffer；
- 不引用请求结束后会被 `BodyStorageCleanup` 关闭的存储对象。

请求捕获上限：

- 新配置 `TRACE_REQUEST_MAX_BYTES`；
- 初始默认值必须由样本与压测决定，不能在 spec 中声称覆盖率；
- 超限时记录前 N 字节并设置 `request_truncated=true`，或按最终实施选择仅记录元数据；
- 默认不得超过业务 `MAX_REQUEST_BODY_MB`，且不能因 trace 再物化整个 128 MiB 请求。

### 5.3 响应捕获

`traceResponseWriter` 对传给下游客户端的所有 bytes 原样透传，只对旁路副本做 cap：

```go
type traceResponseWriter struct {
    gin.ResponseWriter
    body       bytes.Buffer
    limit      int
    observed   int64
    truncated bool
}
```

要求：

- `Write` 和 `WriteString` 始终先保证原响应语义不变；
- 最多复制 `limit` 字节；
- `observed` 记录实际观察到的响应总字节数；
- 超限设置 `response_truncated=true`；
- 不对 WebSocket 路径启用 HTTP body 捕获，除非另有独立协议设计；
- 必须验证 `Flush`、SSE、status code 和 Gin writer 可选接口行为不回归。

配置：

- `TRACE_RESPONSE_MAX_BYTES`；
- 默认值在实现前先以生产样本/影子流量 benchmark 确认；
- 建议初始候选为 1 MiB 和 4 MiB，两档压测后选择。

### 5.4 Panic 边界

错误实现：用 recover 包围 `c.Next()` 并吞掉 panic。

正确边界：

```go
c.Next() // 业务 panic 继续向外传播到全局 recovery

safeSubmitTrace(snapshot) // 只对 trace 后处理 recover
```

`safeSubmitTrace` 和 worker 各自 recover，但只捕获 trace 自身代码。

### 5.5 Nonblocking worker

使用：

```go
ants.NewPool(
    configuredSize,
    ants.WithPreAlloc(true),
    ants.WithNonblocking(true),
)
```

要求：

- `Submit` 返回 `ants.ErrPoolOverload` 时立即丢弃；
- 每条丢弃只递增原子计数器；
- ERROR 日志按窗口聚合，例如每 10 秒最多一条，内容含窗口内丢弃数；
- pool size 配置化；
- 不以“100 一定足够”为验收结论，需用 benchmark 和线上指标确认。

### 5.6 独立 trace Redis client

新增配置：

- `TRACE_REDIS_CONN_STRING`；
- `TRACE_REDIS_POOL_SIZE`；
- `TRACE_REDIS_WRITE_TIMEOUT_MS`。

回退策略：

- 生产：要求显式配置独立 trace Redis；
- 本地开发：可选择回退到 `REDIS_CONN_STRING`，启动时打印清晰警告；
- trace Redis 初始化失败：关闭 trace writer，不阻止主服务启动；
- worker 不使用 `common.RDB`。

## 6. 快照与 Worker 数据模型

快照不得持有 `*gin.Context`、`BodyStorage`、请求生命周期内的可变 buffer 或业务 Redis client。

```go
type TraceSnapshot struct {
    UserID            int
    TokenID           int
    SessionID         string
    FlowID            string
    Status             int
    DurationSeconds    float64
    Timestamp          time.Time
    InstanceID         string
    RequestJSON        []byte
    ResponseBytes      []byte
    ContentType        string
    RequestTruncated   bool
    ResponseTruncated  bool
    ResponseObserved   int64
}
```

Worker 负责：

1. 解析 `RequestJSON`；
2. 根据 `ContentType` 决定响应 JSON 解析或 SSE 重组；
3. 非 JSON 错误响应保留受 cap 限制的 `_raw`；
4. 构造 `TraceRecord`；
5. 使用项目 `common.Marshal`；
6. 写入独立 trace Redis；
7. 任一步失败只记录受限日志和计数，不影响请求。

`TraceRecord` 增加明确字段：

- `request_truncated`；
- `response_truncated`；
- `response_observed_bytes`。

新增字段保持 `omitempty`，兼容历史 JSONL。

## 7. trace-uploader 有界聚合设计

### 7.1 避免三份完整数据长期驻留

Aggregator 不再同时长期保存原始 JSON 与完整解析树。建议保存轻量条目：

```go
type BufferedRecord struct {
    TokenID   int
    SessionID string
    FlowID    string
    Timestamp time.Time
    RawJSON   string
    RawBytes  int64
}
```

Consumer 在解析 claim 记录时仅提取路由与排序所需的元数据，完整内容保留为 `RawJSON`。上传时直接把 raw JSON 拼成 JSONL，不再次 marshal 完整 map。

收益：

- Redis 中一份 raw JSON；
- uploader heap 中一份 raw JSON + 小量元数据；
- 不再长期保存第二份完整解析对象。

### 7.2 Flush 条件

配置化四个触发条件：

- `TRACE_SESSION_MAX_RECORDS`：单 session 最大未上传记录数；
- `TRACE_SESSION_MAX_BYTES`：单 session 最大未上传 raw bytes；
- `TRACE_SESSION_TIMEOUT`：session idle timeout；
- `TRACE_AGGREGATOR_MAX_BYTES`：所有 session 的 raw bytes 总水位。

建议作为初始候选、而非未经验证的最终值：

- `TRACE_SESSION_MAX_RECORDS=50`；
- `TRACE_SESSION_MAX_BYTES=4MiB`；
- `TRACE_SESSION_TIMEOUT=300s`；
- `TRACE_AGGREGATOR_MAX_BYTES=192MiB`（512 MiB Pod limit 下的保守起点）。

最终值必须通过故障注入压测和实际 heap 指标确认。

### 7.3 全局水位行为

当 Aggregator 达到高水位：

1. 优先 flush 超限、最旧或最大的 session；
2. flush 进行期间暂停 claim 新记录；
3. OSS 持续失败且水位仍高时，记录告警并保持数据在 Redis processing list；
4. 不继续 claim 导致 uploader heap 无限增长；
5. Redis 达到自身容量保护前，由队列告警触发运维处理。

### 7.4 OSS 上传

继续使用现有：

```text
Size → AppendObject(position) → position mismatch 重试
```

不新增 GET + PUT 覆盖写。

同一 session 的多批记录继续追加到：

```text
traces/<token_id>/session_<session_id>.jsonl
```

### 7.5 ACK 与重复语义

当前顺序为“OSS append 成功后 Redis ACK”，提供 at-least-once 而非 exactly-once。若进程在 append 成功和 ACK 之间崩溃，恢复后可能重复 append 同一 `flow_id`。

本设计明确：

- 保持 at-least-once；
- `flow_id` 作为逻辑去重键；
- 查询列表和下载/解析路径按 `flow_id` 去重；
- 对缺少 `flow_id` 的历史记录，以稳定复合键回退；
- 增加 append-success-before-ack-crash 的回归测试；
- 原始 OSS 对象允许存在重复行，API 返回不得重复。

若未来需要对象层 exactly-once，应改为确定性 chunk object key，不在本次范围内。

### 7.6 多实例恢复

保留现有：

- per-instance processing list；
- heartbeat；
- orphan adoption；
- session lock。

同时修复配置漂移：`Consumer` 必须使用 `Config.QueueKey`，不能继续硬编码 `trace:queue`。

## 8. 配置与部署

### 8.1 主站新增配置

| 环境变量 | 说明 |
|---|---|
| `TRACE_REDIS_CONN_STRING` | 独立 trace Redis，生产必填 |
| `TRACE_REDIS_POOL_SIZE` | trace Redis 独立连接池大小 |
| `TRACE_REDIS_WRITE_TIMEOUT_MS` | 单次 RPUSH 超时 |
| `TRACE_WORKER_POOL_SIZE` | nonblocking worker 数量 |
| `TRACE_REQUEST_MAX_BYTES` | 请求快照上限 |
| `TRACE_RESPONSE_MAX_BYTES` | 响应快照上限 |

### 8.2 uploader 新增/调整配置

| 环境变量 | 说明 |
|---|---|
| `TRACE_SESSION_MAX_RECORDS` | 单 session 未上传记录数上限 |
| `TRACE_SESSION_MAX_BYTES` | 单 session 未上传 raw bytes 上限 |
| `TRACE_AGGREGATOR_MAX_BYTES` | Aggregator 总 raw bytes 高水位 |
| `TRACE_SESSION_TIMEOUT` | idle flush 超时 |
| `TRACE_QUEUE_KEY` | Consumer 实际队列 key |

### 8.3 K8s

需要同步更新：

- 主站与 trace-uploader 的 Redis Secret/ConfigMap；
- trace-uploader memory request/limit；
- 新增配置环境变量；
- 若后续实现 uploader `/metrics`，再增加 metrics port、Service 和 ServiceMonitor。

资源值不在 spec 中拍脑袋定死。实施后按压测 heap 峰值设置：

```text
memory request ≥ 稳态 P95 heap × 安全系数
memory limit   ≥ 故障注入峰值 heap × 安全系数
```

## 9. 可观测性

### 9.1 第一阶段：必须实现

即使暂不增加 Prometheus server，也必须具有结构化、限频日志：

- worker pool 丢弃总数与窗口增量；
- trace Redis 写失败数；
- request/response 截断数；
- uploader queue/processing 长度；
- Aggregator session 数与 raw bytes；
- OSS append 成功/失败、批次条数和字节数；
- 最老 processing 记录年龄。

### 9.2 第二阶段：Prometheus

若项目决定暴露 Prometheus，完整范围包括：

- 指标注册；
- trace-uploader metrics HTTP server；
- K8s port/Service/ServiceMonitor；
- 多副本 label；
- 告警规则。

建议指标：

```text
trace_worker_submitted_total
trace_worker_dropped_total{reason}
trace_redis_write_total{result}
trace_capture_truncated_total{side}
trace_queue_records
trace_processing_records
trace_aggregator_sessions
trace_aggregator_raw_bytes
trace_upload_batches_total{result}
trace_upload_bytes_total
trace_oldest_processing_age_seconds
```

## 10. 故障模型与预期行为

| 故障 | 预期行为 |
|---|---|
| 全局 trace 关闭 | 只做内存开关判断，直接进入业务 |
| 用户 trace 关闭 | 从 context 判断，直接进入业务 |
| worker pool 满 | 立即丢弃；计数；限频 ERROR；请求不等待 |
| trace Redis 初始化失败 | 主服务继续启动；trace writer 关闭 |
| trace Redis 写超时 | worker 丢弃该记录；请求已完成，不受影响 |
| OSS 短暂失败 | 不 ACK；记录留在 processing 和 Aggregator；重试 |
| OSS 长时间失败 | Aggregator 达高水位后暂停 claim；Redis 队列增长并告警 |
| uploader OOM/重启 | processing list 恢复；可能重复 append，由 flow_id 去重 |
| 同 session 多实例竞争 | Redis session lock 串行化追加；拿不到锁本轮不 ACK |
| trace 后处理 panic | trace 自身 recover；业务响应不变 |
| 下游业务 panic | 不由 TraceInterceptor 吞掉，交给全局 recovery |

## 11. 测试策略

### 11.1 主站单元与回归测试

- 全局开关关闭：不安装 capture writer、不提交 worker。
- 用户开关关闭：只读 context，不调用 `GetUserSetting`。
- context 用户设置缺失：跳过 trace，不访问 DB/Redis。
- pool 满：`Submit` 立即返回，测试无阻塞。
- 限频 ERROR：错误风暴不会每条打印。
- trace worker panic：不逃逸。
- 业务 handler panic：仍由外层 recovery 捕获，不能被 trace 吞掉。
- response 超限：客户端收到完整响应，trace 只保留 cap 内容并打标。
- request 超限：主请求继续，trace 打标。
- SSE `Flush` 与流式响应语义不回归。
- WebSocket 路径不被错误缓冲。
- 显式状态码和非 JSON 错误体保留。

### 11.2 uploader 测试

- 条数阈值触发提前 append。
- 字节阈值触发提前 append。
- idle timeout 触发 append。
- 全局高水位暂停 claim。
- OSS 失败不 ACK、不丢 Aggregator 数据。
- append 成功后 ACK 成功：释放 processing 与 Aggregator。
- append 成功、ACK 前崩溃：恢复后可能重复；查询按 `flow_id` 去重。
- 多批 append 保持合法 JSONL 换行。
- position mismatch 重试。
- 多实例锁竞争。
- orphan processing list 恢复。
- `TRACE_QUEUE_KEY` 实际生效。

### 11.3 Benchmark

至少增加：

- `BenchmarkTraceInterceptorDisabled`；
- `BenchmarkTraceInterceptorUserDisabled`；
- `BenchmarkTraceCapture`：1 KiB、100 KiB、1 MiB、cap 边界；
- `BenchmarkTraceResponseWriter`：SSE chunk；
- `BenchmarkTraceWorker`：JSON 与 SSE 重组；
- `BenchmarkAggregatorAddAndFlush`。

验收不预先承诺 `<0.5ms`。基于 benchmark 输出确定预算，并要求：

- disabled 路径相对无 middleware 的增量接近噪声范围；
- enabled 路径无外部 I/O；
- pool overload 路径无等待；
- 资源增长不超过配置上限。

### 11.4 故障注入

上线前完成：

1. trace Redis 不可达；
2. trace Redis 高延迟；
3. OSS 返回 5xx/超时 10 分钟和 1 小时；
4. worker pool 人工占满；
5. uploader 在 append 后、ACK 前 kill；
6. 高并发长 session；
7. 512 MiB memory limit 下的 heap/GC 观察。

需要记录：

- 主业务 P50/P95/P99 延迟差；
- trace 丢弃率；
- Redis used_memory 与 fragmentation；
- queue/processing 长度；
- uploader heap、RSS、GC pause；
- OSS append 延迟与失败率。

## 12. 验收标准

### 12.1 正确性

- trace 关闭或失败不改变主业务响应 body、status、stream flush 和错误 recovery。
- 用户开关不产生额外 Redis/DB 查询。
- OSS 多批追加可生成合法 JSONL。
- API 返回按 `flow_id` 去重。

### 12.2 隔离性

- worker pool 满时请求线程不等待。
- trace Redis 故障时业务 Redis 指标与请求延迟无显著恶化；生产使用独立 trace Redis。
- OSS 故障时 uploader 达到高水位后停止 claim，heap 不继续无界增长。

### 12.3 有界资源

- 单请求 request/response 捕获不超过配置 cap。
- 单 session 和 Aggregator 总 raw bytes 不超过配置水位（允许正在上传批次的受控瞬时裕量）。
- 部署 memory limit 基于压测峰值设置，故障注入期间无 OOMKill。

### 12.4 可观测性

- 所有丢弃、截断、Redis 写失败、OSS 上传失败和高水位暂停均有计数或限频结构化日志。
- 可通过队列、processing 和 oldest-age 指标判断积压位置。

## 13. 实施范围

预计修改：

- `middleware/trace_interceptor.go`
- `middleware/trace_interceptor_test.go`
- `relay/modified_request.go`
- 相关 relay handler 及测试
- `common/trace_writer.go`
- `common/trace_writer_test.go`
- `common/trace_config.go`
- `common/trace_config_test.go`
- `common/trace.go`
- `cmd/trace-uploader/config.go`
- `cmd/trace-uploader/config_test.go`
- `cmd/trace-uploader/consumer.go`
- `cmd/trace-uploader/consumer_test.go`
- `cmd/trace-uploader/aggregator.go`
- `cmd/trace-uploader/aggregator_test.go`
- `cmd/trace-uploader/main.go`
- `cmd/trace-uploader/uploader.go`（复用现有 AppendObject，必要时仅调整 raw JSON 输入）
- `controller/trace_query.go`
- `controller/trace_query_test.go`
- `docker-compose.yml`
- `.env.trace.example`
- `deploy/k8s/trace-uploader.yaml`
- `CHANGELOG.md`

## 14. 明确不采用的方案

### 14.1 用 recover 包围 `c.Next()`

拒绝。会吞掉业务 panic，破坏全局 recovery 语义。

### 14.2 用户开关移到 worker 后再查 Redis

拒绝。`TokenAuth` 已把设置写入 context，重复查询没有必要；而且用户关闭 trace 时仍会承担捕获成本。

### 14.3 OSS GET + PUT 覆盖追加

拒绝。当前已经实现 `AppendObject`；GET + PUT 会随对象增长形成 O(n²) 网络量，并扩大并发覆盖风险。

### 14.4 仅依赖单 session 阈值

拒绝。大量未达到单 session 阈值的并发会话仍可让总 heap 无界增长，必须增加全局高水位。

### 14.5 共享业务 Redis 并宣称完全隔离

拒绝。共享实例仍共享 CPU、内存、网络和事件循环。生产要达到故障域隔离，必须使用独立 trace Redis。

## 15. 待实施阶段用数据决定的参数

下列参数目前只有候选值，不能在实现前声称为最终最优值：

- request cap；
- response cap；
- worker pool size；
- 单 session 最大记录数；
- 单 session 最大字节数；
- Aggregator 总高水位；
- idle timeout；
- trace Redis pool size；
- uploader memory request/limit。

决定顺序：

1. 真实样本分布；
2. microbenchmark；
3. OSS/Redis 故障注入；
4. 生产小流量观测；
5. 再固化默认值与告警阈值。
