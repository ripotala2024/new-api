# 聊天补全

最常用的接口，支持多轮对话。通过 OpenAI 协议可调用所有模型，包括 GPT、Claude、Gemini 等。

## 请求

`POST /v1/chat/completions`

### 认证

```
Authorization: Bearer sk-你的Key
```

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称 |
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

## 示例 1：调用 GPT 模型

```bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "messages": [{"role": "user", "content": "你好"}]
  }'
```

## 示例 2：调用 Claude 模型

只需将 model 改为 Claude 模型名称，其他参数完全一致：

```bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "claude-sonnet-4-6",
    "messages": [{"role": "user", "content": "你好"}]
  }'
```

## 示例 3：调用 Gemini 模型

```bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gemini-2.5-flash",
    "messages": [{"role": "user", "content": "你好"}]
  }'
```

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## Python 示例

```python
import requests

API_KEY = "sk-你的Key"
BASE_URL = "https://api.lingmiaoai.com/v1"

resp = requests.post(
    f"{BASE_URL}/chat/completions",
    headers={
        "Content-Type": "application/json",
        "Authorization": f"Bearer {API_KEY}",
    },
    json={
        "model": "claude-sonnet-4-6",  # 可替换为任意模型
        "messages": [{"role": "user", "content": "你好"}],
    },
)

data = resp.json()
print(data["choices"][0]["message"]["content"])
```

## Python 流式示例

```python
import json
import requests

API_KEY = "sk-你的Key"
BASE_URL = "https://api.lingmiaoai.com/v1"

resp = requests.post(
    f"{BASE_URL}/chat/completions",
    headers={
        "Content-Type": "application/json",
        "Authorization": f"Bearer {API_KEY}",
    },
    json={
        "model": "claude-sonnet-4-6",
        "messages": [{"role": "user", "content": "你好"}],
        "stream": True,
    },
    stream=True,
)

for line in resp.iter_lines(decode_unicode=True):
    if not line or not line.startswith("data: "):
        continue
    data_str = line[6:]
    if data_str == "[DONE]":
        break
    chunk = json.loads(data_str)
    content = chunk["choices"][0].get("delta", {}).get("content", "")
    if content:
        print(content, end="", flush=True)
print()
```

## 响应示例

```json
{
  "id": "chatcmpl-xxx",
  "object": "chat.completion",
  "created": 1234567890,
  "model": "claude-sonnet-4-6",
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
