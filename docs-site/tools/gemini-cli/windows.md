# Gemini CLI — Windows 配置

## 前置要求

- Windows 10/11
- Node.js 18+（[安装指南](/env/nodejs)）
- 一个有效的 API Key（[创建 API Key](/guide/create-key)）

## 安装 Gemini CLI

打开 PowerShell，运行：

```powershell
npm install -g @anthropic-ai/claude-code
```

> 注意：Gemini CLI 的安装方式请参考 Google 官方文档，此处为示例。

## 配置中转站

### 方式一：配置文件（推荐）

创建配置目录 `%USERPROFILE%\.gemini\`（如不存在），然后创建以下两个文件：

#### .env

```bash
GOOGLE_GEMINI_BASE_URL=https://api.lingmiaoai.com
GEMINI_API_KEY=sk-你的Key
```

#### settings.json

```json
{
  "security": {
    "auth": {
      "selectedType": "gemini-api-key"
    }
  }
}
```

### 方式二：环境变量

```powershell
# 临时设置
$env:GOOGLE_GEMINI_BASE_URL = "https://api.lingmiaoai.com"
$env:GEMINI_API_KEY = "sk-你的Key"

# 永久设置（推荐）
[System.Environment]::SetEnvironmentVariable("GOOGLE_GEMINI_BASE_URL", "https://api.lingmiaoai.com", "User")
[System.Environment]::SetEnvironmentVariable("GEMINI_API_KEY", "sk-你的Key", "User")
```

::: tip 大客户专属域名
如果你是大客户用户，请将上述地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 验证

启动 Gemini CLI 后尝试对话，确认可以正常使用。

## 常见问题

- **连接超时**：检查域名是否正确，网络是否可达
- **认证失败**：确认 API Key 是否正确，是否有足够额度
