# 语音

文本转语音接口。

## 文本转语音

`POST /v1/audio/speech`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称，如 `tts-1` |
| input | string | 是 | 要转换的文本 |
| voice | string | 是 | 语音类型，如 `alloy`、`echo`、`nova` 等 |
| response_format | string | 否 | 输出格式，默认 `mp3` |
| speed | number | 否 | 语速，0.25-4.0，默认 1.0 |

## 示例请求

```bash
curl https://你的域名/v1/audio/speech \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "tts-1",
    "input": "你好，欢迎使用 New API",
    "voice": "alloy"
  }' \
  --output speech.mp3
```
