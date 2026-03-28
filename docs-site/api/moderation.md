# 审查

内容安全审查接口，检测文本是否包含不当内容。

## 请求

`POST /v1/moderations`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 否 | 模型名称 |
| input | string/array | 是 | 要审查的文本 |

## 示例请求

```bash
curl https://你的域名/v1/moderations \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "input": "要审查的文本内容"
  }'
```
