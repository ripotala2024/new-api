# Responses API

OpenAI 新版 API 格式，支持更丰富的输入输出结构。

## 请求

`POST /v1/responses`

### 认证

```
Authorization: Bearer sk-你的Key
```

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称 |
| input | string / array | 是 | 输入内容 |
| stream | boolean | 否 | 是否流式输出 |
| temperature | number | 否 | 采样温度 |
| max_output_tokens | integer | 否 | 最大输出 token 数 |

## curl 示例

```bash
curl https://api.lingmiaoai.com/v1/responses \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "input": "你好"
  }'
```

## 多轮对话示例

```bash
curl https://api.lingmiaoai.com/v1/responses \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "input": [
      {"role": "user", "content": "什么是 API 网关？"},
      {"role": "assistant", "content": "API 网关是一个服务器，充当 API 前端..."},
      {"role": "user", "content": "有哪些常见的使用场景？"}
    ]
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
    f"{BASE_URL}/responses",
    headers={
        "Content-Type": "application/json",
        "Authorization": f"Bearer {API_KEY}",
    },
    json={
        "model": "gpt-4o",
        "input": "你好",
    },
)

data = resp.json()
# 提取输出文本
for item in data.get("output", []):
    if item.get("type") == "message":
        for content in item.get("content", []):
            if content.get("type") == "output_text":
                print(content["text"])
```

## Python 流式示例

```python
import json
import requests

API_KEY = "sk-你的Key"
BASE_URL = "https://api.lingmiaoai.com/v1"

resp = requests.post(
    f"{BASE_URL}/responses",
    headers={
        "Content-Type": "application/json",
        "Authorization": f"Bearer {API_KEY}",
    },
    json={
        "model": "gpt-4o",
        "input": "你好",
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
    event = json.loads(data_str)
    if event.get("type") == "response.output_text.delta":
        print(event.get("delta", ""), end="", flush=True)
print()
```

## 响应示例

```json
{
  "id": "resp-xxx",
  "object": "response",
  "created_at": 1234567890,
  "model": "gpt-4o",
  "output": [
    {
      "type": "message",
      "role": "assistant",
      "content": [
        {
          "type": "output_text",
          "text": "你好！有什么可以帮助你的吗？"
        }
      ]
    }
  ],
  "usage": {
    "input_tokens": 20,
    "output_tokens": 10
  }
}
```
