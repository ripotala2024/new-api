# Codex — Linux 配置

## 前置要求

- Linux（Ubuntu 20.04+ / Debian 11+ / CentOS 8+ 等）
- Node.js 22+（[安装指南](/env/nodejs)）
- 一个有效的 API Key（[创建 API Key](/guide/create-key)）

## 安装 Codex

```bash
npm install -g @openai/codex
```

## 配置中转站

### 方式一：配置文件（推荐）

创建配置目录（如不存在）：

```bash
mkdir -p ~/.codex
```

然后创建以下两个文件：

#### ~/.codex/config.toml

```toml
model = "o3"
model_provider = "lingmiao"

[model_providers.lingmiao]
name = "OpenAI"
base_url = "https://api.lingmiaoai.com/v1"
wire_api = "responses"
```

#### ~/.codex/auth.json

```json
{
  "OPENAI_API_KEY": "sk-你的Key"
}
```

### 方式二：环境变量

在 `~/.bashrc` 中添加：

```bash
export OPENAI_BASE_URL="https://api.lingmiaoai.com/v1"
export OPENAI_API_KEY="sk-你的Key"
```

保存后执行 `source ~/.bashrc` 使配置生效。

::: tip 大客户专属域名
如果你是大客户用户，请将上述地址替换为分配给你的专属域名，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 验证

```bash
codex --version
```

## 常见问题

- **连接超时**：检查域名是否正确，注意 URL 末尾需要 `/v1`
- **认证失败**：确认 API Key 是否正确，是否有足够额度
