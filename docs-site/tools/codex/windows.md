# Codex — Windows 配置

## 前置要求

- Windows 10/11
- Node.js 22+（[安装指南](/env/nodejs)）
- 一个有效的 API Key（[创建 API Key](/guide/create-key)）

## 安装 Codex

打开 PowerShell，运行：

```powershell
npm install -g @openai/codex
```

## 配置中转站

### 方式一：配置文件（推荐）

编辑 `%USERPROFILE%\.codex\config.toml`（如不存在则新建）：

```toml
api_key = "sk-你的Key"
base_url = "https://api.lingmiaoai.com/v1"
```

### 方式二：环境变量

```powershell
# 临时设置
$env:OPENAI_BASE_URL = "https://api.lingmiaoai.com/v1"
$env:OPENAI_API_KEY = "sk-你的Key"

# 永久设置（推荐）
[System.Environment]::SetEnvironmentVariable("OPENAI_BASE_URL", "https://api.lingmiaoai.com/v1", "User")
[System.Environment]::SetEnvironmentVariable("OPENAI_API_KEY", "sk-你的Key", "User")
```

::: tip 大客户专属域名
如果你是大客户用户，请将上述地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 验证

```powershell
codex --version
```

## 常见问题

- **连接超时**：检查域名是否正确，注意 URL 末尾需要 `/v1`
- **认证失败**：确认 API Key 是否正确，是否有足够额度
