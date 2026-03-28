# Claude Code 国内使用指南

Claude Code 在国内直接启动时会因地区限制无法完成初始化。本文介绍如何绕过该限制，配合本平台正常使用。

## 问题现象

在国内网络环境下首次运行 `claude` 命令，会卡在初始化界面或提示地区不可用。

## 解决方法

### 第一步：跳过初始化

编辑或新建 `.claude.json` 文件（注意是用户主目录下，不是 `.claude` 文件夹内）：

| 平台 | 文件路径 |
|------|----------|
| macOS / Linux | `~/.claude.json` |
| Windows | `C:\Users\{用户名}\.claude.json` |

写入以下内容：

```json
{
  "hasCompletedOnboarding": true
}
```

这会让 Claude Code 认为已完成初始化引导，跳过地区检查。

### 第二步：配置 API 中转

编辑或新建 `settings.json`：

| 平台 | 文件路径 |
|------|----------|
| macOS / Linux | `~/.claude/settings.json` |
| Windows | `%USERPROFILE%\.claude\settings.json` |

写入以下内容：

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.lingmiaoai.com",
    "ANTHROPIC_API_KEY": "sk-你的Key",
    "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1"
  }
}
```

::: info 配置说明
- `ANTHROPIC_BASE_URL`：指向本平台的 API 地址
- `ANTHROPIC_API_KEY`：你的 API Key（[创建 API Key](/guide/create-key)）
- `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`：禁用非必要的网络请求，避免因连接 Anthropic 官方服务器导致的超时或报错
:::

### 第三步：验证

进入任意项目目录，运行：

```bash
claude
```

如果出现 `Yes, I trust this folder` 的提示，选择信任后即可正常对话，说明配置成功。

::: tip 大客户专属域名
如果你是大客户用户，请使用分配给你的专属域名替换上述地址，详情请参阅[大客户专属服务](/guide/enterprise)。
:::

## 常见问题

### 仍然卡在初始化？

确认 `.claude.json` 文件位置正确——是在用户主目录下（`~/`），不是 `~/.claude/` 文件夹内。

### 连接超时？

1. 检查 `ANTHROPIC_BASE_URL` 是否正确
2. 确认已设置 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` 为 `1`
3. 检查网络是否能访问 `api.lingmiaoai.com`

### 提示认证失败？

确认 API Key 正确且有足够额度。可在[控制台](https://api.lingmiaoai.com)查看余额。
