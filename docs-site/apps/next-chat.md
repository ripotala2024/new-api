# NextChat 接入

NextChat（ChatGPT Next Web）是一款流行的开源 AI 对话客户端。

## 配置步骤

1. 访问 NextChat 应用（自部署或在线版）
2. 点击左下角「设置」
3. 在「自定义接口」中填写：
   - **接口地址**：`https://api.lingmiaoai.com`
   - **API Key**：`sk-你的Key`
4. 选择模型后即可开始对话

## 注意事项

- 接口地址末尾不要加 `/v1`
- 如需使用非 OpenAI 模型，在「自定义模型名」中手动输入模型名称

::: tip 大客户专属域名
如果你是大客户用户，请将上述接口地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::
