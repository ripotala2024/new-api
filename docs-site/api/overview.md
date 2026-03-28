# 接口概览

灵妙AI聚合网关同时兼容 OpenAI、Anthropic、Gemini 三大原生 API 协议，你可以使用任何支持这些协议的客户端或 SDK 直接接入。

## 基础信息

- **Base URL**：`https://api.lingmiaoai.com/v1`
- **认证方式**：Bearer Token（在请求 Header 中携带 API Key）
- **请求格式**：JSON
- **响应格式**：JSON

::: tip 大客户专属域名
大客户用户请使用分配的专属域名替换上述地址，具体请联系客服获取。
:::

## 认证

所有 API 请求都需要在 Header 中携带 API Key：

```
Authorization: Bearer sk-你的Key
```

## 可用接口

| 接口 | 路径 | 说明 |
|------|------|------|
| [聊天补全](/api/chat) | `POST /v1/chat/completions` | 多轮对话，最常用 |
| [文本补全](/api/completions) | `POST /v1/completions` | 单次文本补全 |
| [图像生成](/api/images) | `POST /v1/images/generations` | AI 生成图片 |
| [语音](/api/audio) | `POST /v1/audio/speech` | 文本转语音 |
| [嵌入](/api/embeddings) | `POST /v1/embeddings` | 文本向量化 |
| [审查](/api/moderation) | `POST /v1/moderations` | 内容安全审查 |
| 模型列表 | `GET /v1/models` | 查看可用模型 |

## 错误码

| 状态码 | 说明 |
|--------|------|
| 200 | 请求成功 |
| 400 | 请求参数错误 |
| 401 | 认证失败（Key 无效或未提供） |
| 429 | 请求频率超限或额度不足 |
| 500 | 服务器内部错误 |
| 502 | 上游服务不可用 |
