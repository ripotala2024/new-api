# new-api 代码库视频能力扫描

**来源**：本地代码库扫描  
**扫描时间**：2026-08-24  
**方法**：codebase-memory 图谱检索 + 文件系统扫描

## 核心发现

### 1. 已有完整视频生成能力

new-api **已经实现了视频生成模型的接入能力**，不是从零开始。

### 2. 支持的视频提供商

代码库中已存在以下视频提供商适配器（`relay/channel/task/` 目录）：

- **sora** — OpenAI Sora
- **kling** — 快手可灵
- **hailuo** — 海螺视频
- **gemini** — Google Gemini（Veo）
- **vertex** — Google Vertex AI
- **doubao** — 字节豆包
- **jimeng** — 即梦
- **vidu** — Vidu
- **ali** — 阿里通义千问视频
- **suno** — Suno（音频，也在 task 目录下）

### 3. API 路由设计

`router/video-router.go` 定义了完整的视频 API 路由：

#### OpenAI 兼容接口
```go
POST /v1/video/generations        // 创建视频任务
GET  /v1/video/generations/:task_id  // 查询任务状态
POST /videos/:video_id/remix       // 视频 remix
POST /v1/videos                    // OpenAI 官方接口
GET  /v1/videos/:task_id           // OpenAI 官方接口
```

#### Kling 专有接口
```go
POST /kling/v1/videos/text2video
POST /kling/v1/videos/image2video
GET  /kling/v1/videos/text2video/:task_id
GET  /kling/v1/videos/image2video/:task_id
```

#### 即梦官方接口
```go
POST /jimeng/  // 映射到官方 CVSync2AsyncSubmitTask/GetResult
```

#### 视频代理
```go
GET /v1/videos/:task_id/content   // 视频内容代理（支持 token 或 session 鉴权）
```

### 4. 数据模型

`dto/openai_video.go` 定义了标准视频响应结构：

```go
type OpenAIVideo struct {
    ID                 string
    TaskID             string  // 兼容旧接口
    Object             string  // "video"
    Model              string
    Status             string  // queued/in_progress/completed/failed
    Progress           int
    CreatedAt          int64
    CompletedAt        int64
    ExpiresAt          int64
    Seconds            string
    Size               string
    RemixedFromVideoID string
    Error              *OpenAIVideoError
    Metadata           map[string]any
}
```

状态常量：
- `VideoStatusQueued`
- `VideoStatusInProgress`
- `VideoStatusCompleted`
- `VideoStatusFailed`

### 5. 异步任务轮询

`service/task_polling.go` 和 `controller/task_video.go` 实现了视频任务的异步轮询机制：

- `UpdateVideoTasks()` — 批量更新视频任务状态
- `updateVideoSingleTask()` — 单个任务状态查询
- `redactVideoResponseBody()` — 响应体脱敏处理

### 6. 视频代理与存储

`controller/video_proxy.go` 和 `controller/video_proxy_gemini.go` 实现了视频内容代理：

- 支持从上游提供商拉取视频内容并代理给客户端
- 支持 Gemini/Vertex 特有的视频 URL 提取逻辑
- 支持 Base64 数据 URL 构建

### 7. 中间件适配器

- `middleware/kling_adapter.go` — Kling 官方接口到统一格式的转换
- `middleware/jimeng_adapter.go` — 即梦官方接口适配

### 8. 架构模式

视频能力遵循 new-api 的标准分层架构：

```
Router (video-router.go)
  ↓
Middleware (kling_adapter, jimeng_adapter, TokenAuth, Distribute)
  ↓
Controller (task_video.go, video_proxy.go)
  ↓
Service (task_polling.go)
  ↓
Relay Channel Adapters (relay/channel/task/*/)
  ↓
Model (task.go — 数据库持久化)
```

## 架构评估

### 优势

1. **已有完整基础设施**：异步任务、轮询、状态管理、代理转发全部就绪
2. **多提供商支持**：至少 9 个视频提供商已接入，证明架构可扩展
3. **OpenAI 兼容**：统一 API 格式，客户端无需感知底层提供商
4. **数据库兼容性**：继承 new-api 的三数据库支持（SQLite/MySQL/PostgreSQL）

### 待确认点

1. **文档缺失**：README 未提及视频能力，用户可能不知道
2. **前端支持**：需确认 dashboard 是否有视频模型配置界面
3. **计费规则**：视频计费可能与文本模型不同（按秒、按帧、按分辨率）
4. **测试覆盖**：需检查是否有视频相关的集成测试

## 结论

**new-api 已经具备完整的视频生成能力，无需从零开发。** 需要的是：
1. 确认现有提供商是否覆盖销售商机需求
2. 补充文档和前端配置界面
3. 验证计费准确性
4. 可能需要添加新的视频提供商（如 Runway、Pika、Luma 等）
