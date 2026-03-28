# API 接口文档重构实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 将 API 文档从按功能平铺重构为按协议（OpenAI/Anthropic/Gemini）分组，补全缺失协议文档，每个接口附可运行示例代码。

**Architecture:** 删除旧的 `api/*.md` 文件，新建 `api/openai/`、`api/anthropic/`、`api/gemini/` 子目录，重写 `api/overview.md`，更新侧边栏配置。

**Tech Stack:** VitePress, Markdown

**Design Doc:** `docs/plans/2026-03-28-api-docs-redesign-design.md`

---

## Task 1: 删除旧文件 + 创建目录结构

**Files:**
- Delete: `docs-site/api/chat.md`
- Delete: `docs-site/api/completions.md`
- Delete: `docs-site/api/images.md`
- Delete: `docs-site/api/audio.md`
- Delete: `docs-site/api/embeddings.md`
- Delete: `docs-site/api/moderation.md`
- Create: `docs-site/api/openai/` (directory)
- Create: `docs-site/api/anthropic/` (directory)
- Create: `docs-site/api/gemini/` (directory)

**Step 1: 删除旧文件**

```bash
cd docs-site
rm api/chat.md api/completions.md api/images.md api/audio.md api/embeddings.md api/moderation.md
```

**Step 2: 创建新目录**

```bash
mkdir -p api/openai api/anthropic api/gemini
```

**Step 3: Commit**

```bash
git add -A
git commit -m "refactor(docs): remove old API docs and create protocol-based directory structure"
```

---

## Task 2: 重写接口概览页

**Files:**
- Modify: `docs-site/api/overview.md`

**Step 1: 重写 overview.md**

将 `docs-site/api/overview.md` 替换为以下内容：

```markdown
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
大客户用户请使用分配的专属域名替换上述地址，具体请联系客服获取。
:::

## 快速验证

用 curl 快速验证连通性：

&#96;&#96;&#96;bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{"model": "gpt-4o", "messages": [{"role": "user", "content": "hi"}]}'
&#96;&#96;&#96;

## 错误码

| 状态码 | 说明 |
|--------|------|
| 200 | 请求成功 |
| 400 | 请求参数错误 |
| 401 | 认证失败（Key 无效或未提供） |
| 429 | 请求频率超限或额度不足 |
| 500 | 服务器内部错误 |
| 502 | 上游服务不可用 |
```

**Step 2: Commit**

```bash
git add docs-site/api/overview.md
git commit -m "docs(api): rewrite overview with protocol comparison"
```

---

## Task 3: 创建 OpenAI 聊天补全页面

**Files:**
- Create: `docs-site/api/openai/chat.md`

**Step 1: 创建 openai/chat.md**

```markdown
# 聊天补全

最常用的接口，支持多轮对话。通过 OpenAI 协议可调用所有模型，包括 GPT、Claude、Gemini 等。

## 请求

`POST /v1/chat/completions`

### 认证

&#96;&#96;&#96;
Authorization: Bearer sk-你的Key
&#96;&#96;&#96;

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称 |
| messages | array | 是 | 消息列表 |
| stream | boolean | 否 | 是否流式输出，默认 `false` |
| temperature | number | 否 | 采样温度，0-2，默认 1 |
| max_tokens | integer | 否 | 最大输出 token 数 |

### messages 格式

&#96;&#96;&#96;json
[
  {"role": "system", "content": "你是一个有用的助手"},
  {"role": "user", "content": "你好"}
]
&#96;&#96;&#96;

## 示例 1：调用 GPT 模型

&#96;&#96;&#96;bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "messages": [{"role": "user", "content": "你好"}]
  }'
&#96;&#96;&#96;

## 示例 2：调用 Claude 模型

只需将 model 改为 Claude 模型名称，其他参数完全一致：

&#96;&#96;&#96;bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "claude-sonnet-4-6",
    "messages": [{"role": "user", "content": "你好"}]
  }'
&#96;&#96;&#96;

## 示例 3：调用 Gemini 模型

&#96;&#96;&#96;bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gemini-2.5-flash",
    "messages": [{"role": "user", "content": "你好"}]
  }'
&#96;&#96;&#96;

## Python 示例

&#96;&#96;&#96;python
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
&#96;&#96;&#96;

## Python 流式示例

&#96;&#96;&#96;python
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
&#96;&#96;&#96;

## 响应示例

&#96;&#96;&#96;json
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
&#96;&#96;&#96;
```

**Step 2: Commit**

```bash
git add docs-site/api/openai/chat.md
git commit -m "docs(api): add OpenAI chat completions page with cross-model examples"
```

---

## Task 4: 创建 OpenAI Responses API 页面

**Files:**
- Create: `docs-site/api/openai/responses.md`

**Step 1: 创建 openai/responses.md**

```markdown
# Responses API

OpenAI 新版 API 格式，支持更丰富的输入输出结构。

## 请求

`POST /v1/responses`

### 认证

&#96;&#96;&#96;
Authorization: Bearer sk-你的Key
&#96;&#96;&#96;

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称 |
| input | string / array | 是 | 输入内容 |
| stream | boolean | 否 | 是否流式输出 |
| temperature | number | 否 | 采样温度 |
| max_output_tokens | integer | 否 | 最大输出 token 数 |

## curl 示例

&#96;&#96;&#96;bash
curl https://api.lingmiaoai.com/v1/responses \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "input": "你好"
  }'
&#96;&#96;&#96;

## Python 示例

&#96;&#96;&#96;python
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
print(data["output"][0]["content"][0]["text"])
&#96;&#96;&#96;

## 响应示例

&#96;&#96;&#96;json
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
    "output_tokens": 10,
    "total_tokens": 30
  }
}
&#96;&#96;&#96;
```

**Step 2: Commit**

```bash
git add docs-site/api/openai/responses.md
git commit -m "docs(api): add OpenAI Responses API page"
```

---

## Task 5: 创建 OpenAI 图像生成页面

**Files:**
- Create: `docs-site/api/openai/images.md`
- Reference: `tests/test_gemini_flash.py`

**Step 1: 创建 openai/images.md**

```markdown
# 图像生成

支持标准 DALL-E 格式和通过 chat 接口调用 Gemini 作图。

## 方式一：标准图像生成

`POST /v1/images/generations`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 否 | 模型名称，如 `dall-e-3` |
| prompt | string | 是 | 图片描述 |
| n | integer | 否 | 生成数量，默认 1 |
| size | string | 否 | 图片尺寸，如 `1024x1024` |
| quality | string | 否 | 图片质量，`standard` 或 `hd` |

### curl 示例

&#96;&#96;&#96;bash
curl https://api.lingmiaoai.com/v1/images/generations \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "dall-e-3",
    "prompt": "一只在月光下奔跑的猫",
    "size": "1024x1024"
  }'
&#96;&#96;&#96;

## 方式二：Gemini 作图（通过 chat 接口）

使用 `gemini-3.1-flash-image-preview` 模型，通过聊天补全接口生成图像。需要使用流式模式，并设置 `response_modalities` 参数。

`POST /v1/chat/completions`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | `gemini-3.1-flash-image-preview` |
| messages | array | 是 | 消息列表，content 中描述要生成的图片 |
| response_modalities | array | 是 | 设为 `["image", "text"]` |
| stream | boolean | 是 | **必须为 `true`**，非流式不返回图像 |

### curl 示例

&#96;&#96;&#96;bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gemini-3.1-flash-image-preview",
    "messages": [{"role": "user", "content": "请画一只在樱花树下打盹的橘猫，水彩风格。"}],
    "response_modalities": ["image", "text"],
    "stream": true
  }'
&#96;&#96;&#96;

### Python 完整示例（含图片保存）

&#96;&#96;&#96;python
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
            {"role": "user", "content": "请画一只在樱花树下打盹的橘猫，水彩风格。"}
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
    delta = chunk.get("choices", [{}])[0].get("delta", {})
    if delta.get("content"):
        content += delta["content"]

# 提取 base64 图片并保存
images = re.findall(r"data:image/[^;]+;base64,[A-Za-z0-9+/=]+", content)
for i, data_url in enumerate(images):
    _, b64data = data_url.split(",", 1)
    img_bytes = base64.b64decode(b64data)
    with open(f"output_{i}.jpg", "wb") as f:
        f.write(img_bytes)
    print(f"图片已保存: output_{i}.jpg ({len(img_bytes)} bytes)")
&#96;&#96;&#96;

::: warning 注意
Gemini 作图**必须使用流式模式**（`stream: true`），非流式模式下不会返回图像数据。
:::
```

**Step 2: Commit**

```bash
git add docs-site/api/openai/images.md
git commit -m "docs(api): add OpenAI images page with Gemini image generation example"
```

---

## Task 6: 创建 Anthropic Messages 页面

**Files:**
- Create: `docs-site/api/anthropic/messages.md`

**Step 1: 创建 anthropic/messages.md**

```markdown
# Messages

Anthropic 原生协议，适合已有 Anthropic SDK 集成的场景。

::: tip 也可以用 OpenAI 协议
如果你不需要 Anthropic 原生格式，推荐使用 [OpenAI 聊天补全](/api/openai/chat) 接口调用 Claude 模型，更通用且参数更简单。
:::

## 请求

`POST /v1/messages`

### 认证

需要同时设置两个 Header：

&#96;&#96;&#96;
x-api-key: sk-你的Key
anthropic-version: 2023-06-01
&#96;&#96;&#96;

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

&#96;&#96;&#96;json
[
  {"role": "user", "content": "你好"}
]
&#96;&#96;&#96;

::: warning 与 OpenAI 格式的差异
- system 提示词是独立的顶层参数，不在 messages 数组中
- `max_tokens` 是必填参数
- 认证使用 `x-api-key` Header 而非 `Authorization: Bearer`
:::

## curl 示例

&#96;&#96;&#96;bash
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
&#96;&#96;&#96;

## Python 示例

&#96;&#96;&#96;python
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
        "system": "你是一个有用的助手",
        "messages": [{"role": "user", "content": "你好"}],
    },
)

data = resp.json()
print(data["content"][0]["text"])
&#96;&#96;&#96;

## 响应示例

&#96;&#96;&#96;json
{
  "id": "msg-xxx",
  "type": "message",
  "role": "assistant",
  "model": "claude-sonnet-4-6",
  "content": [
    {
      "type": "text",
      "text": "你好！有什么可以帮助你的吗？"
    }
  ],
  "stop_reason": "end_turn",
  "usage": {
    "input_tokens": 20,
    "output_tokens": 10
  }
}
&#96;&#96;&#96;
```

**Step 2: Commit**

```bash
git add docs-site/api/anthropic/messages.md
git commit -m "docs(api): add Anthropic Messages native protocol page"
```

---

## Task 7: 创建 Gemini generateContent 页面

**Files:**
- Create: `docs-site/api/gemini/generate.md`

**Step 1: 创建 gemini/generate.md**

```markdown
# generateContent

Gemini 原生协议，适合已有 Google AI SDK 集成的场景。

::: tip 也可以用 OpenAI 协议
如果你不需要 Gemini 原生格式，推荐使用 [OpenAI 聊天补全](/api/openai/chat) 接口调用 Gemini 模型，更通用且参数更简单。
:::

## 请求

`POST /v1beta/models/{model}:generateContent`

### 认证

通过 query 参数传递 API Key：

&#96;&#96;&#96;
?key=sk-你的Key
&#96;&#96;&#96;

### 路径参数

| 参数 | 说明 |
|------|------|
| model | 模型名称，如 `gemini-2.5-flash` |

### 请求体参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| contents | array | 是 | 对话内容 |
| generationConfig | object | 否 | 生成配置（temperature, maxOutputTokens 等） |

### contents 格式

&#96;&#96;&#96;json
[
  {
    "role": "user",
    "parts": [{"text": "你好"}]
  }
]
&#96;&#96;&#96;

## curl 示例

&#96;&#96;&#96;bash
curl "https://api.lingmiaoai.com/v1beta/models/gemini-2.5-flash:generateContent?key=sk-你的Key" \
  -H "Content-Type: application/json" \
  -d '{
    "contents": [
      {"role": "user", "parts": [{"text": "你好"}]}
    ]
  }'
&#96;&#96;&#96;

## Python 示例

&#96;&#96;&#96;python
import requests

API_KEY = "sk-你的Key"
BASE_URL = "https://api.lingmiaoai.com/v1beta"
MODEL = "gemini-2.5-flash"

resp = requests.post(
    f"{BASE_URL}/models/{MODEL}:generateContent?key={API_KEY}",
    headers={"Content-Type": "application/json"},
    json={
        "contents": [
            {"role": "user", "parts": [{"text": "你好"}]}
        ],
    },
)

data = resp.json()
print(data["candidates"][0]["content"]["parts"][0]["text"])
&#96;&#96;&#96;

## 流式请求

`POST /v1beta/models/{model}:streamGenerateContent`

&#96;&#96;&#96;bash
curl "https://api.lingmiaoai.com/v1beta/models/gemini-2.5-flash:streamGenerateContent?key=sk-你的Key" \
  -H "Content-Type: application/json" \
  -d '{
    "contents": [
      {"role": "user", "parts": [{"text": "你好"}]}
    ]
  }'
&#96;&#96;&#96;

## 响应示例

&#96;&#96;&#96;json
{
  "candidates": [
    {
      "content": {
        "parts": [
          {"text": "你好！有什么可以帮助你的吗？"}
        ],
        "role": "model"
      },
      "finishReason": "STOP"
    }
  ],
  "usageMetadata": {
    "promptTokenCount": 5,
    "candidatesTokenCount": 12,
    "totalTokenCount": 17
  }
}
&#96;&#96;&#96;
```

**Step 2: Commit**

```bash
git add docs-site/api/gemini/generate.md
git commit -m "docs(api): add Gemini generateContent native protocol page"
```

---

## Task 8: 更新侧边栏配置

**Files:**
- Modify: `docs-site/.vitepress/config.ts`

**Step 1: 更新侧边栏**

在 `config.ts` 中，将 `API 接口文档` 的 sidebar items 替换为：

```typescript
{
  text: 'API 接口文档',
  collapsed: false,
  items: [
    { text: '接口概览', link: '/api/overview' },
    {
      text: 'OpenAI 协议',
      collapsed: true,
      items: [
        { text: '聊天补全', link: '/api/openai/chat' },
        { text: 'Responses API', link: '/api/openai/responses' },
        { text: '图像生成', link: '/api/openai/images' },
      ],
    },
    {
      text: 'Anthropic 协议',
      collapsed: true,
      items: [
        { text: 'Messages', link: '/api/anthropic/messages' },
      ],
    },
    {
      text: 'Gemini 协议',
      collapsed: true,
      items: [
        { text: 'generateContent', link: '/api/gemini/generate' },
      ],
    },
  ],
},
```

**Step 2: Commit**

```bash
git add docs-site/.vitepress/config.ts
git commit -m "docs(api): update sidebar for protocol-based API docs structure"
```

---

## Task 9: 验证

**Step 1: 启动 dev server 验证**

```bash
cd docs-site && bun run dev
```

检查项：
- [ ] 侧边栏显示新的协议分组结构
- [ ] 接口概览页三大协议对比表正常渲染
- [ ] OpenAI 聊天补全页跨模型示例完整
- [ ] Gemini 作图示例代码块正常显示
- [ ] Anthropic Messages 页差异说明清晰
- [ ] Gemini generateContent 页流式示例完整
- [ ] 无死链（旧页面链接已清理）

**Step 2: 最终 Commit**

```bash
git add -A
git commit -m "docs(api): complete API docs restructure by protocol"
```
