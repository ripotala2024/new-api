# 文本补全

单次文本补全接口，适用于文本续写场景。

## 请求

`POST /v1/completions`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称 |
| prompt | string | 是 | 输入文本 |
| max_tokens | integer | 否 | 最大输出 token 数 |
| temperature | number | 否 | 采样温度 |
| stream | boolean | 否 | 是否流式输出 |

## 示例请求

```bash
curl https://你的域名/v1/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-3.5-turbo-instruct",
    "prompt": "写一首关于春天的诗：",
    "max_tokens": 200
  }'
```

> 注意：大部分新模型已不再支持此接口，建议优先使用 [聊天补全](/api/chat)。
