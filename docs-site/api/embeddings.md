# 嵌入

将文本转换为向量表示，用于语义搜索、文本分类等场景。

## 请求

`POST /v1/embeddings`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称，如 `text-embedding-3-small` |
| input | string/array | 是 | 输入文本或文本数组 |
| encoding_format | string | 否 | 输出格式，`float` 或 `base64` |

## 示例请求

```bash
curl https://你的域名/v1/embeddings \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "text-embedding-3-small",
    "input": "你好世界"
  }'
```
