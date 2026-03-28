# Claude Code — Linux 配置

## 前置要求

- Linux（Ubuntu 20.04+ / Debian 11+ / CentOS 8+ 等）
- Node.js 18+（[安装指南](/env/nodejs)）
- 一个有效的 API Key（[创建 API Key](/guide/create-key)）

## 安装 Claude Code

```bash
npm install -g @anthropic-ai/claude-code
```

## 配置中转站

### 方式一：配置文件（推荐）

编辑 `~/.claude/settings.json`（如不存在则新建）：

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.lingmiaoai.com",
    "ANTHROPIC_API_KEY": "sk-你的Key"
  }
}
```

### 方式二：环境变量

在 `~/.bashrc`（或 `~/.zshrc`）中添加：

```bash
export ANTHROPIC_BASE_URL="https://api.lingmiaoai.com"
export ANTHROPIC_API_KEY="sk-你的Key"
```

保存后执行 `source ~/.bashrc` 使配置生效。

::: tip 大客户专属域名
如果你是大客户用户，请将上述地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 验证

```bash
claude --version
```

如果正常输出版本号，说明安装成功。启动 Claude Code 后尝试对话，确认可以正常使用。

## 常见问题

- **连接超时**：检查域名是否正确，网络是否可达
- **认证失败**：确认 API Key 是否正确，是否有足够额度
