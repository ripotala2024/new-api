# 图像生成

使用 AI 模型生成图片。

## 请求

`POST /v1/images/generations`

### 参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 否 | 模型名称，如 `dall-e-3` |
| prompt | string | 是 | 图片描述 |
| n | integer | 否 | 生成数量，默认 1 |
| size | string | 否 | 图片尺寸，如 `1024x1024` |
| quality | string | 否 | 图片质量，`standard` 或 `hd` |

## 示例请求

```bash
curl https://你的域名/v1/images/generations \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "dall-e-3",
    "prompt": "一只在月光下奔跑的猫",
    "size": "1024x1024"
  }'
```
