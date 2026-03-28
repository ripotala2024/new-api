# generateContent

Gemini 原生生成接口，适合已有 Gemini SDK 集成的场景。

## 请求

`POST /v1beta/models/{model}:generateContent`

### 认证

通过 query 参数传递 API Key：

```
https://api.lingmiaoai.com/v1beta/models/{model}:generateContent?key=sk-你的Key
```

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| contents | array | 是 | 内容列表 |
| generationConfig | object | 否 | 生成配置 |
| generationConfig.temperature | number | 否 | 采样温度 |
| generationConfig.maxOutputTokens | integer | 否 | 最大输出 token 数 |
| generationConfig.topP | number | 否 | Top-P 采样 |

### contents 格式

```json
[
  {
    "role": "user",
    "parts": [{"text": "你好"}]
  }
]
```

## curl 示例

```bash
curl "https://api.lingmiaoai.com/v1beta/models/gemini-2.5-flash:generateContent?key=sk-你的Key" \
  -H "Content-Type: application/json" \
  -d '{
    "contents": [
      {
        "role": "user",
        "parts": [{"text": "你好"}]
      }
    ]
  }'
```

## 流式请求

`POST /v1beta/models/{model}:streamGenerateContent`

```bash
curl "https://api.lingmiaoai.com/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse&key=sk-你的Key" \
  -H "Content-Type: application/json" \
  -d '{
    "contents": [
      {
        "role": "user",
        "parts": [{"text": "你好"}]
      }
    ]
  }'
```

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## Python 示例（requests）

```python
import requests

API_KEY = "sk-你的Key"

resp = requests.post(
    f"https://api.lingmiaoai.com/v1beta/models/gemini-2.5-flash:generateContent?key={API_KEY}",
    headers={"Content-Type": "application/json"},
    json={
        "contents": [
            {
                "role": "user",
                "parts": [{"text": "你好"}],
            }
        ],
    },
)

data = resp.json()
print(data["candidates"][0]["content"]["parts"][0]["text"])
```

## Python 示例（Google GenAI SDK）

```python
from google import genai

client = genai.Client(
    api_key="sk-你的Key",
    http_options={"api_version": "v1beta", "url": "https://api.lingmiaoai.com"},
)

response = client.models.generate_content(
    model="gemini-2.5-flash",
    contents="你好",
)

print(response.text)
```

## Python 流式示例

```python
import json
import requests

API_KEY = "sk-你的Key"

resp = requests.post(
    f"https://api.lingmiaoai.com/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse&key={API_KEY}",
    headers={"Content-Type": "application/json"},
    json={
        "contents": [
            {
                "role": "user",
                "parts": [{"text": "你好"}],
            }
        ],
    },
    stream=True,
)

for line in resp.iter_lines(decode_unicode=True):
    if not line or not line.startswith("data: "):
        continue
    data_str = line[6:]
    chunk = json.loads(data_str)
    parts = chunk.get("candidates", [{}])[0].get("content", {}).get("parts", [])
    for part in parts:
        if "text" in part:
            print(part["text"], end="", flush=True)
print()
```

## 响应示例

```json
{
  "candidates": [
    {
      "content": {
        "parts": [
          {
            "text": "你好！有什么可以帮助你的吗？"
          }
        ],
        "role": "model"
      },
      "finishReason": "STOP"
    }
  ],
  "usageMetadata": {
    "promptTokenCount": 2,
    "candidatesTokenCount": 10,
    "totalTokenCount": 12
  }
}
```

## 注意事项

- Gemini 协议的 Base URL 是 `/v1beta`，不是 `/v1`
- 认证通过 query param `key=` 传递，不是 Header
- 消息格式使用 `contents` + `parts`，与 OpenAI 的 `messages` + `content` 不同
- 如果你不需要 Gemini 原生格式，推荐使用 [OpenAI 协议调用 Gemini 模型](/api/openai/chat)，更简单通用
