# trace-uploader

独立的轨迹上传服务，从 Redis 队列消费 new-api 写入的轨迹数据，聚合后上传到阿里云 OSS。

## 功能

- 从 Redis 队列消费轨迹记录（`BLPOP trace:queue`）
- 按 session_id 在内存中聚合记录
- 触发上传条件：会话超时（默认 30 分钟）或每小时兜底
- 生成 JSONL 格式文件上传到 OSS
- 支持优雅关闭（SIGINT/SIGTERM）

## 架构

```
Redis 队列 (trace:queue)
    ↓ BLPOP 消费
Consumer (consumer.go)
    ↓ 解析 TraceRecord
Aggregator (aggregator.go)
    ↓ 按 session_id 聚合到内存
Uploader (uploader.go)
    ↓ 生成 JSONL + 追加写入
阿里云 OSS (traces/{令牌名称}_{token_id}/{YYYYMM}/{DD}/session_{session_id}.jsonl)
```

## 编译

```bash
# 本地编译
cd cmd/trace-uploader
go build -o trace-uploader .

# Docker 构建
docker build -f cmd/trace-uploader/Dockerfile -t trace-uploader:latest .
```

## 运行

### 本地运行

```bash
export REDIS_CONN_STRING="redis://localhost:6379/0"
export TRACE_OSS_ENDPOINT="oss-cn-hangzhou.aliyuncs.com"
export TRACE_OSS_ACCESS_KEY_ID="你的AccessKeyID"
export TRACE_OSS_ACCESS_KEY_SECRET="你的AccessKeySecret"
export TRACE_OSS_BUCKET="new-api-traces"
export TRACE_UPLOAD_INTERVAL="3600"        # 可选，默认 3600 秒
export TRACE_SESSION_TIMEOUT="1800"        # 可选，默认 1800 秒

./trace-uploader
```

### Docker 运行

```bash
docker run -d \
  --name trace-uploader \
  -e REDIS_CONN_STRING="redis://redis:6379/0" \
  -e TRACE_OSS_ENDPOINT="oss-cn-hangzhou.aliyuncs.com" \
  -e TRACE_OSS_ACCESS_KEY_ID="你的AccessKeyID" \
  -e TRACE_OSS_ACCESS_KEY_SECRET="你的AccessKeySecret" \
  -e TRACE_OSS_BUCKET="new-api-traces" \
  trace-uploader:latest
```

### Kubernetes 部署

```bash
kubectl apply -f ../../deploy/k8s/trace-uploader.yaml
```

详见 [K8s 部署指南](../../deploy/k8s/README.md)

## 环境变量

| 变量 | 必填 | 默认值 | 说明 |
|------|------|--------|------|
| `REDIS_CONN_STRING` | ✅ | - | Redis 连接串（格式: `redis://[:password@]host:port[/database]`） |
| `TRACE_OSS_ENDPOINT` | ✅ | - | OSS Endpoint（按 Bucket 所在地域选择） |
| `TRACE_OSS_ACCESS_KEY_ID` | ✅ | - | OSS AccessKeyID |
| `TRACE_OSS_ACCESS_KEY_SECRET` | ✅ | - | OSS AccessKeySecret |
| `TRACE_OSS_BUCKET` | ✅ | - | OSS Bucket 名称（需提前创建） |
| `TRACE_UPLOAD_INTERVAL` | ❌ | 3600 | 上传间隔（秒），兜底机制，定期检查过期会话 |
| `TRACE_SESSION_TIMEOUT` | ❌ | 1800 | 会话超时（秒），超过此时间未收到新记录则触发上传 |
| `TZ` | ❌ | UTC | 时区设置（如 `Asia/Shanghai`） |

## 查询可见性延迟（重要）

new-api 的轨迹查询接口（`GET /api/traces`、`GET /api/traces/:token_id/:session_id`）**只读 OSS**，不读 Redis。这意味着一条记录要经过下面整条链路才会出现在查询结果里：

```
new-api 写入 Redis (trace:queue)
    ↓ 立即
trace-uploader 消费 → 内存聚合
    ↓ 等会话静默 TRACE_SESSION_TIMEOUT 秒（默认 1800 秒 = 30 分钟）
追加写入 OSS 对象
    ↓ 立即
查询接口可见
```

因此存在两类「查不到但数据没丢」的情况：

1. **飞行中记录**：会话仍在活跃，或刚结束但还没静默满 `TRACE_SESSION_TIMEOUT` 秒。默认配置下，最近 30 分钟内的记录查询接口看不到。
2. **uploader 停机**：uploader 挂掉或没部署时，记录会一直堆在 Redis `trace:queue` / `trace:processing:{instance}` 里，查询接口完全看不到。恢复 uploader 后会被补传。

**想降低可见性延迟**：调小 `TRACE_SESSION_TIMEOUT`（例如 `300`，即 5 分钟静默即归档）。代价是同一会话被切成更多次追加写入，OSS 请求次数上升。

**排查「查不到」时的顺序**：

```bash
# 1. Redis 里是否还有未消费记录
redis-cli LLEN trace:queue

# 2. 是否卡在某个实例的 processing list（uploader 领取后未 ack）
redis-cli KEYS 'trace:processing:*'
redis-cli LLEN trace:processing:<instance_id>

# 3. uploader 是否存活并在打 "Appended N records to OSS"
docker logs trace-uploader --tail 50
```

查询接口的响应里带有 `pending_hint` 字段，用于提示调用方「查不到不等于没有」。

## 数据流

### 输入（Redis 队列）

队列 key: `trace:queue`

每条消息格式（JSON）:
```json
{
  "token_id": 123,
  "session_id": "sess-abc",
  "flow_id": "req-uuid",
  "timestamp": "2026-08-05T14:30:00Z",
  "request": {
    "model": "gpt-4",
    "messages": [{"role": "user", "content": "Hello"}]
  },
  "response": {
    "id": "chatcmpl-xxx",
    "choices": [{"message": {"content": "Hi"}}],
    "usage": {"total_tokens": 50}
  },
  "duration": 1.5
}
```

### 输出（OSS JSONL 文件）

路径: `traces/{令牌名称}_{token_id}/{YYYYMM}/{DD}/session_{session_id}.jsonl`

示例: `traces/prod-key_123/202609/17/session_sess-abc.jsonl`

按「令牌 → 月 → 日」三层分目录，日期取该批记录中最早的时间戳（即会话开始那天），
因此按天下载只需列举一个日目录。令牌名称中的 `/`、空格、`: \ ? #` 会被转义成
`-` / `_`，空名称落到 `unnamed`。

一个会话在同一天内对应一个对象，多轮上传以 AppendObject 追加到同一对象末尾；
会话跨天（或跨月）后，后续批次落进新的日目录，同一 `session_id` 因此可能有多个
对象，各自内容不同，查询侧都会列出。

键格式的唯一真相源是 `common.TraceSessionObjectKey`（`common/trace_object_key.go`），
查询侧的 ListObjects 前缀由同一文件导出。

历史布局仍可查询（写入侧不再产出）：

| 布局 | 路径 |
| --- | --- |
| 当前（日粒度） | `traces/{名称}_{id}/{YYYYMM}/{DD}/session_{sid}.jsonl` |
| 月粒度 | `traces/{名称}_{id}/{YYYYMM}/session_{sid}.jsonl` |
| 最早（无分层） | `traces/{id}/session_{sid}.jsonl` |

文件内容（JSONL 格式，每行一个 JSON 对象）:
```
{"token_id":123,"session_id":"sess-abc","flow_id":"req-1","timestamp":"2026-08-05T14:30:00Z","request":{...},"response":{...},"duration":1.5}
{"token_id":123,"session_id":"sess-abc","flow_id":"req-2","timestamp":"2026-08-05T14:31:00Z","request":{...},"response":{...},"duration":2.0}
```

## 上传触发机制

### 1. 会话超时触发（主动）

当会话超过 `TRACE_SESSION_TIMEOUT` 秒未收到新记录时，立即上传：

```
[14:30:00] 收到 sess-abc 的 flow-1
[14:31:00] 收到 sess-abc 的 flow-2
[14:31:30] 30 分钟后无新记录
[15:01:30] → 触发上传 sess-abc (2 条记录)
```

### 2. 定期兜底触发（被动）

每隔 `TRACE_UPLOAD_INTERVAL` 秒检查一次所有会话，上传超时的会话：

```
[15:00:00] 定期检查触发
           → 发现 sess-abc 已超时 30 分钟
           → 上传 sess-abc
```

### 3. 优雅关闭触发（强制）

收到 SIGINT/SIGTERM 信号时，立即上传所有待上传会话：

```
[15:05:00] 收到 SIGTERM 信号
           → 上传所有待上传会话（包括未超时的）
           → 退出
```

## 内存聚合器

使用内存 map 按 session_id 聚合记录：

```go
type Aggregator struct {
    sessions map[string]*SessionBuffer  // session_id -> 记录列表
    mu       sync.RWMutex                // 并发安全锁
}

type SessionBuffer struct {
    Records      []*TraceRecord
    LastActivity time.Time  // 最后一次收到记录的时间
}
```

**优点**:
- 简单高效，无外部依赖
- 并发安全（读写锁）

**缺点**:
- 重启会丢失内存中未上传的会话
- 改进方案：持久化到 Redis Hash

## 文件结构

```
cmd/trace-uploader/
├── main.go            # 主程序入口，消费循环 + 优雅关闭
├── config.go          # 环境变量配置
├── consumer.go        # Redis 队列消费
├── aggregator.go      # 内存会话聚合器
├── uploader.go        # OSS 上传逻辑
├── Dockerfile         # Docker 镜像构建
├── *_test.go          # 单元测试（13 个测试）
└── README.md          # 本文档
```

## 测试

```bash
# 运行所有测试
go test ./... -v

# 运行单个测试
go test -run TestAggregator_AddAndGet -v

# 集成测试（需要 OSS 凭据）
export TEST_OSS_ENDPOINT="oss-cn-hangzhou.aliyuncs.com"
export TEST_OSS_ACCESS_KEY_ID="你的AccessKeyID"
export TEST_OSS_ACCESS_KEY_SECRET="你的AccessKeySecret"
export TEST_OSS_BUCKET="test-bucket"
go test -run TestUploader_Upload -v
```

**测试覆盖**:
- ✅ Redis 队列消费（正常、超时、非法 JSON）
- ✅ 内存聚合器（添加、获取、删除、过期检测、并发安全）
- ✅ OSS 上传（路径生成、空记录、真实上传）

## 监控

### 日志输出

```
Starting trace uploader, upload interval: 3600 seconds
Trace uploader started, waiting for records...
Uploading session: 123/sess-abc
Appended 5 records to OSS: traces/prod-key_123/202609/17/session_sess-abc.jsonl (position 0)
Successfully uploaded 5 records for session 123/sess-abc
```

### 关键指标

1. **Redis 队列长度**
   ```bash
   redis-cli LLEN trace:queue
   ```
   - 正常: < 1000
   - 警告: > 10000（需增加副本）

2. **内存使用**
   ```bash
   # Docker
   docker stats trace-uploader

   # Kubernetes
   kubectl top pods -l app=trace-uploader
   ```
   - 正常: < 256Mi
   - 警告: 接近 limit（需增加配额）

3. **上传成功率**
   - 查看日志中 "Successfully uploaded" vs "Failed to upload"
   - 失败率 > 5% 需检查 OSS 配置

## 故障排查

### 问题 1: 连接 Redis 失败

**错误日志**:
```
Failed to connect to Redis: dial tcp: connection refused
```

**解决方案**:
- 检查 `REDIS_CONN_STRING` 格式是否正确
- 确认 Redis 服务可达（`redis-cli ping`）

### 问题 2: OSS 上传失败

**错误日志**:
```
Failed to upload after 3 retries: AccessDenied
```

**解决方案**:
- 检查 OSS AccessKey 是否正确
- 确认 AccessKey 有 `oss:PutObject` 权限
- 确认 Bucket 已创建且 Endpoint 正确

### 问题 3: 内存泄漏

**现象**: 内存持续增长不释放

**排查**:
```bash
# 查看当前聚合的会话数
# （需要暴露 metrics 接口或添加日志）
```

**可能原因**:
- 会话超时时间过长，积压过多未上传会话
- 上传失败导致会话未被 Remove

**解决方案**:
- 减少 `TRACE_SESSION_TIMEOUT`
- 检查上传失败日志，修复 OSS 配置

## 性能调优

### 副本数调整

```bash
# Kubernetes
kubectl scale deployment trace-uploader -n newapi-master --replicas=3

# Docker Compose
docker compose up -d --scale trace-uploader=3
```

**建议**:
- 小规模（<1000 req/s）: 1-2 副本
- 中等规模（1000-5000 req/s）: 3-5 副本
- 大规模（>5000 req/s）: 5-10 副本

### 配置优化

**队列积压时**:
- 减少 `TRACE_SESSION_TIMEOUT`（如 600 秒）
- 减少 `TRACE_UPLOAD_INTERVAL`（如 1800 秒）
- 增加副本数

**会话短时**:
- 减少 `TRACE_SESSION_TIMEOUT`（如 300 秒）

## 安全考虑

1. **AccessKey 保护**: 
   - ⚠️ 不要在日志中打印 AccessKeySecret
   - ✅ 使用 Kubernetes Secret 存储
   - ✅ 定期轮换 AccessKey

2. **Redis 密码**:
   - ✅ 在 `REDIS_CONN_STRING` 中包含密码
   - ✅ 使用 TLS 连接（`rediss://` 协议）

3. **OSS Bucket 权限**:
   - ✅ 仅授予 `oss:PutObject` 权限，不要授予 `oss:GetObject`（避免泄漏）
   - ✅ 配置 Bucket 私有访问

## 升级指南

### v0.1.0 → v0.2.0 (假设)

如果未来版本改为持久化到 Redis Hash：

1. 更新镜像版本
2. 增加环境变量: `TRACE_AGGREGATOR_TYPE=redis`
3. 重启服务（会从 Redis Hash 恢复状态）

## 贡献指南

欢迎贡献！改进建议：

- [ ] 持久化聚合器状态到 Redis Hash（避免重启丢失）
- [ ] 暴露 Prometheus metrics 接口
- [ ] 支持 S3/MinIO 作为存储后端
- [ ] 支持压缩 JSONL 文件（gzip）
- [ ] 支持批量上传（减少 OSS 请求次数）
- [ ] 支持优雅重启（无损切换）

## 许可证

继承 new-api 项目许可证。

## 相关文档

- [功能设计文档](../../docs/trace-feature.md)
- [快速启动指南](../../docs/QUICKSTART.md)
- [K8s 部署指南](../../deploy/k8s/README.md)
- [完整交付清单](../../docs/trace-feature-summary.md)
