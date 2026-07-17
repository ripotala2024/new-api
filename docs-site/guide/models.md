# 支持的模型列表

本平台当前支持以下 AI 模型，所有模型均可通过 OpenAI 协议统一调用。

## Anthropic（Claude 系列）

| 模型名称 | 说明 |
|----------|------|
| claude-opus-4-8 | Claude Opus 4.8，最强推理能力 |
| claude-opus-4-7 | Claude Opus 4.7 |
| claude-fable-5 | Claude Fable 5 |
| claude-sonnet-5 | Claude Sonnet 5 |
| claude-opus-4-6 | Claude Opus 4.6 |
| claude-sonnet-4-6 | Claude Sonnet 4.6，性能与速度均衡 |
| claude-haiku-4-5 | Claude Haiku 4.5，快速响应 |
| claude-opus-4-5 | Claude Opus 4.5 |
| claude-opus-4-5-20251101 | Claude Opus 4.5（固定版本） |
| claude-sonnet-4-5 | Claude Sonnet 4.5 |
| claude-sonnet-4-5-20250929 | Claude Sonnet 4.5（固定版本） |
| claude-haiku-4-5-20251001 | Claude Haiku 4.5（固定版本） |

## Google（Gemini 系列）

| 模型名称 | 说明 |
|----------|------|
| gemini-3.1-pro | Gemini 3.1 Pro，高性能推理 |
| gemini-3.1-pro-preview | Gemini 3.1 Pro Preview |
| gemini-3.1-flash-image-preview | Gemini 3.1 Flash Image，支持图像生成 |
| gemini-3-pro-image-preview | Gemini 3 Pro Image，支持图像生成 |
| gemini-3-flash-preview | Gemini 3 Flash Preview，快速响应 |

## OpenAI（GPT 系列）

| 模型名称 | 说明 |
|----------|------|
| gpt-5.6-luna | GPT-5.6 Luna |
| gpt-5.6-sol | GPT-5.6 Sol |
| gpt-5.6-terra | GPT-5.6 Terra |
| gpt-5.5 | GPT-5.5 |
| gpt-5.4 | GPT-5.4 |
| gpt-5.4-mini | GPT-5.4 Mini，轻量快速 |
| gpt-5.2 | GPT-5.2 |
| gpt-5.1 | GPT-5.1 |
| gpt-5 | GPT-5 |
| gpt-image-2 | GPT Image 2，支持图像生成 |
| text-embedding-3-large | 文本向量模型（高精度） |
| text-embedding-3-small | 文本向量模型（轻量） |
| text-embedding-ada-002 | 文本向量模型（经典版） |

## 简写别名

为方便使用，平台提供了一组简短的模型别名，可直接在 `model` 参数中使用：

### Claude 别名

| 别名 | 对应模型 |
|------|----------|
| mco-4 | claude-opus-4-6 |
| mco-1 | claude-opus-4-5 |
| mcs-5 | claude-sonnet-4-6 |
| mcs-1 | claude-sonnet-4-5 |
| mch-1 | claude-haiku-4-5 |

### Gemini 别名

| 别名 | 对应模型 |
|------|----------|
| mgg-2 | gemini-3.1-pro-preview |
| mgg-6 | gemini-3-pro-image-preview |
| mgg-7 | gemini-3-flash-preview |

::: tip 别名用法
别名与正式模型名完全等价，例如 `"model": "mcs-5"` 等同于 `"model": "claude-sonnet-4-6"`。
:::

## 使用示例

```bash
# 使用正式模型名
curl __API_BASE_URL__/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{"model": "claude-sonnet-4-6", "messages": [{"role": "user", "content": "你好"}]}'

# 使用简写别名，效果相同
curl __API_BASE_URL__/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{"model": "mcs-5", "messages": [{"role": "user", "content": "你好"}]}'
```

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

::: info 模型更新
模型列表会随上游供应商的更新而调整，请以平台实际可用模型为准。
:::
