# 令牌会话轨迹保存功能

## 概述

令牌会话轨迹保存功能允许 new-api 自动记录每个 API 令牌的完整请求-响应历史，按会话组织并存储到对象存储（阿里云 OSS）中。类似于 Claude Code 的会话历史记录，但集成在 new-api 内部，无需额外的代理工具。

## 功能特性

- ✅ **完整请求-响应记录**：保存每轮对话的完整输入和输出（包括流式和非流式）
- ✅ **流式响应重组**：自动将 SSE 流重组为完整的 response 对象
- ✅ **会话级组织**：按 `token_id` 和 `session_id` 组织轨迹文件
- ✅ **异步写入**：使用 Redis 队列缓冲，不阻塞主请求流程
- ✅ **独立上传器**：后台进程负责聚合和上传到 OSS
- ✅ **Web 查询界面**：提供实时查询任意 token/session 的调用历史
- ✅ **全局开关**：可通过环境变量控制功能启用/禁用

## 架构设计

```
客户端 HTTP Request
    ↓
new-api 实例（多实例）
    1. middleware: 提取 token_id 和 session_id
    2. relay: 拦截请求/响应体
       - 非流式: 直接获取完整 response
       - 流式: 边转发边缓冲，结束后重组
    3. 异步写入 Redis 队列 (RPUSH)
    ↓
Redis 队列 (trace:queue)
    ↓ BLPOP
独立上传器进程
    1. 消费 Redis 队列
    2. 按 session_id 聚合到 Redis Hash
    3. 触发上传（会话结束检测 + 每小时兜底）
    4. 生成 JSONL 文件（不压缩）
    5. 上传到 OSS
    ↓
阿里云 OSS
    ← OSS Range 请求（只读前 N 行）
Web 查询页面
    - 输入 token_id 和 session_id
    - 展示最近调用记录
    - JSON 高亮显示和折叠
```

## 数据格式

### JSONL 格式

每行一个 JSON 对象：

```json
{
  "request": {
    "model": "gpt-4",
    "messages": [{"role": "user", "content": "Hello"}],
    "stream": true
  },
  "response": {
    "id": "chatcmpl-xxx",
    "choices": [{"message": {"content": "Hi there!"}}],
    "usage": {"total_tokens": 25}
  },
  "flow_id": "req-uuid-1234",
  "duration": 2.5
}
```

### OSS 路径结构

按「令牌 → 月 → 日」分目录，一个会话在同一天内对应一个 JSONL 对象
（多轮上传以 AppendObject 追加）。日期取会话最早记录的时间戳。

```
traces/
  ├── {令牌名称}_{token_id}/
  │   ├── 202609/
  │   │   ├── 16/
  │   │   │   └── session_sess-abc.jsonl
  │   │   └── 17/
  │   │       ├── session_sess-def.jsonl
  │   │       └── session_sess-ghi.jsonl
```

格式的唯一真相源是 `common.TraceSessionObjectKey`。写入侧不再产出的历史布局
（月粒度 `…/{YYYYMM}/session_*.jsonl`、最早的 `traces/{token_id}/session_*.jsonl`）
查询侧仍然兼容。

## 配置指南

### 环境变量

```bash
# 功能总开关（必需）
TRACE_ENABLED=true

# Redis 配置（必需）
REDIS_CONN_STRING=redis://localhost:6379

# OSS 配置（必需）
TRACE_OSS_ENDPOINT=oss-cn-hangzhou.aliyuncs.com
TRACE_OSS_ACCESS_KEY_ID=your_access_key_id
TRACE_OSS_ACCESS_KEY_SECRET=your_access_key_secret
TRACE_OSS_BUCKET=your-trace-bucket

# 可选配置
TRACE_UPLOAD_INTERVAL=3600  # 上传器兜底触发间隔（秒），默认 3600
TRACE_SESSION_TIMEOUT=1800  # 会话超时判定（秒），默认 1800
```

### Docker Compose 示例

```yaml
services:
  new-api:
    image: your-registry/new-api:latest
    environment:
      - TRACE_ENABLED=true
      - REDIS_CONN_STRING=redis://redis:6379
      - TRACE_OSS_ENDPOINT=oss-cn-hangzhou.aliyuncs.com
      - TRACE_OSS_ACCESS_KEY_ID=${OSS_KEY_ID}
      - TRACE_OSS_ACCESS_KEY_SECRET=${OSS_KEY_SECRET}
      - TRACE_OSS_BUCKET=prod-trace-bucket
    depends_on:
      - redis

  trace-uploader:
    image: your-registry/trace-uploader:latest
    environment:
      - REDIS_CONN_STRING=redis://redis:6379
      - TRACE_OSS_ENDPOINT=oss-cn-hangzhou.aliyuncs.com
      - TRACE_OSS_ACCESS_KEY_ID=${OSS_KEY_ID}
      - TRACE_OSS_ACCESS_KEY_SECRET=${OSS_KEY_SECRET}
      - TRACE_OSS_BUCKET=prod-trace-bucket
    depends_on:
      - redis

  redis:
    image: redis:7-alpine
    command: redis-server --appendonly yes
    volumes:
      - redis-data:/data

volumes:
  redis-data:
```

## 使用方法

### 1. 启用轨迹功能

设置环境变量 `TRACE_ENABLED=true` 并配置 Redis 和 OSS 连接信息，然后重启 new-api。

### 2. 发送带会话 ID 的请求

客户端在请求中添加 `x-claude-code-session-id` Header：

```bash
curl -X POST https://your-api.com/v1/chat/completions \
  -H "Authorization: Bearer sk-your-token" \
  -H "x-claude-code-session-id: sess-abc-123" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-4",
    "messages": [{"role": "user", "content": "Hello"}],
    "stream": true
  }'
```

如果没有提供 `x-claude-code-session-id`，系统会自动生成一个唯一的会话 ID。

### 3. 查询轨迹记录

访问 Web 查询页面：`https://your-api.com/trace-query`

输入：
- **Token ID**：令牌的数字 ID（从数据库或管理界面获取）
- **Session ID**：会话标识符（如 `sess-abc-123`）

点击"查询"即可查看该会话的所有调用记录。

## 工作原理

### 请求拦截

`middleware/trace_interceptor.go` 在请求进入时提取 `token_id` 和 `session_id`：

```go
// 从 Header 提取 session_id
sessionID := c.GetHeader("x-claude-code-session-id")
if sessionID == "" {
    sessionID = "sess-" + uuid.New().String()
}

// 从认证信息提取 token_id
tokenID := c.GetInt("token_id")

// 保存到 context 供后续使用
c.Set("trace_session_id", sessionID)
c.Set("trace_token_id", tokenID)
```

### 响应重组

`relay/helper/stream_assembler.go` 负责将流式响应重组为完整对象：

```go
// 捕获所有 SSE 数据块
for scanner.Scan() {
    data := scanner.Text()
    if strings.HasPrefix(data, "data: ") {
        chunk := parseSSEChunk(data)
        assembler.AddChunk(chunk)
    }
}

// 转发完成后重组
fullResponse := assembler.Reassemble()
```

### Redis 队列写入

`common/trace_writer.go` 异步将轨迹记录推入 Redis 队列：

```go
func AsyncWriteTraceToRedis(record *TraceRecord) {
    go func() {
        data, _ := json.Marshal(record)
        common.RDB.RPush(ctx, "trace:queue", data)
    }()
}
```

### 上传器消费

`cmd/trace-uploader/main.go` 持续消费 Redis 队列：

```go
for {
    // 阻塞式读取队列
    result, err := rdb.BLPop(ctx, 5*time.Second, "trace:queue").Result()
    if err != nil {
        continue
    }

    var record TraceRecord
    json.Unmarshal([]byte(result[1]), &record)

    // 聚合到 session buffer
    aggregator.Add(record)

    // 检查是否需要上传
    if aggregator.ShouldUpload(record.SessionID) {
        uploader.Upload(record.TokenID, record.SessionID)
    }
}
```

## 性能考虑

### 内存开销

- **非流式请求**：额外内存开销约 **2x** response body size（原始 + 副本）
- **流式请求**：边转发边缓冲，额外内存开销约 **50%** response size

### Redis 写入

- 异步写入，不阻塞主请求流程
- 单次写入耗时 < 0.1ms（本地 Redis）
- 队列积压时自动背压（异步写入失败不影响主流程）

### OSS 上传

- 独立进程，不影响 new-api 主服务
- 按小时或会话结束触发，避免频繁小文件上传
- 失败自动重试，重试 3 次后记录错误日志

### 存储成本

假设每条记录平均 2KB，每天 100 万次调用：
- 日数据量：100 万 × 2KB = 2GB
- 月数据量：2GB × 30 = 60GB
- OSS 存储成本（中国香港）：60GB × ¥0.12/GB = ¥7.2/月

## 故障排查

### 问题：轨迹记录未保存

**检查步骤：**

1. 确认 `TRACE_ENABLED=true`
2. 检查 Redis 连接：`redis-cli ping`
3. 查看 new-api 日志是否有 Redis 写入错误
4. 检查 Redis 队列长度：`redis-cli LLEN trace:queue`

### 问题：上传器未消费队列

**检查步骤：**

1. 确认 trace-uploader 进程正在运行
2. 检查 OSS 配置是否正确（endpoint、credentials、bucket）
3. 查看 trace-uploader 日志是否有 OSS 上传错误
4. 手动测试 OSS 连接：使用 `ossutil` 工具验证

### 问题：Web 查询无结果

**检查步骤：**

1. 确认 token_id 和 session_id 输入正确
2. 检查 OSS bucket 中是否存在对应路径的文件
3. 查看浏览器 Network 面板是否有 API 错误
4. 检查后端日志是否有 OSS Range 请求失败

## 限制与注意事项

1. **依赖 Redis**：功能强依赖 Redis，Redis 不可用时轨迹记录会丢失
2. **流式内存**：流式请求的内存开销增加约 50%，高并发场景需注意
3. **OSS 成本**：大量调用会产生存储成本，建议设置 OSS 生命周期策略自动删除旧数据
4. **无加密**：轨迹记录中包含完整请求内容（可能包含敏感信息），建议使用 OSS 服务端加密
5. **不支持编辑**：轨迹记录为只读，不支持修改或删除单条记录（可删除整个文件）

## 后续优化方向

- [ ] 支持轨迹记录加密（客户端加密或 OSS 服务端加密）
- [ ] 支持按时间范围查询（不仅限于单个 session）
- [ ] 支持全文搜索（索引 request/response 内容）
- [ ] 支持导出为其他格式（CSV、Parquet）
- [ ] 支持更多对象存储后端（AWS S3、MinIO）
- [ ] 添加 Prometheus 指标监控（队列长度、上传延迟）

## 参考实现

本功能的设计参考了 Claude Code 的会话历史记录机制，以及用户提供的 mitmproxy 参考实现（`使用mitmproxy保存claude code轨迹/trajectory_writer_cc.py`）。

---

**版本**: v1.0.0  
**最后更新**: 2026-08-05  
**维护者**: QuantumNous Team
