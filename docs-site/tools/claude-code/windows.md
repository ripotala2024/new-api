# Claude Code — Windows 配置

## 前置要求

- Windows 10/11
- Node.js 18+（[安装指南](/env/nodejs)）
- 一个有效的 API Key（[创建 API Key](/guide/create-key)）

## 安装 Claude Code

打开 PowerShell，运行：

```powershell
npm install -g @anthropic-ai/claude-code
```

## 配置中转站

### 方式一：配置文件（推荐）

编辑 `%USERPROFILE%\.claude\settings.json`（如不存在则新建）：

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.lingmiaoai.com",
    "ANTHROPIC_API_KEY": "sk-你的Key"
  }
}
```

### 方式二：环境变量

设置环境变量，将请求指向本平台：

```powershell
# 临时设置（当前会话有效）
$env:ANTHROPIC_BASE_URL = "https://api.lingmiaoai.com"
$env:ANTHROPIC_API_KEY = "sk-你的Key"

# 永久设置（推荐）
[System.Environment]::SetEnvironmentVariable("ANTHROPIC_BASE_URL", "https://api.lingmiaoai.com", "User")
[System.Environment]::SetEnvironmentVariable("ANTHROPIC_API_KEY", "sk-你的Key", "User")
```

::: tip 大客户专属域名
如果你是大客户用户，请将上述地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 验证

```powershell
claude --version
```

如果正常输出版本号，说明安装成功。启动 Claude Code 后尝试对话，确认可以正常使用。

## 常见问题

- **连接超时**：检查域名是否正确，网络是否可达
- **认证失败**：确认 API Key 是否正确，是否有足够额度
