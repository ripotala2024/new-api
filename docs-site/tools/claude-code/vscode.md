# Claude Code — VSCode 插件配置

## 前置要求

- VSCode 1.96+
- 一个有效的 API Key（[创建 API Key](/guide/create-key)）

## 安装插件

1. 打开 VSCode
2. 进入扩展面板（`Ctrl+Shift+X` / `Cmd+Shift+X`）
3. 搜索 `Claude Code`，找到 Anthropic 官方发布的插件
4. 点击「安装」

## 配置中转站

### 方式一：settings.json 配置文件（推荐）

Claude Code VSCode 插件会读取用户目录下的 `~/.claude/settings.json` 配置。

编辑该文件（如不存在则新建）：

::: code-group

```json [macOS / Linux]
// ~/.claude/settings.json
{
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.lingmiaoai.com",
    "ANTHROPIC_API_KEY": "sk-你的Key"
  }
}
```

```json [Windows]
// %USERPROFILE%\.claude\settings.json
{
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.lingmiaoai.com",
    "ANTHROPIC_API_KEY": "sk-你的Key"
  }
}
```

:::

配置完成后重启 VSCode 即可生效。

### 方式二：VSCode Settings

1. 打开 VSCode 设置（`Ctrl+,` / `Cmd+,`）
2. 搜索 `claude code`
3. 找到 `Claude Code: Env` 相关配置项
4. 添加以下环境变量：

| 变量名 | 值 |
|--------|-----|
| `ANTHROPIC_BASE_URL` | `https://api.lingmiaoai.com` |
| `ANTHROPIC_API_KEY` | `sk-你的Key` |

或者直接编辑 VSCode 的 `settings.json`：

```json
{
  "claude-code.env": {
    "ANTHROPIC_BASE_URL": "https://api.lingmiaoai.com",
    "ANTHROPIC_API_KEY": "sk-你的Key"
  }
}
```

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 使用

配置完成后，在 VSCode 中通过以下方式启动 Claude Code：

- 快捷键 `Ctrl+Shift+P` / `Cmd+Shift+P`，输入 `Claude Code`
- 或点击侧边栏的 Claude Code 图标

## 常见问题

- **插件无响应**：确认配置后已重启 VSCode
- **认证失败**：检查 API Key 是否正确，确认有足够额度
- **连接超时**：检查 `ANTHROPIC_BASE_URL` 是否正确，网络是否可达
