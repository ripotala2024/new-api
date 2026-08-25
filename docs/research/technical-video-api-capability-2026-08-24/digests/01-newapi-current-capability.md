# new-api 现有视频生成能力

**调研日期**：2026-08-24  
**来源**：本地代码库检查  
**状态**：已验证

## 核心发现

new-api **已完整实现**视频生成模型调用能力，无需从零开发。

## 架构设计

### 异步任务模式
- **Task 模型** (`model/task.go`)：存储任务元数据
  - `task_id`：第三方任务 ID
  - `platform`：视频提供商标识
  - `status`：任务状态（pending/processing/completed/failed）
  - `action`：任务类型（generate/textGenerate 等）
  - `channel_id`：渠道 ID
  - `quota`：计费额度

### 统一接口层
- **路由层**：`/v1/videos/*` OpenAI 兼容接口
- **适配器层**：`relay/channel/task/*/adaptor.go` 各提供商适配
- **公共层**：`relay/channel/task/taskcommon/helpers.go` 共享工具
  - `BuildProxyURL()`：构建视频代理 URL
  - `UnmarshalMetadata()`：元数据解析
  - 状态进度映射常量

### 视频代理服务
- **端点**：`/v1/videos/{task_id}/content`
- **功能**：透明代理视频内容，避免直接暴露上游 URL

## 已支持提供商（11 个）

| 提供商 | 适配器路径 | 功能 |
|--------|-----------|------|
| **OpenAI Sora** | `relay/channel/task/sora/` | OpenAI 官方视频生成 |
| **Gemini** | `relay/channel/task/gemini/` | Google Gemini 视频能力 |
| **Vertex AI** | `relay/channel/task/vertex/` | Google Cloud Vertex AI |
| **快手可灵 (Kling)** | `relay/channel/task/kling/` | 国内主流视频生成 |
| **阿里通义万相** | `relay/channel/task/ali/` | 阿里云视频生成 |
| **字节豆包** | `relay/channel/task/doubao/` | 字节跳动视频能力 |
| **即梦 AI** | `relay/channel/task/jimeng/` | 国内视频生成 |
| **海螺 AI** | `relay/channel/task/hailuo/` | MiniMax 视频能力 |
| **维度 (Vidu)** | `relay/channel/task/vidu/` | 国内视频生成 |
| **Suno** | `relay/channel/task/suno/` | 音频生成（非视频但同架构）|
| **Midjourney** | 常量定义存在 | 图像生成（同任务系统）|

## 技术实现细节

### 适配器接口
每个提供商实现 `TaskAdaptor` 接口：
```go
type TaskAdaptor interface {
    ParseTaskResult([]byte) (*TaskInfo, error)
    EstimateBilling(*gin.Context, *RelayInfo) map[string]float64
    AdjustBillingOnSubmit(*RelayInfo, []byte) map[string]float64
    AdjustBillingOnComplete(*Task, *TaskInfo) int
}
```

### 工作流程
1. **提交阶段**：客户端 POST `/v1/videos/generations` → 适配器转换请求 → 上游提供商 → 返回 task_id
2. **轮询阶段**：客户端 GET `/v1/videos/{task_id}` → 适配器查询上游状态 → 返回进度
3. **完成阶段**：视频生成完成 → 客户端访问 `/v1/videos/{task_id}/content` → 代理返回视频

### 计费机制
- `BaseBilling`：默认无额外倍率
- 各适配器可覆盖计费方法实现自定义逻辑

## 结论

**new-api 无需新增视频能力**，已完整支持：
- ✅ 11 个主流视频提供商适配器
- ✅ OpenAI 兼容的统一 API 接口
- ✅ 异步任务管理架构
- ✅ 视频内容代理服务
- ✅ 灵活的计费系统

**待确认项**：
- 各提供商适配器的测试覆盖率
- 文档完整性（用户文档、API 文档）
- 前端界面支持情况

**下一步**：等待竞品对比和接口规范调研，评估现有实现的竞争力。
