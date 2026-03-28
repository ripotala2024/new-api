# 接口概览

灵妙AI聚合网关同时兼容 OpenAI、Anthropic、Gemini 三大原生 API 协议。

## 核心优势

**OpenAI 协议可调用所有模型**——这是最通用的接入方式。只需将 `model` 参数改为目标模型名称，即可用同一套代码调用 GPT、Claude、Gemini 等所有模型。

Anthropic 和 Gemini 原生协议适合已有对应 SDK 集成的场景，可以直接切换 Base URL 接入。

## 三大协议对比

| 项目 | OpenAI 协议 | Anthropic 协议 | Gemini 协议 |
|------|------------|---------------|------------|
| Base URL | `https://api.lingmiaoai.com/v1` | `https://api.lingmiaoai.com/v1` | `https://api.lingmiaoai.com/v1beta` |
| 认证方式 | `Authorization: Bearer sk-xxx` | `x-api-key: sk-xxx` + `anthropic-version: 2023-06-01` | `key=sk-xxx`（query param） |
| 可调用模型 | **所有模型**（含 Claude、Gemini） | Claude 系列 | Gemini 系列 |
| 适用场景 | 通用接入，推荐首选 | 已有 Anthropic SDK 集成 | 已有 Gemini SDK 集成 |

::: tip 大客户专属域名
大客户用户请使用分配的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 可用接口

### OpenAI 协议

| 接口 | 路径 | 说明 |
|------|------|------|
| [聊天补全](/api/openai/chat) | `POST /v1/chat/completions` | 多轮对话，最常用 |
| [Responses API](/api/openai/responses) | `POST /v1/responses` | OpenAI 新版 API 格式 |
| [图像生成](/api/openai/images) | `POST /v1/images/generations` | AI 生成图片 |

### Anthropic 协议

| 接口 | 路径 | 说明 |
|------|------|------|
| [Messages](/api/anthropic/messages) | `POST /v1/messages` | Claude 原生对话接口 |

### Gemini 协议

| 接口 | 路径 | 说明 |
|------|------|------|
| [generateContent](/api/gemini/generate) | `POST /v1beta/models/{model}:generateContent` | Gemini 原生生成接口 |

## 快速验证

用 curl 快速验证连通性：

```bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{"model": "gpt-4o", "messages": [{"role": "user", "content": "hi"}]}'
```

## 错误码

| 状态码 | 说明 |
|--------|------|
| 200 | 请求成功 |
| 400 | 请求参数错误 |
| 401 | 认证失败（Key 无效或未提供） |
| 429 | 请求频率超限或额度不足 |
| 500 | 服务器内部错误 |
| 502 | 上游服务不可用 |
