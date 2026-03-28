# OpenCode — Windows 配置

## 前置要求

- Windows 10/11（推荐使用 WSL）
- Node.js 18+（[安装指南](/env/nodejs)）
- 一个有效的 API Key（[创建 API Key](/guide/create-key)）

## 安装 OpenCode

打开 PowerShell，运行：

```powershell
npm install -g opencode-ai
```

验证安装：

```powershell
opencode -v
```

## 配置供应商

编辑配置文件（如不存在则新建）：

- **Windows 原生**：`C:\Users\你的用户名\.config\opencode\opencode.json`
- **WSL**：`~/.config/opencode/opencode.json`

```json
{
  "$schema": "https://opencode.ai/config.json",
  "provider": {
    "lingmiao": {
      "npm": "@ai-sdk/anthropic",
      "options": {
        "apiKey": "sk-你的Key",
        "baseURL": "https://api.lingmiaoai.com/v1"
      },
      "models": {
        "claude-sonnet-4-6": {
          "name": "claude-sonnet-4-6"
        },
        "claude-opus-4-6": {
          "name": "claude-opus-4-6"
        },
        "claude-haiku-4-5": {
          "name": "claude-haiku-4-5"
        }
      }
    }
  }
}
```

::: tip 已有配置？
如果你已有其他供应商配置，只需在 `provider` 节点下添加 `lingmiao` 即可，无需替换整个文件。
:::

::: warning 注意 baseURL
OpenCode 的 `baseURL` 需要加 `/v1` 路径，与 Claude Code 的环境变量配置不同。
:::

::: tip 大客户专属域名
如果你是大客户用户，请将上述地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

::: tip 推荐使用 WSL
OpenCode 官方推荐在 Windows 上使用 WSL 以获得最佳体验。
:::

## 验证

启动 OpenCode：

```powershell
opencode
```

进入后通过 `/models` 打开模型选择菜单，找到 `lingmiao` 供应商，选择目标模型。看到正常对话即视为连接成功。

## 常见问题

- **找不到配置文件**：Windows 原生环境下路径为 `C:\Users\你的用户名\.config\opencode\opencode.json`
- **连接超时**：检查 `baseURL` 是否正确，末尾需要有 `/v1`
- **认证失败**：确认 API Key 是否正确，是否有足够额度
