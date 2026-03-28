# 快速上手

只需 3 步，即可开始使用灵妙AI聚合网关。

## 第 1 步：注册账号

访问平台首页，点击「注册」按钮，填写用户名和密码完成注册。

详细说明请参考 [注册账号](/guide/registration)。

## 第 2 步：创建 API Key

登录后进入「令牌」页面，点击「添加令牌」：

1. 填写令牌名称（方便识别用途）
2. 选择需要使用的模型
3. 点击「提交」

系统会生成一个以 `sk-` 开头的 API Key，请妥善保存。

详细说明请参考 [创建 API Key](/guide/create-key)。

## 第 3 步：发起 API 调用

使用你的 API Key 调用接口：

```bash
curl https://api.lingmiaoai.com/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "messages": [{"role": "user", "content": "你好"}]
  }'
```

将 `sk-你的Key` 替换为上一步创建的 Key。

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 下一步

- [令牌设置说明](/guide/token-settings) — 了解令牌的高级配置
- [AI 编程工具配置](/tools/claude-code/windows) — 配置 Claude Code 等工具
