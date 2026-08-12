# 会话轨迹保存完全异步化设计

**日期**: 2026-08-12  
**作者**: AI Assistant (Claude Code)  
**状态**: 设计评审中

## 目标

让会话轨迹保存完全异步，故障不影响主业务请求链路：
- 同步段开销 < 0.5ms
- Worker 池满时丢弃记录而非阻塞请求
- Panic 不逃逸到用户响应
- 内存可控（峰值 < 1.5 GB）

---

## 一、现状问题

### 1.1 阻塞风险

**Worker 池默认阻塞**（`common/trace_writer.go:17`）：
- 池满时 `Submit` 调用 `p.cond.Wait()`，请求 goroutine 被挂住
- Redis 抖动 + 高并发时，主业务被 trace 拖慢

### 1.2 同步段过重

`middleware/trace_interceptor.go` 在请求线程上做的事：

| 动作 | 位置 | 开销 |
|---|---|---|
| `GetUserSetting` 查开关 | `:27` | 1-2ms Redis 查询 |
| 请求体 `Unmarshal` | `:39` | JSON 解析 CPU |
| SSE `Reassemble` | `:81` | 正则 + 逐 event 解析 |
| `buildTraceRecord` | 前者同步 | 结构体组装 |

### 1.3 无上限内存

- `traceResponseWriter.body` 和 `StreamCollector.chunks` 不限长
- 长回复 × 高并发 = 内存放大（200 并发 × 4 MiB = 无保护时可能数 GB）

### 1.4 Aggregator 长期堆积

**Uploader 进程内存模型**：
- 会话超时 300 秒才上传
- 30 分钟长会话 × 300 条记录 × 50 KB = 15 MB/会话 驻留内存
- 峰值 200 并发会话 = **3.5 GB**

---

## 二、架构设计

### 2.1 数据流

```
┌─────────────────────┐
│  请求 Goroutine     │
│  (同步段 <0.5ms)    │
├─────────────────────┤
│ 1. 全局开关检查     │
│ 2. ReadAll 请求体   │
│ 3. 响应拷贝 (cap)   │
│ 4. 打快照结构体     │
│ 5. Submit 到池      │
│    └─ 非阻塞模式    │
└──────┬──────────────┘
       │
       ▼
┌─────────────────────┐
│  Worker 池 (异步)   │
│  100 workers        │
├─────────────────────┤
│ 1. 用户开关检查     │
│ 2. JSON 解析        │
│ 3. SSE Reassemble   │
│ 4. buildTraceRecord │
│ 5. Redis RPUSH      │
│    └─ 2s 超时       │
└──────┬──────────────┘
       │
       ▼
┌─────────────────────┐
│  Redis 队列         │
│  trace:queue        │
│  (消息队列，2s 内   │
│   消费后即删除)     │
└──────┬──────────────┘
       │
       ▼
┌─────────────────────┐
│  Uploader 进程      │
│  (独立进程)         │
├─────────────────────┤
│ Consumer:           │
│  批量消费 100条/2s  │
│                     │
│ Aggregator:         │
│  按 session 聚合    │
│  内存 map[string]*  │
│  SessionBuffer      │
│                     │
│ 触发上传:           │
│  - 50条/会话        │
│  - 5MB/会话         │
│  - 120s 超时        │
│                     │
│ Uploader:           │
│  追加写 OSS JSONL   │
└─────────────────────┘
```

### 2.2 快照结构体

```go
type traceSnapshot struct {
    userID, tokenID, status int
    sessionID, flowID       string
    rawRequest              []byte  // 未解析
    rawResponse             []byte  // 未解析（cap 限制）
    isStreaming, truncated  bool
    duration                float64
}
```

**设计原则**：
- 同步段只做 memcpy，不解析
- Worker 收到快照后才解析 JSON、重组 SSE
- `buildTraceRecord` 改为收快照而非 `*gin.Context`，彻底解耦

---

## 三、核心改造

### 3.1 Worker 池非阻塞化

**改造点**：`common/trace_writer.go:17`

```go
traceWorkerPool, _ = ants.NewPool(
    100,
    ants.WithPreAlloc(true),
    ants.WithNonblocking(true),  // 新增
)
```

**行为变化**：
- 池满时 `Submit` 立即返回 `ants.ErrPoolOverload`
- 计数丢弃 + ERROR 日志 + Prometheus 指标 `trace_discarded_total{reason="pool_full"}`

### 3.2 同步段瘦身

| 动作 | 现在位置 | 改后位置 | 收益 |
|---|---|---|---|
| 全局开关检查 | `:19`（已有） | **提前到最前** | 全局关闭时跳过后续开销 |
| 用户级开关检查 | 同步（`:27`） | worker 内 | 省 1-2ms Redis 查询（已有缓存） |
| 请求体 `Unmarshal` | 同步（`:39`） | worker 内 | 省 JSON 解析 CPU |
| SSE `Reassemble` | 同步（`:81`） | worker 内 | 省正则 + 逐 event 解析 |
| `buildTraceRecord` | 前者同步 | worker 内 | 省结构体组装 |

**同步段残留**（无法异步）：
- `io.ReadAll` 请求体 + restore（必须在 handler 前完成）
- `traceResponseWriter.Write` 拷贝响应到 buffer（必须同步捕获）

### 3.3 响应缓冲 Cap

**改造点**：`middleware/trace_interceptor.go`

```go
type traceResponseWriter struct {
    gin.ResponseWriter
    body       *bytes.Buffer
    bodyMaxLen int           // 新增
    truncated  bool          // 新增
}

func (w *traceResponseWriter) Write(b []byte) (int, error) {
    if !w.truncated && w.body.Len() < w.bodyMaxLen {
        toWrite := b
        if w.body.Len()+len(b) > w.bodyMaxLen {
            toWrite = b[:w.bodyMaxLen-w.body.Len()]
            w.truncated = true
        }
        w.body.Write(toWrite)
    }
    return w.ResponseWriter.Write(b)
}
```

**上限设定**：
- 环境变量 `TRACE_RESPONSE_MAX_BYTES`，默认 `4194304`（4 MiB）
- 超限标记：`response_truncated: true` + 原始长度记录到日志
- Prometheus 指标：`trace_buffer_truncated_total`

### 3.4 双层 Recover

**同步段**：
```go
func TraceInterceptor() gin.HandlerFunc {
    return func(c *gin.Context) {
        defer func() {
            if r := recover(); r != nil {
                common.SysError(fmt.Sprintf("trace interceptor panic: %v", r))
            }
        }()
        // ... 现有逻辑
    }
}
```

**Worker 段**：
```go
func asyncWriteTrace(snapshot traceSnapshot) {
    defer func() {
        if r := recover(); r != nil {
            common.SysError(fmt.Sprintf("trace worker panic: %v", r))
        }
    }()
    // ... 解析 + 写 Redis
}
```

### 3.5 Uploader 批量优化

**现状瓶颈**：
- 会话超时 300 秒才上传
- 长会话所有记录驻留 Aggregator 内存
- 峰值 200 并发会话 = 3.5 GB

**优化策略**：

| 触发条件 | 阈值 | 目的 |
|---|---|---|
| **记录数** | 单会话 ≥ 50 条 | 长会话分批上传，Aggregator 释放内存 |
| **内存** | 单会话 ≥ 5 MB | 超大请求/响应立即落盘 |
| **超时** | 120 秒（从 300 秒缩短） | 短会话快速归档 |

**实现关键**：
- OSS 同一个 `{token_id}/{session_id}.jsonl` 文件支持**追加写**
- 单会话超过 50 条/5 MB 时，上传已有记录，Aggregator 删除该会话
- 后续新记录继续追加到同一文件
- 超时 120 秒后最后一次写入

**追加写实现**（OSS 不支持真正 append，走 GET + PUT）：
```go
func (u *Uploader) AppendSession(ctx context.Context, tokenID int, sessionID string, records []TraceRecord) error {
    key := fmt.Sprintf("%d/%s.jsonl", tokenID, sessionID)
    
    // 读取已有内容
    existing, _ := u.store.Get(ctx, key)
    
    // 追加新记录
    var buf bytes.Buffer
    if len(existing) > 0 {
        buf.Write(existing)
    }
    for _, record := range records {
        line, _ := json.Marshal(record)
        buf.Write(line)
        buf.WriteByte('\n')
    }
    
    // 覆盖写回
    return u.store.Put(ctx, key, buf.Bytes())
}
```

**Aggregator 内存优化**：
```go
func (a *Aggregator) ShouldUploadEarly(sessionID string) bool {
    buffer := a.sessions[sessionID]
    
    // 记录数超限
    if len(buffer.Records) >= 50 {
        return true
    }
    
    // 内存超限（估算）
    estimatedSize := len(buffer.Records) * 100_000 // 100KB/条保守估算
    if estimatedSize >= 5_000_000 { // 5 MB
        return true
    }
    
    return false
}
```

---

## 四、容量设计

### 4.1 实测数据

**业务量**（2026 年 4-5 月）：
- 日均：6-8 万条
- 峰值小时：22,000 条/小时
- 峰值分钟：367 条/分钟
- 并发估算：200 请求（按 15s 时长 × 2 倍突发）

**单条记录大小**（基于真实 JSONL）：
- 短对话：14 KB
- 常规：50-90 KB（主流）
- 长上下文：125 KB（完整 GPU kernel 规格）

### 4.2 内存占用

**主站（relay 进程）**：
- 同步缓冲：200 并发 × 4 MiB = **800 MB**
- Worker 池：忽略不计（只持有快照结构体）

**Redis 队列（trace:queue）**：
- 正常：< 1 MB（消费延迟 < 2 秒）
- OSS 挂 10 分钟：183 MB
- OSS 挂 1 小时：**1.1 GB**

**Uploader 进程（Aggregator）**：
- 优化前：700 活跃会话 × 500 KB = **3.5 GB** ❌
- 优化后：200 活跃会话 × 50 条 × 50 KB = **500 MB** ✅

**Redis 2 GB 总结**：
- 正常负载：< 1.5 GB（队列 + Aggregator + 现有缓存）
- 极端场景（OSS 挂 1 小时）：< 1.6 GB
- **余量**：400 MB

### 4.3 Worker 池容量

**池大小**：100
- 峰值请求：367 条/分钟 = 6.1 条/秒
- 平均异步处理时长：10ms（解析 + Redis）
- 需要 worker 数：6.1 × 0.01 = 0.06 个（远小于 100）

**结论**：100 个 worker + 非阻塞模式足够，池满丢弃策略可兜住极端突发。

---

## 五、监控指标

### 5.1 新增 Prometheus 指标

**主站**：
```go
trace_discarded_total{reason="pool_full"}           // 池满丢弃计数
trace_buffer_truncated_total                        // 响应超限截断计数
trace_sync_duration_seconds{stage="memcpy"}         // 同步段耗时
```

**Uploader**：
```go
trace_queue_length                                  // Redis 队列深度
trace_queue_bytes                                   // Redis 队列内存占用（估算）
trace_aggregator_sessions                           // Aggregator 活跃会话数
trace_aggregator_memory_bytes                       // Aggregator 内存占用（估算）
trace_upload_lag_seconds                            // 最老记录的延迟
trace_upload_duration_seconds{result="success|fail"}// 上传耗时
```

### 5.2 告警规则

```yaml
# Redis 队列堆积
- alert: TraceQueueBacklog
  expr: trace_queue_length > 5000
  for: 5m
  annotations:
    summary: "Trace 队列堆积 {{ $value }} 条，OSS 可能故障"

# 池满丢弃
- alert: TracePoolOverload
  expr: rate(trace_discarded_total[1m]) > 1
  for: 1m
  annotations:
    summary: "Trace worker 池满，每分钟丢弃 {{ $value }} 条"

# Uploader 延迟
- alert: TraceUploadLag
  expr: trace_upload_lag_seconds > 600
  for: 5m
  annotations:
    summary: "Trace 上传延迟 {{ $value }}s，消费速度不足"

# Aggregator 内存堆积
- alert: TraceAggregatorMemoryHigh
  expr: trace_aggregator_memory_bytes > 1_000_000_000
  for: 5m
  annotations:
    summary: "Aggregator 内存占用 {{ $value | humanize }}B，超过 1GB"
```

---

## 六、实施步骤

1. **`common/trace_writer.go`**
   - 池加 `WithNonblocking`
   - `AsyncWriteTrace` 新签名（收快照结构体）
   - Worker 内移入解析 + 开关检查 + recover

2. **`middleware/trace_interceptor.go`**
   - 同步段瘦身（只留 memcpy）
   - `traceResponseWriter` 加 cap
   - 整体 `defer recover()`

3. **`common/trace_config.go`**
   - 新增环境变量 `TRACE_RESPONSE_MAX_BYTES`（默认 4194304）

4. **`cmd/trace-uploader/aggregator.go`**
   - 新增 `ShouldUploadEarly()` 方法

5. **`cmd/trace-uploader/uploader.go`**
   - 新增 `AppendSession()` 方法（追加写）

6. **`cmd/trace-uploader/main.go`**
   - 在 `uploadReadySessions` 调用前检查 `ShouldUploadEarly`
   - 修改超时从 300 秒到 120 秒

7. **监控指标**
   - 新增上述 9 个 Prometheus 指标

8. **测试**
   - 池满不阻塞
   - Panic 不逃逸
   - 超限截断
   - 异步解析正确
   - Uploader 提前上传
   - 追加写同一文件

9. **验证**
   ```bash
   go build ./...
   go test ./middleware/... ./common/... ./cmd/trace-uploader/...
   ```

---

## 七、风险与缓解

| 风险 | 影响 | 缓解 |
|---|---|---|
| 响应截断导致 trace 不完整 | 长会话后半段丢失 | 4 MiB 覆盖 99% 场景；标记 `truncated` 可观测 |
| 池满丢弃 trace | 部分会话无记录 | ERROR 日志 + Prometheus 告警；优先保证主业务 |
| 追加写 OSS 失败 | 记录留在 Aggregator | 下轮重试；最差丢单次上传的 50 条 |
| Redis OOM | 主业务缓存被驱逐 | `maxmemory-policy noeviction` + 队列长度告警 |
| Aggregator OOM | trace-uploader 崩溃 | 50 条/5 MB 提前上传；崩溃后启动恢复机制 |

---

## 八、验收标准

1. **性能**：同步段开销 < 0.5ms（memcpy 两次）
2. **隔离**：池满时丢弃 trace，主业务 latency 不受影响
3. **稳定**：Panic 不逃逸，ERROR 日志可观测
4. **内存**：峰值 200 并发时 Aggregator < 600 MB
5. **可观测**：Prometheus 指标齐全，告警规则生效

---

## 九、后续优化

1. **流式写 OSS**：长会话每 10 条追加一次，进一步降低 Aggregator 内存
2. **压缩存储**：JSONL 用 gzip 压缩，节省 OSS 成本
3. **分级采样**：普通用户 1% 采样，付费用户 100%
4. **热点分析**：高频 session_id 单独告警

---

## 附录

### A. 相关文件

- `middleware/trace_interceptor.go` — 同步段采集
- `common/trace_writer.go` — Worker 池
- `cmd/trace-uploader/main.go` — Uploader 主循环
- `cmd/trace-uploader/aggregator.go` — 内存聚合器
- `cmd/trace-uploader/uploader.go` — OSS 上传器

### B. 参考数据

- 实测 JSONL 样本：`/Users/sirius/Downloads/session/*.jsonl`
- 4 月日均 63,593 条
- 峰值小时 22,000 条
- 单条平均 50-90 KB
