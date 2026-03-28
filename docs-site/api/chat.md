# 聊天补全

最常用的接口，支持多轮对话。

## 请求

`POST /v1/chat/completions`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称，如 `gpt-4o`、`claude-sonnet-4-20250514` |
| messages | array | 是 | 消息列表 |
| stream | boolean | 否 | 是否流式输出，默认 `false` |
| temperature | number | 否 | 采样温度，0-2，默认 1 |
| max_tokens | integer | 否 | 最大输出 token 数 |

### messages 格式

```json
[
  {"role": "system", "content": "你是一个有用的助手"},
  {"role": "user", "content": "你好"}
]
```

## 示例请求

```bash
curl https://你的域名/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "messages": [{"role": "user", "content": "你好"}]
  }'
```

## 示例响应

```json
{
  "id": "chatcmpl-xxx",
  "object": "chat.completion",
  "created": 1234567890,
  "model": "gpt-4o",
  "choices": [
    {
      "index": 0,
      "message": {
        "role": "assistant",
        "content": "你好！有什么可以帮助你的吗？"
      },
      "finish_reason": "stop"
    }
  ],
  "usage": {
    "prompt_tokens": 20,
    "completion_tokens": 10,
    "total_tokens": 30
  }
}
```

## 流式输出

设置 `stream: true` 启用 SSE 流式输出，响应格式为 `text/event-stream`。
