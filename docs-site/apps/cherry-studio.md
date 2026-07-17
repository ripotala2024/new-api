# CherryStudio 接入

Cherry Studio 是面向专业人群打造的高性能桌面 AI 客户端，集成了 30+ 行业智能助手，能够满足各种工作场景的需求，可以有效优化工作流程、显著提升作业效率。

- 官网地址：<https://cherry-ai.com/>
- 下载地址：<https://cherry-ai.com/download>
- 官方文档：<https://docs.cherry-ai.com>

## 参数说明

| 参数 | 填写内容 |
| --- | --- |
| 提供商类型 | 选择支持的类型（OpenAI 兼容） |
| API 密钥 | 在 __SITE_NAME__ 平台获取的 API Key |
| API 地址 | `__API_BASE_URL__` |

## 配置步骤

### 1. 从 __SITE_NAME__ 复制 API Key

在 __SITE_NAME__ 后台创建并复制你的 API Key。

![从 NewAPI 复制 API Key](/images/cherry-studio/01-copy-api-key.png)

### 2. 添加提供商

打开 Cherry Studio 设置 → 模型服务商，添加新的提供商，填写名称、API 地址与 API Key。

![添加提供商](/images/cherry-studio/02-add-provider.png)

### 3. 添加模型

在该提供商下添加需要使用的模型。

![添加模型](/images/cherry-studio/03-add-model.png)

### 4. 返回聊天页面

配置完成后返回聊天页面。

![返回聊天页面](/images/cherry-studio/04-chat-page.png)

### 5. 切换到 __SITE_NAME__ 模型

在对话中将模型切换为刚刚添加的 __SITE_NAME__ 模型即可开始使用。

![切换到 NewAPI 模型](/images/cherry-studio/05-switch-model.png)

## 在 Cherry Studio 中画图

### 1. 添加支持绘图的模型

先在模型服务商中添加一个支持绘图的模型。

![添加支持绘图的模型](/images/cherry-studio/06-add-draw-model.png)

### 2. 绘图

在对话中选择绘图模型，输入提示词即可生成图片。

![绘图](/images/cherry-studio/07-draw.png)

## 注意事项

- API 地址末尾不要加 `/v1`，Cherry Studio 会自动拼接
- 如果模型列表为空，点击「刷新模型」按钮

::: tip 大客户专属域名
如果你是大客户用户，请将上述 API 地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::
