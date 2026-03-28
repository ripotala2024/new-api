# Messages

Anthropic 原生对话接口，适合已有 Anthropic SDK 集成的场景。

## 请求

`POST /v1/messages`

### 认证

需要同时携带 `x-api-key` 和 `anthropic-version` 两个 Header：

```
x-api-key: sk-你的Key
anthropic-version: 2023-06-01
```

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称，如 `claude-sonnet-4-6` |
| messages | array | 是 | 消息列表 |
| max_tokens | integer | 是 | 最大输出 token 数 |
| stream | boolean | 否 | 是否流式输出 |
| temperature | number | 否 | 采样温度，0-1 |
| system | string | 否 | 系统提示词 |

### messages 格式

```json
[
  {"role": "user", "content": "你好"}
]
```

::: tip 与 OpenAI 格式的差异
- system 提示词是独立的顶层参数，不在 messages 数组中
- `max_tokens` 为必填参数
- 认证使用 `x-api-key` Header 而非 `Authorization: Bearer`
:::

## curl 示例

```bash
curl https://api.lingmiaoai.com/v1/messages \
  -H "Content-Type: application/json" \
  -H "x-api-key: sk-你的Key" \
  -H "anthropic-version: 2023-06-01" \
  -d '{
    "model": "claude-sonnet-4-6",
    "max_tokens": 1024,
    "system": "你是一个有用的助手",
    "messages": [{"role": "user", "content": "你好"}]
  }'
```

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## Python 示例（requests）

```python
import requests

API_KEY = "sk-你的Key"
BASE_URL = "https://api.lingmiaoai.com/v1"

resp = requests.post(
    f"{BASE_URL}/messages",
    headers={
        "Content-Type": "application/json",
        "x-api-key": API_KEY,
        "anthropic-version": "2023-06-01",
    },
    json={
        "model": "claude-sonnet-4-6",
        "max_tokens": 1024,
        "messages": [{"role": "user", "content": "你好"}],
    },
)

data = resp.json()
print(data["content"][0]["text"])
```

## Python 示例（Anthropic SDK）

```python
from anthropic import Anthropic

client = Anthropic(
    api_key="sk-你的Key",
    base_url="https://api.lingmiaoai.com/v1",
)

message = client.messages.create(
    model="claude-sonnet-4-6",
    max_tokens=1024,
    messages=[{"role": "user", "content": "你好"}],
)

print(message.content[0].text)
```

## Python 流式示例

```python
import json
import requests

API_KEY = "sk-你的Key"
BASE_URL = "https://api.lingmiaoai.com/v1"

resp = requests.post(
    f"{BASE_URL}/messages",
    headers={
        "Content-Type": "application/json",
        "x-api-key": API_KEY,
        "anthropic-version": "2023-06-01",
    },
    json={
        "model": "claude-sonnet-4-6",
        "max_tokens": 1024,
        "messages": [{"role": "user", "content": "你好"}],
        "stream": True,
    },
    stream=True,
)

for line in resp.iter_lines(decode_unicode=True):
    if not line or not line.startswith("data: "):
        continue
    data_str = line[6:]
    event = json.loads(data_str)
    if event.get("type") == "content_block_delta":
        delta = event.get("delta", {})
        if delta.get("type") == "text_delta":
            print(delta["text"], end="", flush=True)
print()
```

## 响应示例

```json
{
  "id": "msg_xxx",
  "type": "message",
  "role": "assistant",
  "content": [
    {
      "type": "text",
      "text": "你好！有什么可以帮助你的吗？"
    }
  ],
  "model": "claude-sonnet-4-6",
  "stop_reason": "end_turn",
  "usage": {
    "input_tokens": 20,
    "output_tokens": 10
  }
}
```
