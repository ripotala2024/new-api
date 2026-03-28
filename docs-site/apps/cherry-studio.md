# CherryStudio 接入

CherryStudio 是一款跨平台 AI 客户端，支持多模型对话。

## 配置步骤

1. 下载并安装 [CherryStudio](https://cherry-ai.com/)
2. 打开设置 → 模型服务商
3. 添加新的服务商，填写：
   - **名称**：灵妙AI聚合网关（自定义）
   - **API 地址**：`https://api.lingmiaoai.com`
   - **API Key**：`sk-你的Key`
4. 保存后在对话中选择对应模型即可使用

## 注意事项

- API 地址末尾不要加 `/v1`，CherryStudio 会自动拼接
- 如果模型列表为空，点击「刷新模型」按钮

::: tip 大客户专属域名
如果你是大客户用户，请将上述 API 地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::
