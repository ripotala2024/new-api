# 开源视频生成系统调研报告

**访问日期**: 2026-08-24  
**调研目标**: 查找可复用的开源视频生成 API 网关/代理方案

---

## 执行摘要

本次调研重点关注视频生成 API 网关/代理类项目，发现 **mediagateway** 是最接近需求的开源方案，提供完整的多提供商统一接口架构。主流技术栈为 Python (FastAPI) 或 Node.js，采用异步任务 + 轮询/webhook 模式处理长时视频生成任务。

### 核心发现

1. **mediagateway** 是最接近需求的项目：完整的视频生成 API 网关架构
2. **pixelrelay** 的 webhook 原生支持和故障转移机制值得借鉴
3. 大多数项目都采用异步任务 + 轮询/webhook 的模式处理长时任务
4. 主流提供商：Sora, Runway, Kling, Luma, Pika
5. 技术栈多为 Python (FastAPI) 或 Node.js
6. MIT License 是主流选择

---

## 推荐项目详情

### 🥇 排名 #1: mediagateway (MediaRouter)

**GitHub**: https://github.com/samagra14/mediagateway  
**Stars**: 11  
**License**: MIT  
**技术栈**: Python (FastAPI), React, Docker, PostgreSQL  
**可复用性**: ⭐⭐⭐⭐⭐ 高

#### 支持的提供商

| 提供商 | 模型 | 图生视频 | 音频 | API 状态 | 定价 |
|--------|------|----------|------|----------|------|
| **OpenAI Sora** | Sora 2, Sora 1 | ✅ | ✅ | ✅ Public | $0.10/sec |
| **Runway** | Gen-3, Gen-4 | ✅ | ❌ | ✅ Public | 按用量 |
| **Kling AI** | v1.5, v1.0 | ✅ | ❌ | ✅ Public | 按积分 |
| Pika Labs | Coming soon | ✅ | - | 🚧 规划中 | - |
| Luma Dream Machine | Coming soon | ✅ | - | 🚧 规划中 | - |

#### 核心特性

- ✅ 统一的视频生成 API 接口
- ✅ 多提供商支持（3个已可用）
- ✅ 异步任务处理机制
- ✅ 状态轮询和检查
- ✅ Web UI 前端界面
- ✅ Docker 容器化部署
- ✅ 完整的 API 文档 (/docs)
- ✅ Provider 抽象接口设计

#### 异步机制

异步任务 + 状态轮询，支持 webhook 回调（从代码结构推断）

#### 优点

- ✓ 架构清晰，FastAPI + React 技术栈成熟
- ✓ 已支持主流提供商（Sora, Runway, Kling）
- ✓ MIT 许可证，商业友好
- ✓ 提供 Web UI 和 API 双模式
- ✓ Docker 部署简单

#### 缺点

- ✗ Star 数较少（11），社区活跃度待观察
- ✗ 部分提供商还在规划中
- ✗ 文档完整性需要进一步验证

#### 适用场景

适合作为 new-api 的视频生成模块参考架构

---

### 🥈 排名 #2: pixelrelay

**GitHub**: https://github.com/SamurAIGPT/pixelrelay  
**Stars**: 待确认  
**License**: 待确认  
**技术栈**: 待确认（推测 Node.js/Python）  
**可复用性**: ⭐⭐⭐⭐ 高

#### 支持的提供商

- Fal
- Replicate
- 更多提供商

#### 核心特性

- ✅ 开源自托管
- ✅ 统一的生成媒体 API
- ✅ **Webhook 原生支持**
- ✅ **自动提供商故障转移**
- ✅ 持久化任务管理
- ✅ BYOK (Bring Your Own Keys)

#### 异步机制

Webhook 原生，支持异步回调

#### 优点

- ✓ 原生 webhook 支持
- ✓ 自动故障转移机制
- ✓ BYOK 模式灵活
- ✓ 适合生产环境

#### 缺点

- ✗ 信息不完整，需要深入代码调研
- ✗ 社区规模待确认

#### 适用场景

Webhook 和故障转移机制可借鉴

---

### 🥉 排名 #3: mcp-video-gen

**GitHub**: https://github.com/kevinten-ai/mcp-video-gen  
**Stars**: 待确认  
**License**: MIT  
**技术栈**: Python, MCP (Model Context Protocol)  
**可复用性**: ⭐⭐⭐ 中

#### 支持的提供商

- CogVideoX (免费无限)
- Alibaba Wan
- Kling AI
- SiliconFlow
- Vidu
- MiniMax Hailuo

#### 核心特性

- ✅ MCP 服务器架构
- ✅ 6+ 提供商支持
- ✅ 统一接口
- ✅ 免费提供商选项（CogVideoX）

#### 异步机制

基于 MCP 协议

#### 优点

- ✓ 支持 6 个提供商
- ✓ 提供免费选项（CogVideoX）
- ✓ MCP 协议标准化

#### 缺点

- ✗ 依赖 MCP 协议，不是标准 REST API
- ✗ 与 new-api 的 HTTP API 架构不匹配

#### 适用场景

提供商列表可参考，但架构不适合直接复用

---

## 架构模式总结

### 1. Provider 抽象层

**说明**: 定义统一的 VideoProvider 接口，各提供商实现该接口  
**示例**: mediagateway 的 `providers/` 目录结构

```python
# 伪代码示例
class VideoProvider(ABC):
    @property
    def name(self) -> str: pass
    
    @property
    def models(self) -> list[str]: pass
    
    async def validate_key(self) -> bool: pass
    
    async def generate_video(self, request: VideoRequest) -> VideoResponse: pass
    
    async def check_status(self, job_id: str) -> VideoResponse: pass
```

### 2. 异步任务处理

**说明**: 接收请求后返回 job_id，客户端轮询或接收 webhook  
**实现方式**:
- 状态轮询 (polling)
- Webhook 回调

```
Client → POST /v1/video/generate → Server
       ← 202 Accepted {job_id: "xxx"}

Client → GET /v1/video/generations/xxx → Server
       ← 200 OK {status: "processing|completed|failed", ...}
```

### 3. 统一请求/响应格式

**说明**: 屏蔽各提供商的差异，提供统一的 API 格式  
**收益**: 降低客户端集成成本

### 4. 故障转移

**说明**: 主提供商失败时自动切换到备用提供商  
**示例**: pixelrelay 的核心特性

---

## 其他调研项目

| 项目 | GitHub | 类型 | 可复用性 |
|------|--------|------|----------|
| **Open-Generative-AI** | https://github.com/Anil-matcha/Open-Generative-AI | 桌面应用 | ⭐ 低 - Electron 桌面应用 |
| **Open-AI-UGC** | https://github.com/Anil-matcha/Open-AI-UGC | UGC 视频广告生成 | ⭐ 低 - 专注特定场景 |
| **OpenMontage** | https://github.com/calesthio/OpenMontage | 代理视频制作系统 | ⭐ 低 - 过于复杂 |
| **SkyReels-V2** | https://github.com/SkyworkAI/SkyReels-V2 | 视频生成模型 | ⭐ 低 - 模型本身 |
| **llmgateway** | https://github.com/theopenco/llmgateway | LLM API 网关 | ⭐⭐ 中 - 架构可参考 |
| **Text-To-Video-API** | https://github.com/SamurAIGPT/Text-To-Video-API | API 文档项目 | ⭐ 低 - 仅文档 |
| **ai-video-generator** | https://github.com/Endergr/ai-video-generator | 全栈应用 | ⭐ 低 - 面向用户 |

---

## 实施建议

### 架构设计

1. ✅ **优先参考 mediagateway 的架构设计和代码实现**
2. ✅ 考虑实现 pixelrelay 的 webhook 原生支持和故障转移
3. ✅ 采用 Provider 抽象接口设计，便于扩展
4. ✅ 实现异步任务处理：job_id + 状态轮询 + webhook 回调

### 提供商选择

5. ✅ 支持主流提供商：Sora, Runway, Kling 作为第一批
6. ⚠️ 考虑添加提供商健康检查和自动切换机制

### 错误处理

7. ✅ 提供统一的错误处理和重试逻辑

---

## 下一步行动

### 阶段 1: 深度调研（1-2 天）

1. 📖 深入阅读 mediagateway 源码，理解其 Provider 接口设计
2. 📖 研究 Sora/Runway/Kling 的官方 API 文档

### 阶段 2: 架构设计（2-3 天）

3. 📐 设计 new-api 的视频生成模块架构（参考 `relay/channel/` 结构）
4. 📐 确定异步任务存储方案（数据库表设计）

### 阶段 3: POC 实现（3-5 天）

5. 🔨 实现第一个提供商的 POC（建议选择 Runway 或 Kling，API 相对简单）

---

## 参考资源

### Awesome Lists

- https://github.com/backblaze-labs/awesome-video-generation
- https://github.com/jianzhnie/awesome-text-to-video
- https://github.com/howardpen9/awesome-ai-api-proxy

### API 文档

- Runway API: https://docs.runwayml.com/
- Kling AI API: https://www.klingai.com/docs
- OpenAI Sora API: https://platform.openai.com/docs/api-reference/video

---

**报告生成**: 2026-08-24  
**调研工具**: WebFetch, ctx_search, ctx_fetch_and_index  
**访问的仓库数量**: 13  
**推荐项目数量**: 3 (高可复用性: 2, 中等可复用性: 1)
