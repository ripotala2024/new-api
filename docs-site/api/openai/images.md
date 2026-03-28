# 图像生成

支持通过标准 OpenAI 图像接口和 Gemini 模型生成图片。

## 方式一：标准图像生成接口

`POST /v1/images/generations`

### 认证

```
Authorization: Bearer sk-你的Key
```

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 否 | 模型名称，如 `dall-e-3` |
| prompt | string | 是 | 图片描述 |
| n | integer | 否 | 生成数量，默认 1 |
| size | string | 否 | 图片尺寸，如 `1024x1024` |
| quality | string | 否 | 图片质量，`standard` 或 `hd` |

### curl 示例

```bash
curl https://api.lingmiaoai.com/v1/images/generations \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "dall-e-3",
    "prompt": "一只在月光下奔跑的猫",
    "size": "1024x1024"
  }'
```

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

### Python 示例

```python
import requests

API_KEY = "sk-你的Key"
BASE_URL = "https://api.lingmiaoai.com/v1"

resp = requests.post(
    f"{BASE_URL}/images/generations",
    headers={
        "Content-Type": "application/json",
        "Authorization": f"Bearer {API_KEY}",
    },
    json={
        "model": "dall-e-3",
        "prompt": "一只在月光下奔跑的猫",
        "size": "1024x1024",
    },
)

data = resp.json()
print(data["data"][0]["url"])
```

---

## 方式二：Gemini 模型作图

通过聊天补全接口调用 Gemini 图像模型，需使用流式模式，并指定 `response_modalities` 参数。

`POST /v1/chat/completions`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 如 `gemini-3.1-flash-image-preview` |
| messages | array | 是 | 消息列表 |
| response_modalities | array | 是 | 设为 `["image", "text"]` |
| stream | boolean | 是 | **必须为 `true`** |

::: warning 必须使用流式模式
Gemini 图像生成在非流式模式下不返回结果，请务必设置 `stream: true`。
:::

### curl 示例

```bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gemini-3.1-flash-image-preview",
    "messages": [{"role": "user", "content": "请画一只在樱花树下打盹的橘猫，水彩风格"}],
    "response_modalities": ["image", "text"],
    "stream": true
  }'
```

### Python 完整示例

以下脚本调用 Gemini 作图并将生成的图片保存到本地：

```python
import base64
import json
import re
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
        "model": "gemini-3.1-flash-image-preview",
        "messages": [
            {"role": "user", "content": "请画一只在樱花树下打盹的橘猫，水彩风格"}
        ],
        "response_modalities": ["image", "text"],
        "stream": True,
    },
    stream=True,
    timeout=(10, 300),
)

# 从 SSE 流中拼接完整内容
content = ""
for line in resp.iter_lines(decode_unicode=True):
    if not line or not line.startswith("data: "):
        continue
    data_str = line[6:]
    if data_str == "[DONE]":
        break
    chunk = json.loads(data_str)
    delta = chunk["choices"][0].get("delta", {})
    if delta.get("content"):
        content += delta["content"]

# 提取 base64 图片并保存
images = re.findall(r"data:image/[^;]+;base64,[A-Za-z0-9+/=]+", content)
for i, data_url in enumerate(images):
    _, b64data = data_url.split(",", 1)
    img_bytes = base64.b64decode(b64data)
    filepath = f"output_{i}.jpg"
    with open(filepath, "wb") as f:
        f.write(img_bytes)
    print(f"图片已保存: {filepath} ({len(img_bytes)} bytes)")

# 提取文本部分
text = re.sub(r"!\[.*?\]\(data:image/[^)]+\)", "", content).strip()
if text:
    print(f"文本: {text}")
```
