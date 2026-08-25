# 视频生成模型 API 接口规范调研报告

**访问日期**: 2026-08-24  
**调研目标**: 收集主流视频生成模型提供商的 API 接口规范和实现细节

---

## 1. OpenAI Sora

### 基本信息
- **提供商**: OpenAI
- **API 端点**: `POST https://api.openai.com/v1/videos`
- **异步模式**: 是
- **轮询端点**: `GET https://api.openai.com/v1/videos/{video_id}`

### 认证方式
```http
Authorization: Bearer $OPENAI_API_KEY
```

### 请求参数
```json
{
  "model": "sora-2 | sora-2-pro",
  "prompt": "视频描述文本",
  "size": "1920x1080 | 1080x1920 | 720x480",
  "duration": "最长 20 秒"
}
```

### 响应格式
- 异步任务，状态流转: `queued` → `in_progress` → `completed` | `failed`
- 完成后通过 `video.outputs[].url` 获取视频 URL

### 核心能力
- Text-to-video（文本生成视频）
- Image-to-video（图像生成视频）
- Video editing（视频编辑，通过 `/v1/videos/edits` 端点）

### 文档链接
https://developers.openai.com/api/docs/guides/video-generation

### 实现要点
- 轮询间隔建议 10-20 秒
- 支持 `sora-2-pro` 提供更高分辨率输出（1920x1080）
- 长视频和高分辨率任务延迟更高，需考虑用户体验

---

## 2. Runway Gen-3

### 基本信息
- **提供商**: Runway
- **API 端点**: `POST https://api.dev.runwayml.com/v1/tasks`
- **异步模式**: 是
- **轮询端点**: `GET https://api.dev.runwayml.com/v1/tasks/{id}`

### 认证方式
```http
X-Runway-Version: 2024-11-06  (必需)
Authorization: Bearer $RUNWAY_API_KEY
```

### 请求参数
```json
{
  "model": "gen3a_turbo | gen3a",
  "prompt": "视频描述文本",
  "ratio": "16:9 | 9:16 | 1:1",
  "duration": "5s | 10s"
}
```
**注意**: 请求体是根据 `model` 字段变化的判别联合（discriminated union），不同模型支持的 `ratio`、`duration` 和可选字段不同。

### 响应格式
- 返回 `task_id`，轮询状态直到 `SUCCEEDED` | `FAILED`
- 完成后通过 `task.output.url` 获取视频 URL

### 核心能力
- Text-to-video
- Image-to-video
- Video-to-video
- 支持 Seedance 2.5 模型（1080p，最长 30 秒）

### 文档链接
https://docs.dev.runwayml.com/

### 实现要点
- **每个请求必须包含 `X-Runway-Version` header**，否则请求会被拒绝
- 请求体结构根据 `model` 动态变化，需先查询模型支持的参数

---

## 3. Pika (via Pika Dev Platform)

### 基本信息
- **提供商**: Pika Labs
- **API 端点**: `POST https://api.dev.pika.art/v1/media`
- **异步模式**: 是
- **轮询端点**: `GET https://api.dev.pika.art/v1/jobs/{job_id}`

### 认证方式
```http
X-API-Key: $PIKA_API_KEY
# 或
Authorization: Bearer $PIKA_API_KEY
```

### 请求参数
```json
{
  "operation": "具体操作名（需查询 catalog）",
  "model": "bytedance/seedance-2.5 | bytedance/seedance-2.0 | pika/pika-1.6",
  "prompt": "视频描述文本",
  "inputs": "根据操作类型（text/image/reference-to-video）提供"
}
```

### 响应格式
- 返回 job envelope，轮询 `status` 直到 `completed` | `failed`
- 完成后通过 `job.output.media_url` 获取视频 URL

### 核心能力
- Text-to-video
- Image-to-video
- Reference-to-video
- Audio generation
- Music generation
- Video upscaling

### 文档链接
https://dev.pika.art/

### 实现要点
- **动态 catalog 系统**：必须先调用 catalog 接口查询当前可用操作和模型
- 统一 API 聚合多个模型（Seedance 2.5/2.0/1.6、Pika 等）
- 403 错误可能是余额不足或 API key 失效，需调用 `/billing/balance` 区分
- 不要从模型名推断端点路径或请求字段

---

## 4. Luma Dream Machine (Luma Agents API)

### 基本信息
- **提供商**: Luma AI
- **API 端点**: `POST https://api.agents.lumalabs.ai/v1/generations`
- **异步模式**: 是
- **轮询端点**: `GET https://api.agents.lumalabs.ai/v1/generations/{id}`

### 认证方式
```http
Authorization: Bearer $LUMA_API_KEY
```

### 请求参数
```json
{
  "prompt": "视频描述文本",
  "model": "dream-machine-v2 | dream-machine-v2-pro",
  "aspect_ratio": "16:9 | 9:16 | 1:1",
  "loop": true  // 是否循环视频
}
```

### 响应格式
- 返回 `generation id`，轮询 `state` 直到 `completed` | `failed`
- 完成后通过 `generation.assets.video` 获取视频 URL

### 核心能力
- Text-to-video
- Image-to-video
- Text-to-image
- Image-to-image

### 文档链接
https://docs.agents.lumalabs.ai/

### 实现要点
- 新 API 平台：https://platform.lumalabs.ai/
- 提供官方 Python 和 JavaScript SDK
- 同时支持图像和视频生成

---

## 5. 快手 Kling (Kuaishou Kling)

### 基本信息
- **提供商**: 快手（Kuaishou）
- **API 端点**: `POST https://api.klingai.com/v1/videos/text2video`（推测）
- **异步模式**: 是
- **轮询端点**: `GET https://api.klingai.com/v1/videos/status/{task_id}`（推测）

### 认证方式
```http
Authorization: Bearer $KLING_API_KEY
# 或通过火山引擎 TokenHub / 腾讯云大模型服务平台
```

### 请求参数
```json
{
  "model": "kling-v1 | kling-v1-5",
  "prompt": "文本描述",
  "duration": 5,  // 5 或 10 秒
  "aspect_ratio": "16:9 | 9:16 | 1:1"
}
```

### 响应格式
- 返回 `task_id`，轮询状态 `processing` → `success` | `failed`
- 完成后通过 `task.video_url` 获取视频 URL（待确认）

### 核心能力
- Text-to-video
- Image-to-video

### 文档链接
- 官方文档未完全公开
- 第三方文档：https://github.com/199-mcp/mcp-kling
- 腾讯云文档：https://cloud.tencent.com/document/product/1823/135742

### 实现要点
- **官方 API 未完全公开**，主要通过以下渠道接入：
  - 火山引擎 TokenHub（字节跳动旗下）
  - 腾讯云大模型服务平台
  - 第三方 API 聚合平台
- 可能需要企业认证或申请白名单

---

## 6. 阿里云视频生成 (Aliyun Video Generation)

### 基本信息
- **提供商**: 阿里云视觉智能开放平台
- **API 端点**: `POST videoenhan.cn-shanghai.aliyuncs.com`（通过 SDK 调用）
- **异步模式**: 否（同步返回）

### 认证方式
```python
# 通过 SDK 配置
config = Config(
  access_key_id=os.getenv('ALIBABA_CLOUD_ACCESS_KEY_ID'),
  access_key_secret=os.getenv('ALIBABA_CLOUD_ACCESS_KEY_SECRET'),
  endpoint='videoenhan.cn-shanghai.aliyuncs.com',
  region_id='cn-shanghai'
)
```

### 请求参数
```json
{
  "scene": "costume | food | travel",  // 场景类型
  "style": "fast | quality",           // 生成速度
  "duration": 10,                      // 视频时长（秒）
  "width": 640,
  "height": 640,
  "transitionStyle": "brush | fade",   // 转场效果
  "fileList": [                        // 多个视频/图片文件
    {"type": "video", "fileUrl": "本地路径或 URL"}
  ]
}
```

### 响应格式
- **同步返回**，`response.body.data.videoUrl` 包含 OSS 视频 URL

### 核心能力
- 多视频拼接合成
- 转场效果（画笔、淡入淡出等）
- 智能特效、拼图效果

### 文档链接
https://help.aliyun.com/zh/viapi/use-cases/general-video-generated-1

### 实现要点
- **非 text-to-video**，主要用于多视频拼接和转场效果
- 需要上传文件或提供可访问的 URL
- 同步 API，无需轮询
- 支持本地文件流、OSS URL、任意可访问 URL

---

## 7. 字节跳动豆包视频 (Doubao Seedance)

### 基本信息
- **提供商**: 字节跳动（ByteDance）
- **API 端点**: 
  - 官方：通过火山引擎 API（端点未公开）
  - 第三方：`POST https://api.agicto.com/v1/videos/create/doubao`
- **异步模式**: 是
- **轮询端点**: 需查询任务状态（具体端点待官方文档）

### 认证方式
```http
# 第三方平台
Authorization: Bearer $API_KEY

# 官方火山引擎
# 使用火山引擎 AK/SK 签名机制
```

### 请求参数
```json
{
  "model": "Doubao-Seedance-1.5 | Doubao-Seedance-1.0-pro | doubao-seedance-1-0-pro-fast",
  "content": [  // 多模态内容数组
    {"type": "text", "text": "文本描述"},
    {"type": "image", "image": "图片 URL"}
  ],
  "resolution": "720p | 1080p",
  "aspect_ratio": "16:9 | 9:16 | 1:1",
  "duration": "5s | 10s"
}
```

### 响应格式
- 异步任务，返回 `task_id` 后轮询状态
- 完成后获取视频 URL

### 核心能力
- Text-to-video
- Image-to-video
- Reference-to-video（参考视频风格生成）

### 文档链接
- 官方：https://www.volcengine.com/docs/82379/1520757
- 第三方：https://github.com/AceDataCloud/SeedanceAPI

### 实现要点
- **官方 API 通过火山引擎提供**，需要企业认证
- 可通过第三方平台接入：
  - Pika Dev Platform（支持 bytedance/seedance-2.5）
  - AGICTO API
  - EvoLink AI
- Seedance 1.5 是当前最新版本
- 支持多模态输入（文本 + 图像混合）

---

## 共同特征总结

### 1. 异步任务模式占主导
**6/7 提供商**采用"提交任务 → 轮询状态 → 获取结果"的异步模式：
```
POST /videos        → 返回 task_id
GET /videos/{id}    → 轮询状态 (queued/processing/completed/failed)
完成后获取 video_url
```

**唯一例外**：阿里云视频生成为同步 API，但其定位是视频拼接而非 text-to-video。

### 2. 认证方式统一
主流使用 **Bearer Token** 或 **API Key Header**：
```http
Authorization: Bearer $API_KEY
# 或
X-API-Key: $API_KEY
```

特例：
- Runway 需额外 `X-Runway-Version` header
- 阿里云使用 AccessKey ID/Secret（SDK 配置）

### 3. 核心参数标配
所有 text-to-video API 均包含：
- `prompt`：文本描述
- `model`：模型选择
- `duration`：视频时长（5-20 秒）
- `resolution` / `aspect_ratio`：分辨率或宽高比

### 4. 能力覆盖
- **Text-to-video**：7/7 全部支持
- **Image-to-video**：6/7 支持（阿里云除外）
- **Video editing**：仅 OpenAI Sora 明确支持

### 5. 轮询最佳实践
- **建议间隔**：10-20 秒
- **避免过于频繁**：可能触发 429 速率限制
- **状态监控**：展示进度百分比（如可用）

### 6. 国内厂商接入特点
- **快手 Kling** 和 **豆包 Seedance** 官方 API 未完全公开
- 主要通过以下渠道接入：
  - 火山引擎 TokenHub（字节跳动旗下）
  - 腾讯云大模型服务平台
  - 第三方 API 聚合平台（Pika Dev、AGICTO、EvoLink AI 等）

### 7. 特殊情况说明
- **阿里云视频生成**：同步 API，主要用于多视频拼接和转场效果，非传统的 text-to-video 生成
- **Pika Dev Platform**：作为聚合平台，统一接入多个模型（包括 Seedance 系列、Pika 自家模型）

---

## 实现建议

### 1. 统一异步任务抽象
建议在 new-api 中实现统一的异步任务管理层：
```go
type VideoTask interface {
    Submit(req VideoRequest) (taskID string, err error)
    Poll(taskID string) (status TaskStatus, err error)
    GetResult(taskID string) (videoURL string, err error)
}
```

### 2. 轮询策略
- 初始间隔：10 秒
- 指数退避：最大间隔 60 秒
- 超时机制：根据视频长度动态设置（建议 duration * 30 秒）

### 3. 错误处理
重点关注：
- 429 速率限制：尊重 `Retry-After` header
- 403 授权失败：区分余额不足 vs. key 失效
- 504 上游超时：实现重试机制

### 4. 成本优化
- 优先使用 turbo/fast 模型进行快速迭代
- 仅最终输出使用 pro 模型
- 缓存已生成的视频结果

### 5. 国内厂商接入
- 考虑通过火山引擎 TokenHub 或腾讯云统一接入 Kling 和 Seedance
- 或使用 Pika Dev Platform 作为聚合层（需评估成本）

---

## 调研结论

1. **异步任务模式是行业标准**，需要实现完善的任务队列和轮询机制
2. **OpenAI Sora 和 Runway Gen-3 文档最完善**，适合优先接入
3. **Pika Dev Platform 提供聚合能力**，可一次接入多个模型（包括 Seedance）
4. **国内厂商（Kling/Doubao）接入门槛较高**，建议通过第三方平台或企业渠道
5. **阿里云视频生成定位不同**，不适合作为 text-to-video 主力

建议优先级：**OpenAI Sora > Runway Gen-3 > Luma > Pika Dev (聚合) > 国内厂商**
