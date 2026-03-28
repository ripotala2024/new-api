# API 接口文档重构设计

**日期：** 2026-03-28
**目标：** 将 API 接口文档从按功能平铺重构为按协议分组，补全缺失的 Anthropic/Gemini 原生协议文档，每个接口附可运行的示例代码。

---

## 背景

当前 API 文档存在以下问题：
1. 全部按 OpenAI 格式写，没有 Anthropic 和 Gemini 原生协议文档
2. 缺少 Responses API 等新接口
3. 没有体现"用 OpenAI 协议可调用所有厂商模型"这个核心卖点
4. 缺少可运行的 Python 示例代码

## 设计

### 文件结构

```
docs-site/api/
├── overview.md              — 三大协议对比 + 认证 + 兼容性说明
├── openai/
│   ├── chat.md              — 聊天补全（含跨厂商调用示例）
│   ├── responses.md         — Responses API
│   └── images.md            — 图像生成（含 Gemini 作图示例）
├── anthropic/
│   └── messages.md          — Anthropic Messages 原生协议
└── gemini/
    └── generate.md          — Gemini generateContent 原生协议
```

### 删除的旧文件

以下旧文件将被删除（内容已合并或用户不直接调用）：
- `api/chat.md` → 合并到 `api/openai/chat.md`
- `api/completions.md` → 旧版接口，不再单独列出
- `api/images.md` → 合并到 `api/openai/images.md`
- `api/audio.md` → 用户不直接调用，移除
- `api/embeddings.md` → 用户不直接调用，移除
- `api/moderation.md` → 用户不直接调用，移除

### 侧边栏结构

```
API 接口文档
├── 接口概览
├── OpenAI 协议
│   ├── 聊天补全
│   ├── Responses API
│   └── 图像生成
├── Anthropic 协议
│   └── Messages
└── Gemini 协议
    └── generateContent
```

### 页面内容规范

每个接口页面遵循统一结构：

1. **接口说明** — 一句话说明用途
2. **请求路径** — HTTP 方法 + 路径
3. **认证方式** — 该协议的认证方式
4. **请求参数表** — 参数名、类型、必填、说明
5. **curl 示例** — 可直接复制运行
6. **Python 示例** — 可直接运行的完整脚本
7. **响应示例** — JSON 格式
8. **注意事项** — 特殊说明、常见坑

### 各页面详细设计

#### overview.md — 接口概览

重写为三大协议对比页：

| 项目 | OpenAI 协议 | Anthropic 协议 | Gemini 协议 |
|------|------------|---------------|------------|
| Base URL | `https://api.lingmiaoai.com/v1` | `https://api.lingmiaoai.com/v1` | `https://api.lingmiaoai.com/v1beta` |
| 认证方式 | `Authorization: Bearer sk-xxx` | `x-api-key: sk-xxx` + `anthropic-version: 2023-06-01` | `key=sk-xxx`（query param） |
| 可调用模型 | 所有模型（含 Claude、Gemini） | Claude 系列 | Gemini 系列 |

核心卖点说明：**OpenAI 协议可调用所有厂商模型**，是最通用的接入方式。Anthropic 和 Gemini 原生协议适合已有对应 SDK 集成的场景。

包含大客户专属域名提示。

#### openai/chat.md — 聊天补全

- 路径：`POST /v1/chat/completions`
- 参数：model, messages, stream, temperature, max_tokens 等
- 示例 1：调用 GPT 模型（curl + Python）
- 示例 2：调用 Claude 模型（model 改为 `claude-sonnet-4-6`）
- 示例 3：调用 Gemini 模型（model 改为 `gemini-2.5-flash`）
- 流式/非流式两种示例

#### openai/responses.md — Responses API

- 路径：`POST /v1/responses`
- OpenAI 新版 API 格式
- 参数：model, input, stream 等
- curl + Python 示例

#### openai/images.md — 图像生成

- 路径：`POST /v1/images/generations`（标准）
- 路径：`POST /v1/chat/completions`（Gemini 作图，通过 chat 接口 + response_modalities）
- 示例 1：标准 DALL-E 格式调用
- 示例 2：用 OpenAI chat 格式调用 `gemini-3.1-flash-image-preview` 作图（流式 + base64 提取，参考 tests/test_gemini_flash.py）
- Python 示例包含完整的图片保存逻辑

#### anthropic/messages.md — Anthropic Messages

- 路径：`POST /v1/messages`
- 认证：`x-api-key` + `anthropic-version` header
- 参数：model, messages, max_tokens, stream 等
- curl + Python 示例（使用 anthropic SDK）
- 说明与 OpenAI 格式的差异

#### gemini/generate.md — Gemini generateContent

- 路径：`POST /v1beta/models/{model}:generateContent`
- 认证：query param `key=sk-xxx`
- 参数：contents, generationConfig 等
- curl + Python 示例（使用 google-generativeai SDK）
- 包含 streamGenerateContent 流式示例

### 不包含的内容

以下接口不在本次文档范围内：
- audio（TTS/STT）— 用户不直接调用
- embeddings — 用户不直接调用
- moderations — 用户不直接调用
- rerank — 用户不直接调用
- realtime（WebSocket）— 高级场景，后续补充
- Midjourney / Suno — 特殊任务接口，后续补充

---

## 技术决策

1. **旧文件处理**：删除旧的 `api/*.md` 文件（overview.md 保留并重写），新建子目录
2. **示例代码风格**：Python 示例使用 `requests` 库（无需额外 SDK），保持简单可运行
3. **Gemini 作图放在 OpenAI/images 下**：因为实际是通过 OpenAI chat 协议调用的
