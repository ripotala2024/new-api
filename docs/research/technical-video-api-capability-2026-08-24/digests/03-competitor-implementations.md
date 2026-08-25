# 同类 AI API 中转平台视频生成接口调研报告

**调研日期**: 2026-08-24  
**调研目标**: 查找同类 AI API 中转平台的视频生成接口实现方案

---

## 一、平台详细调研

### 1. One-API

- **仓库**: https://github.com/songquanpeng/one-api
- **视频支持状态**: 🚧 部分支持（PR 进行中）
- **当前状态**: PR #2443 提出 OpenAI 兼容的视频 API 支持
- **支持提供商**: 
  - SiftQ（通过 PR #2443 提议）
- **实现方式**: 
  - 提议实现完整的 `/v1/videos` 端点系列
  - 采用 OpenAI 兼容格式
  - 端点设计：
    - `POST /v1/videos` - 创建视频生成任务
    - `GET /v1/videos/{video_id}` - 查询任务状态
    - `GET /v1/videos` - 列出用户任务
    - `GET /v1/videos/{video_id}/content` - 下载完成的视频
    - `DELETE /v1/videos/{video_id}` - 取消/删除任务
- **异步机制**: 异步任务模式，支持任务状态查询和轮询
- **时间线**: 
  - 2026年5月 - PR #2401 视频任务骨架实现（已关闭）
  - 2026年8月12日 - PR #2443 提出（仍在审查中）
- **备注**: 上游 one-api 正在积极探索视频 API 支持，但尚未合并

---

### 2. new-api (QuantumNous) ⭐

- **仓库**: https://github.com/QuantumNous/new-api
- **视频支持状态**: ✅ 已支持多个视频提供商
- **当前状态**: 活跃开发中，多个视频模型已合并或待合并
- **支持提供商**:
  - **Seedance 2.5 / 2.0 mini**（字节豆包，PR #6916）
  - **MiniMax H3 视频生成 V2**（海螺，PR #6867）
  - **HappyHorse Ali**（阿里视频任务，PR #6935 已关闭）
- **实现方式**: 
  - 通过 `relay/channel/task` 适配器模式实现各提供商
  - 支持异步任务轮询机制
  - 任务适配器统一接口
- **核心特性**:
  - ✅ 支持 1080p 定价分档（Seedance 2.5）
  - ✅ 视频输入定价支持
  - ✅ 可选输出格式配置
  - ✅ 任务状态规范化
  - ✅ 用户级任务所有权
- **异步机制**: 
  - 提交任务 → 后台处理 → 轮询状态 → 获取结果
  - 任务适配器模式，统一管理各提供商的异步流程
- **时间线**: 2026年8月持续活跃（#6916、#6867 等多个 PR）
- **备注**: 
  - **这是调研中唯一生产级支持视频的通用 API 中转平台**
  - 已有成熟的视频任务基础设施
  - 通过 channel adapter 可快速扩展新提供商

---

### 3. One-Hub (MartialBE fork)

- **仓库**: https://github.com/MartialBE/one-hub
- **视频支持状态**: ❌ 未发现明确支持
- **当前状态**: Issue 搜索未发现视频相关讨论
- **支持提供商**: 无
- **时间线**: 截至 2026年8月 无视频功能证据
- **备注**: 
  - Fork 自 one-api
  - 重点在函数调用和统计页面改进
  - 未跟进上游的视频 API 探索

---

### 4. MediaGateway (独立项目) ⭐

- **仓库**: https://github.com/samagra14/mediagateway
- **视频支持状态**: ✅ 已支持（专用视频网关）
- **当前状态**: 生产就绪
- **支持提供商**:
  - ✅ **OpenAI Sora** (Sora 2, Sora 1)
  - ✅ **Runway** (Gen-3, Gen-4)
  - ✅ **Kling AI** (v1.5, v1.0)
  - 🚧 **Pika Labs** (计划中)
  - 🚧 **Luma Dream Machine** (计划中)
- **实现方式**: 
  - FastAPI 后端 + React 前端
  - 统一的 OpenAI 兼容接口
- **架构设计**:
  ```
  mediarouter/
  ├── backend/
  │   ├── src/
  │   │   ├── api/            # API 路由和 Schema
  │   │   ├── providers/      # 提供商适配器
  │   │   ├── services/       # 业务逻辑
  │   │   ├── models/         # 数据库模型
  │   │   └── db/             # 数据库设置
  ├── frontend/               # React 前端
  └── storage/               # 视频存储
  ```
- **核心特性**:
  - ✅ BYOK（自带密钥）模式
  - ✅ 加密 API 密钥存储
  - ✅ 使用追踪（成本、生成时间、成功率）
  - ✅ 视频库管理
  - ✅ Docker Compose 一键部署
  - ✅ 统一的 `VideoProvider` 接口
- **异步机制**: 
  - `VideoProvider` 接口定义：
    - `generate_video()` - 提交任务
    - `check_status()` - 检查状态
- **时间线**: 2026年已完成 Sora 2、Runway、Kling 集成
- **备注**: 
  - **专用视频生成网关，定位不同于通用 API 中转平台**
  - 架构清晰，适配器模式设计优秀
  - 可作为视频功能的架构参考

---

### 5. ChatGPT-Next-Web

- **仓库**: https://github.com/ChatGPTNextWeb/ChatGPT-Next-Web
- **视频支持状态**: ❌ 无
- **当前状态**: 主要是聊天 UI，非 API 中转平台
- **时间线**: 截至 2026年8月 无视频功能证据
- **备注**: 前端聊天应用，不是 API 网关

---

### 6. API2D (商业服务)

- **类型**: 商业服务（无开源代码）
- **视频支持状态**: ❓ 未确认
- **当前状态**: 官网搜索未发现视频 API 文档
- **实现方式**: 商业 API 服务，实现细节不公开
- **备注**: 需要查看官方文档或联系服务商确认

---

### 7. OhMyGPT (商业服务)

- **类型**: 商业服务（无开源代码）
- **视频支持状态**: ❓ 未确认
- **当前状态**: 官网声称支持 100+ 模型，但未明确列出视频模型
- **实现方式**: 商业 API 服务，实现细节不公开
- **备注**: 企业级 AI 基础设施，可能支持但未在公开文档中明确

---

## 二、总结

### 平台支持情况分类

**✅ 开源且已支持视频:**
- **new-api (QuantumNous)** - 生产级支持，已集成多个视频提供商
- **MediaGateway** - 专用视频网关（非通用 API 中转平台）

**🚧 开源但计划中:**
- **One-API** - PR #2443 提议中，尚未合并

**❌ 未支持视频:**
- One-Hub
- ChatGPT-Next-Web

**❓ 商业服务未确认:**
- API2D
- OhMyGPT

---

## 三、实现模式总结

### 1. 统一端点设计
- 采用 OpenAI 兼容的 `/v1/videos/*` 端点系列
- 标准化的请求/响应格式
- 与现有 API 体系（/v1/chat/completions、/v1/images/generations）保持一致

### 2. 异步任务模式
**核心流程**:
```
1. 提交任务 (POST /v1/videos)
2. 后台处理（提供商异步生成）
3. 轮询状态 (GET /v1/videos/{id})
4. 获取结果（下载 URL 或内容）
```

**设计要点**:
- 任务持久化（数据库存储任务状态）
- 状态规范化（pending/processing/completed/failed）
- 用户级任务查询和管理
- 超时和错误处理机制

### 3. 适配器模式
**目录结构**:
- `providers/` 或 `relay/channel/task/` 
- 每个提供商一个独立适配器
- 统一的接口定义（如 `VideoProvider`）

**适配器职责**:
- 请求格式转换（统一格式 → 提供商格式）
- 响应格式转换（提供商格式 → 统一格式）
- 异步任务提交和状态查询
- 错误处理和重试逻辑

### 4. 任务管理
- 数据库持久化任务状态
- 支持用户级查询和管理
- 任务列表、详情、删除接口
- 任务所有权验证

### 5. 定价策略
- 按时长计费（秒级单位）
- 按分辨率分档（720p / 1080p / 4K）
- 视频输入额外计费
- 支持动态定价配置

---

## 四、关键发现

### 🔍 核心发现

1. **new-api (QuantumNous) 是调研中唯一生产级支持视频的通用 API 中转平台**
   - 已集成 Seedance、MiniMax H3 等多个视频提供商
   - 采用成熟的 `relay/channel/task` 适配器架构
   - 支持异步任务轮询和定价分档
   - **这是我们自己的项目，说明我们已经具备视频 API 基础能力**

2. **One-API 正在通过 PR #2443 添加 OpenAI 兼容视频 API 支持**
   - 提出了完整的 `/v1/videos/*` 端点设计
   - 尚未合并，仍在审查阶段
   - 可作为端点设计参考

3. **MediaGateway 是专用视频生成网关（非通用 API 中转）**
   - 支持 Sora、Runway、Kling 三大主流提供商
   - 采用 BYOK 模式和统一 OpenAI 兼容接口
   - 架构清晰，但定位不同于通用 API 网关
   - 可作为架构设计参考

4. **其他平台目前无视频支持**
   - One-Hub、ChatGPT-Next-Web 均未发现视频功能

5. **商业平台实现细节不透明**
   - API2D、OhMyGPT 需联系服务商确认

---

## 五、推荐实现方案

### 架构参考
- **适配器模式**: 参考 new-api 现有的 `relay/channel/task` 架构
- **端点设计**: 参考 One-API PR #2443 的完整端点设计
- **异步机制**: 参考 MediaGateway 的 `VideoProvider` 接口设计

### 实现路径建议

#### 方案 A: 基于现有 task 架构扩展（推荐）
**优势**:
- 复用现有的 `relay/channel/task` 基础设施
- 与现有视频提供商（Seedance、MiniMax）保持一致
- 开发成本低，风险可控

**核心工作**:
1. 添加统一的 `/v1/videos/*` 路由层
2. 实现任务状态映射和格式转换
3. 完善任务管理接口（列表、查询、删除）
4. 前端添加视频生成 UI

#### 方案 B: 参考 MediaGateway 独立实现
**优势**:
- 架构清晰，职责分明
- 更符合 OpenAI 标准

**劣势**:
- 需要重构现有视频适配器
- 开发成本较高

**结论**: 推荐方案 A，在现有架构上扩展更务实

---

## 六、附录

### 相关链接
- One-API PR #2443: https://github.com/songquanpeng/one-api/pull/2443
- One-API Issue #2442: https://github.com/songquanpeng/one-api/issues/2442
- new-api PR #6916 (Seedance): https://github.com/QuantumNous/new-api/pull/6916
- new-api PR #6867 (MiniMax): https://github.com/QuantumNous/new-api/pull/6867
- MediaGateway: https://github.com/samagra14/mediagateway
- OpenAI Video API 官方文档: https://developers.openai.com/api/docs/guides/video-generation

### 调研方法
- GitHub 仓库搜索（README、Issue、PR）
- 官方文档查询
- 代码结构分析
- 社区讨论追踪

---

**报告完成时间**: 2026-08-24  
**调研者**: Claude (Fable 5)  
**访问日期**: 2026-08-24
