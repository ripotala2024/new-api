# Codex — VSCode 插件配置

## 前置要求

- VSCode 1.96+
- 一个有效的 API Key（[创建 API Key](/guide/create-key)）

## 安装插件

1. 打开 VSCode
2. 进入扩展面板（`Ctrl+Shift+X` / `Cmd+Shift+X`）
3. 搜索 `Codex`，找到 OpenAI 官方发布的插件
4. 点击「安装」

## 配置中转站

### 方式一：配置文件（推荐）

Codex VSCode 插件会读取用户目录下的 `~/.codex/` 配置。

创建以下两个文件：

::: code-group

```toml [config.toml]
model = "o3"
model_provider = "lingmiao"

[model_providers.lingmiao]
name = "OpenAI"
base_url = "https://api.lingmiaoai.com/v1"
wire_api = "responses"
```

```json [auth.json]
{
  "OPENAI_API_KEY": "sk-你的Key"
}
```

:::

文件路径：

| 平台 | config.toml | auth.json |
|------|-------------|-----------|
| macOS / Linux | `~/.codex/config.toml` | `~/.codex/auth.json` |
| Windows | `%USERPROFILE%\.codex\config.toml` | `%USERPROFILE%\.codex\auth.json` |

### 方式二：VSCode Settings

直接编辑 VSCode 的 `settings.json`：

```json
{
  "codex.baseUrl": "https://api.lingmiaoai.com/v1",
  "codex.apiKey": "sk-你的Key"
}
```

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 使用

配置完成后，在 VSCode 中通过以下方式启动 Codex：

- 快捷键 `Ctrl+Shift+P` / `Cmd+Shift+P`，输入 `Codex`
- 或点击侧边栏的 Codex 图标

## 常见问题

- **插件无响应**：确认配置后已重启 VSCode
- **认证失败**：检查 API Key 是否正确，确认有足够额度
- **连接超时**：检查 URL 是否正确（注意末尾需要 `/v1`），网络是否可达
