# Gemini Flash 图像生成接入指南

通过 OpenAI 兼容协议调用 `gemini-3.1-flash-image-preview` 模型生成图像。

## 关键要点

1. **必须使用流式模式** — 非流式请求会无限挂起，不返回任何数据
2. **必须传 `response_modalities`** — 不传此参数只会返回纯文本，不会触发图像生成
3. **部分 chunk 的 `choices` 为空** — 流式解析时需要做防御性检查
4. **响应时间不稳定** — 通常 15-60 秒，偶尔更长，建议 timeout 设大一些
5. **图片以 base64 内嵌在 markdown 中返回** — 格式为 `![image](data:image/jpeg;base64,...)`

## 请求参数

```json
{
  "model": "gemini-3.1-flash-image-preview",
  "messages": [
    {"role": "user", "content": "画一只橘猫"}
  ],
  "response_modalities": ["image", "text"],
  "stream": true
}
```

| 参数 | 必填 | 说明 |
|------|------|------|
| `model` | 是 | 使用 `gemini-3.1-flash-image-preview` |
| `messages` | 是 | 标准 OpenAI 格式 |
| `response_modalities` | 是 | 必须包含 `"image"`，否则只返回文本 |
| `stream` | 是 | 必须为 `true`，非流式会卡死 |

## 响应格式

流式 SSE 响应，每个 chunk 格式：

```
data: {"id":"...","object":"chat.completion.chunk","choices":[{"delta":{"content":"..."}}]}
```

注意事项：
- 某些 chunk 的 `choices` 可能为空数组 `[]`，需跳过
- 最后一个 chunk 为 `data: [DONE]`
- 拼接所有 `delta.content` 后，完整内容是 markdown 格式，图片以 `![image](data:image/jpeg;base64,...)` 嵌入

## Python 示例

```python
import base64, json, os, re, requests

resp = requests.post(
    "https://your-api-base/v1/chat/completions",
    headers={
        "Content-Type": "application/json",
        "Authorization": "Bearer YOUR_API_KEY",
    },
    json={
        "model": "gemini-3.1-flash-image-preview",
        "messages": [{"role": "user", "content": "画一只橘猫"}],
        "response_modalities": ["image", "text"],
        "stream": True,
    },
    stream=True,
    timeout=(10, 300),
)

# 拼接流式内容
content = ""
for line in resp.iter_lines(decode_unicode=True):
    if not line or not line.startswith("data: "):
        continue
    data_str = line[6:]
    if data_str == "[DONE]":
        break
    chunk = json.loads(data_str)
    choices = chunk.get("choices", [])
    if not choices:
        continue
    delta = choices[0].get("delta", {})
    if delta.get("content"):
        content += delta["content"]

# 提取并保存图片
images = re.findall(r"data:image/[^;]+;base64,[A-Za-z0-9+/=]+", content)
for i, data_url in enumerate(images):
    _, b64data = data_url.split(",", 1)
    with open(f"output_{i}.jpg", "wb") as f:
        f.write(base64.b64decode(b64data))
```

## 踩坑记录

| 问题 | 原因 | 解决方案 |
|------|------|----------|
| 请求无限挂起，无任何响应 | 未使用流式模式 | 请求体加 `"stream": true`，HTTP 层加 `stream=True` |
| 只返回文本，不生成图片 | 未传 `response_modalities` | 加 `"response_modalities": ["image", "text"]` |
| `IndexError: list index out of range` | 部分 chunk 的 `choices` 为空 | 解析前检查 `choices` 是否非空 |
| 纯文本请求秒回，图像请求很慢 | 图像生成需要额外计算 + 大体积 base64 传输 | timeout 建议 300s+，耐心等待 |
