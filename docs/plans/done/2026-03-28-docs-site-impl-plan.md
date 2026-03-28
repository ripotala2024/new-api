# VitePress 文档站实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在 new-api 项目中创建独立的 VitePress 文档站，面向普通用户提供使用指南和工具配置教程。

**Architecture:** 在项目根目录新建 `docs-site/` 目录，使用 VitePress v1.x + Bun 构建纯静态站点。独立 Docker 容器部署（Nginx 托管），集成到现有的 docker-compose、manage.sh、makefile 和 K3s/K3d 部署体系。

**Tech Stack:** VitePress v1.x, Bun, Nginx, Docker

**Design Doc:** `docs/plans/2026-03-28-docs-site-design.md`

---

## Task 1: 初始化 VitePress 项目

**Files:**
- Create: `docs-site/package.json`
- Create: `docs-site/tsconfig.json`
- Create: `docs-site/.gitignore`

**Step 1: 创建 package.json**

```json
{
  "name": "new-api-docs",
  "version": "1.0.0",
  "private": true,
  "type": "module",
  "scripts": {
    "dev": "vitepress dev",
    "build": "vitepress build",
    "preview": "vitepress preview"
  },
  "devDependencies": {
    "vitepress": "^1.6.4"
  }
}
```

**Step 2: 创建 tsconfig.json**

```json
{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "strict": true,
    "jsx": "preserve"
  },
  "include": [".vitepress/**/*.ts"]
}
```

**Step 3: 创建 .gitignore**

```
node_modules/
.vitepress/cache/
.vitepress/dist/
```

**Step 4: 安装依赖**

Run: `cd docs-site && bun install`
Expected: 成功安装 vitepress 及其依赖，生成 bun.lock

**Step 5: Commit**

```bash
git add docs-site/package.json docs-site/tsconfig.json docs-site/.gitignore docs-site/bun.lock
git commit -m "feat(docs): init VitePress project with Bun"
```

---

## Task 2: VitePress 主配置

**Files:**
- Create: `docs-site/.vitepress/config.ts`
- Create: `docs-site/.vitepress/theme/index.ts`

**Step 1: 创建主配置 config.ts**

```ts
import { defineConfig } from 'vitepress'

export default defineConfig({
  lang: 'zh-CN',
  title: 'New API 文档',
  description: 'AI API 网关使用指南',
  head: [['link', { rel: 'icon', href: '/favicon.ico' }]],

  locales: {
    root: {
      label: '简体中文',
      lang: 'zh-CN',
    },
    // en: {
    //   label: 'English',
    //   lang: 'en-US',
    //   link: '/en/',
    // },
  },

  themeConfig: {
    logo: '/logo.svg',

    nav: [
      { text: '首页', link: '/' },
      { text: '使用指南', link: '/guide/welcome' },
      { text: '工具配置', link: '/tools/claude-code/windows' },
      { text: 'API 文档', link: '/api/overview' },
      { text: 'FAQ', link: '/faq/common-errors' },
    ],

    sidebar: [
      {
        text: '快速开始',
        collapsed: false,
        items: [
          { text: '欢迎使用', link: '/guide/welcome' },
          { text: '什么是 API 中转站', link: '/guide/what-is-relay' },
          { text: '快速上手', link: '/guide/quickstart' },
        ],
      },
      {
        text: '使用指南',
        collapsed: false,
        items: [
          { text: '注册账号', link: '/guide/registration' },
          { text: '创建 API Key', link: '/guide/create-key' },
          { text: '令牌设置说明', link: '/guide/token-settings' },
          { text: '充值与额度', link: '/guide/recharge' },
        ],
      },
      {
        text: 'AI 编程工具配置',
        collapsed: false,
        items: [
          {
            text: 'Claude Code',
            collapsed: true,
            items: [
              { text: 'Windows', link: '/tools/claude-code/windows' },
              { text: 'macOS', link: '/tools/claude-code/macos' },
              { text: 'Linux', link: '/tools/claude-code/linux' },
            ],
          },
          {
            text: 'Codex',
            collapsed: true,
            items: [
              { text: 'Windows', link: '/tools/codex/windows' },
              { text: 'macOS', link: '/tools/codex/macos' },
              { text: 'Linux', link: '/tools/codex/linux' },
            ],
          },
          {
            text: 'Gemini CLI',
            collapsed: true,
            items: [
              { text: 'Windows', link: '/tools/gemini-cli/windows' },
              { text: 'macOS', link: '/tools/gemini-cli/macos' },
              { text: 'Linux', link: '/tools/gemini-cli/linux' },
            ],
          },
        ],
      },
      {
        text: 'API 接口文档',
        collapsed: true,
        items: [
          { text: '接口概览', link: '/api/overview' },
          { text: '聊天补全', link: '/api/chat' },
          { text: '文本补全', link: '/api/completions' },
          { text: '图像生成', link: '/api/images' },
          { text: '语音', link: '/api/audio' },
          { text: '嵌入', link: '/api/embeddings' },
          { text: '审查', link: '/api/moderation' },
        ],
      },
      {
        text: '第三方应用接入',
        collapsed: true,
        items: [
          { text: 'CherryStudio', link: '/apps/cherry-studio' },
          { text: 'NextChat', link: '/apps/next-chat' },
          { text: 'Lobe Chat', link: '/apps/lobe-chat' },
        ],
      },
      {
        text: '环境安装指南',
        collapsed: true,
        items: [
          { text: 'Node.js 安装', link: '/env/nodejs' },
          { text: 'Python 环境配置', link: '/env/python' },
        ],
      },
      {
        text: '常见问题',
        collapsed: true,
        items: [
          { text: '常见报错与排查', link: '/faq/common-errors' },
          { text: '疑难杂症', link: '/faq/troubleshooting' },
        ],
      },
    ],

    outline: { level: [2, 3], label: '本页目录' },

    search: {
      provider: 'local',
      options: {
        translations: {
          button: { buttonText: '搜索文档', buttonAriaLabel: '搜索文档' },
          modal: {
            noResultsText: '无法找到相关结果',
            resetButtonTitle: '清除查询条件',
            footer: { selectText: '选择', navigateText: '切换' },
          },
        },
      },
    },

    docFooter: { prev: '上一页', next: '下一页' },
    lastUpdatedText: '最后更新',
    returnToTopLabel: '返回顶部',
    darkModeSwitchLabel: '外观',
    sidebarMenuLabel: '菜单',

    footer: {
      message: 'AI API Gateway Documentation',
      copyright: `Copyright © ${new Date().getFullYear()}`,
    },
  },
})
```

**Step 2: 创建主题入口 theme/index.ts**

```ts
import DefaultTheme from 'vitepress/theme'
import type { Theme } from 'vitepress'

export default {
  extends: DefaultTheme,
} satisfies Theme
```

**Step 3: 验证配置**

Run: `cd docs-site && bun run dev`
Expected: VitePress 开发服务器启动，无报错（此时还没有 index.md，会显示 404，正常）
手动 Ctrl+C 停止

**Step 4: Commit**

```bash
git add docs-site/.vitepress/
git commit -m "feat(docs): add VitePress config with sidebar, nav, search, i18n"
```

---

## Task 3: 首页与静态资源

**Files:**
- Create: `docs-site/index.md`
- Create: `docs-site/public/favicon.ico` (从 `web/public/` 复制)
- Create: `docs-site/public/logo.svg` (从 `web/public/` 复制)
- Create: `docs-site/public/images/` (空目录占位)

**Step 1: 创建首页 index.md**

```markdown
---
layout: home

hero:
  name: New API
  text: AI API 网关使用指南
  tagline: 聚合 40+ AI 模型，兼容 OpenAI API 格式，一个 Key 畅享所有模型
  actions:
    - theme: brand
      text: 快速开始
      link: /guide/quickstart
    - theme: alt
      text: API 文档
      link: /api/overview

features:
  - icon: 🤖
    title: 40+ 模型支持
    details: 支持 OpenAI、Claude、Gemini、DeepSeek 等主流 AI 模型，统一接入
  - icon: 🔌
    title: 兼容 OpenAI 格式
    details: 完全兼容 OpenAI API 格式，现有代码零改动即可切换
  - icon: 🛠️
    title: 多种 AI 工具接入
    details: 支持 Claude Code、Codex、Gemini CLI 等 AI 编程工具直接配置使用
  - icon: 💰
    title: 按量计费
    details: 灵活透明的计费方式，用多少付多少，无月费无绑定
---
```

**Step 2: 复制静态资源**

```bash
# 从主应用复制 logo 和 favicon（如果存在）
cp web/public/favicon.ico docs-site/public/favicon.ico 2>/dev/null || echo "需要手动添加 favicon"
cp web/public/logo.svg docs-site/public/logo.svg 2>/dev/null || echo "需要手动添加 logo"
mkdir -p docs-site/public/images
```

**Step 3: 验证首页**

Run: `cd docs-site && bun run dev`
Expected: 浏览器打开可看到 Hero 布局首页，包含标题、描述、按钮和 4 个特性卡片
手动 Ctrl+C 停止

**Step 4: Commit**

```bash
git add docs-site/index.md docs-site/public/
git commit -m "feat(docs): add homepage with hero layout and static assets"
```

---

## Task 4: 快速开始 & 使用指南文档

**Files:**
- Create: `docs-site/guide/welcome.md`
- Create: `docs-site/guide/what-is-relay.md`
- Create: `docs-site/guide/quickstart.md`
- Create: `docs-site/guide/registration.md`
- Create: `docs-site/guide/create-key.md`
- Create: `docs-site/guide/token-settings.md`
- Create: `docs-site/guide/recharge.md`

**Step 1: 创建 guide/welcome.md**

```markdown
# 欢迎使用

欢迎使用 New API —— 一站式 AI API 网关服务。

本文档将帮助你快速了解如何使用本站提供的 API 服务，包括：

- 注册账号并获取 API Key
- 配置 Claude Code、Codex、Gemini CLI 等 AI 编程工具
- 调用兼容 OpenAI 格式的 API 接口
- 接入 CherryStudio、NextChat 等第三方客户端

## 适用人群

- 需要使用 AI API 的开发者
- 使用 AI 编程工具（Claude Code、Codex 等）的用户
- 希望通过第三方客户端调用 AI 模型的用户

## 快速导航

- [快速上手](/guide/quickstart) — 3 分钟完成注册到调用
- [AI 工具配置](/tools/claude-code/windows) — 配置你的 AI 编程工具
- [API 文档](/api/overview) — 查看完整的 API 接口说明
```

**Step 2: 创建 guide/what-is-relay.md**

```markdown
# 什么是 API 中转站

## 简介

API 中转站（API Relay/Proxy）是一个 AI API 聚合网关，它将多个 AI 模型提供商的 API 统一到一个入口，让你只需一个 API Key 就能访问所有支持的模型。

## 工作原理

```
你的应用/工具 → New API（中转站）→ OpenAI / Claude / Gemini / ...
```

1. 你向 New API 发送请求（兼容 OpenAI 格式）
2. New API 根据你选择的模型，将请求转发到对应的上游提供商
3. 上游返回结果，New API 将结果返回给你

## 为什么使用中转站

- **统一接口**：所有模型使用相同的 API 格式，无需适配不同提供商
- **一个 Key**：不需要分别注册各家 API，一个 Key 搞定
- **按量计费**：用多少付多少，无需预付大额费用
- **稳定可靠**：内置负载均衡和故障转移，保障服务可用性
```

**Step 3: 创建 guide/quickstart.md**

```markdown
# 快速上手

本指南帮助你在 3 分钟内完成从注册到第一次 API 调用。

## 第一步：注册账号

访问本站首页，点击「注册」按钮，填写信息完成注册。

## 第二步：创建 API Key

1. 登录后进入「令牌」页面
2. 点击「添加令牌」
3. 填写令牌名称，点击「提交」
4. 复制生成的 API Key（以 `sk-` 开头）

::: warning 注意
API Key 只会显示一次，请妥善保存。如果丢失，需要重新创建。
:::

## 第三步：调用 API

使用你的 API Key 发起请求：

```bash
curl -X POST https://你的域名/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "messages": [
      {"role": "user", "content": "你好"}
    ]
  }'
```

## 下一步

- [配置 Claude Code](/tools/claude-code/windows) — 在 AI 编程工具中使用
- [API 接口文档](/api/overview) — 查看完整的接口说明
- [第三方应用接入](/apps/cherry-studio) — 在客户端中使用
```

**Step 4: 创建剩余使用指南页面（骨架）**

创建 `guide/registration.md`、`guide/create-key.md`、`guide/token-settings.md`、`guide/recharge.md`，每个文件包含标题和基本结构占位：

```markdown
# 注册账号

::: tip 提示
本页内容待完善，欢迎贡献。
:::

## 注册流程

<!-- TODO: 补充详细注册步骤和截图 -->

## 注意事项

<!-- TODO: 补充注意事项 -->
```

其他三个文件同理，分别用对应标题（创建 API Key / 令牌设置说明 / 充值与额度）。

**Step 5: 验证**

Run: `cd docs-site && bun run dev`
Expected: 侧边栏「快速开始」和「使用指南」分组下所有链接可点击，页面正常渲染

**Step 6: Commit**

```bash
git add docs-site/guide/
git commit -m "feat(docs): add quick start and user guide pages"
```

---

## Task 5: AI 编程工具配置教程

**Files:**
- Create: `docs-site/tools/claude-code/windows.md`
- Create: `docs-site/tools/claude-code/macos.md`
- Create: `docs-site/tools/claude-code/linux.md`
- Create: `docs-site/tools/codex/windows.md`
- Create: `docs-site/tools/codex/macos.md`
- Create: `docs-site/tools/codex/linux.md`
- Create: `docs-site/tools/gemini-cli/windows.md`
- Create: `docs-site/tools/gemini-cli/macos.md`
- Create: `docs-site/tools/gemini-cli/linux.md`

**Step 1: 创建 tools/claude-code/windows.md（完整示例）**

```markdown
# Claude Code — Windows 配置

## 前置要求

- Windows 10/11
- [Node.js 18+](/env/nodejs)（用于安装 Claude Code）
- 本站 API Key（[如何获取](/guide/create-key)）

## 安装 Claude Code

```powershell
npm install -g @anthropic-ai/claude-code
```

## 配置中转站

设置环境变量，将 Claude Code 指向本站 API：

```powershell
# PowerShell（当前会话）
$env:ANTHROPIC_BASE_URL = "https://你的域名"
$env:ANTHROPIC_API_KEY = "sk-你的Key"

# 永久设置（推荐）
[System.Environment]::SetEnvironmentVariable("ANTHROPIC_BASE_URL", "https://你的域名", "User")
[System.Environment]::SetEnvironmentVariable("ANTHROPIC_API_KEY", "sk-你的Key", "User")
```

## 验证

```powershell
claude --version
```

如果正常输出版本号，说明安装成功。启动 Claude Code 后尝试对话，确认可以正常使用。

## 常见问题

- **连接超时**：检查域名是否正确，网络是否可达
- **认证失败**：确认 API Key 是否正确，是否有足够额度
```

**Step 2: 创建其他工具页面（骨架）**

为 `claude-code/macos.md`、`claude-code/linux.md` 以及 `codex/`、`gemini-cli/` 下的 9 个文件创建骨架，结构与 windows.md 类似，包含：前置要求、安装、配置中转站、验证、常见问题。

每个文件的安装命令和环境变量设置根据 OS 和工具不同而调整：
- macOS/Linux 用 `export` 设置环境变量
- Codex 用 `OPENAI_BASE_URL` 和 `OPENAI_API_KEY`
- Gemini CLI 用对应的 Gemini 环境变量

**Step 3: 验证**

Run: `cd docs-site && bun run dev`
Expected: 侧边栏「AI 编程工具配置」分组下所有链接可点击

**Step 4: Commit**

```bash
git add docs-site/tools/
git commit -m "feat(docs): add AI tool configuration guides"
```

---

## Task 6: API 接口文档

**Files:**
- Create: `docs-site/api/overview.md`
- Create: `docs-site/api/chat.md`
- Create: `docs-site/api/completions.md`
- Create: `docs-site/api/images.md`
- Create: `docs-site/api/audio.md`
- Create: `docs-site/api/embeddings.md`
- Create: `docs-site/api/moderation.md`

**Step 1: 创建 api/overview.md**

```markdown
# API 接口概览

本站 API 完全兼容 OpenAI API 格式。如果你已经在使用 OpenAI SDK，只需修改 `base_url` 和 `api_key` 即可切换到本站。

## Base URL

```
https://你的域名/v1
```

## 认证方式

所有请求需要在 Header 中携带 API Key：

```
Authorization: Bearer sk-你的Key
```

## 支持的接口

| 接口 | 路径 | 说明 |
|------|------|------|
| [聊天补全](/api/chat) | `POST /v1/chat/completions` | 最常用的对话接口 |
| [文本补全](/api/completions) | `POST /v1/completions` | 传统文本补全 |
| [图像生成](/api/images) | `POST /v1/images/generations` | AI 生图 |
| [语音](/api/audio) | `POST /v1/audio/transcriptions` | 语音转文字 |
| [嵌入](/api/embeddings) | `POST /v1/embeddings` | 文本向量化 |
| [审查](/api/moderation) | `POST /v1/moderations` | 内容审查 |

## SDK 示例

### Python

```python
from openai import OpenAI

client = OpenAI(
    api_key="sk-你的Key",
    base_url="https://你的域名/v1"
)

response = client.chat.completions.create(
    model="gpt-4o",
    messages=[{"role": "user", "content": "你好"}]
)
print(response.choices[0].message.content)
```

### Node.js

```javascript
import OpenAI from 'openai'

const client = new OpenAI({
  apiKey: 'sk-你的Key',
  baseURL: 'https://你的域名/v1',
})

const response = await client.chat.completions.create({
  model: 'gpt-4o',
  messages: [{ role: 'user', content: '你好' }],
})
console.log(response.choices[0].message.content)
```
```

**Step 2: 创建 api/chat.md（完整示例）**

```markdown
# 聊天补全

对话补全接口，最常用的 AI 对话接口，兼容 OpenAI Chat Completions API。

## 请求

```
POST /v1/chat/completions
```

### 请求参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| model | string | 是 | 模型名称，如 `gpt-4o`、`claude-sonnet-4-20250514` |
| messages | array | 是 | 消息列表 |
| stream | boolean | 否 | 是否流式输出，默认 `false` |
| temperature | number | 否 | 采样温度，0-2，默认 1 |
| max_tokens | integer | 否 | 最大输出 token 数 |

### 消息格式

```json
{
  "role": "user",
  "content": "你好"
}
```

`role` 可选值：`system`、`user`、`assistant`

## 示例请求

```bash
curl -X POST https://你的域名/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-你的Key" \
  -d '{
    "model": "gpt-4o",
    "messages": [
      {"role": "system", "content": "你是一个有帮助的助手"},
      {"role": "user", "content": "你好"}
    ],
    "stream": false
  }'
```

## 示例响应

```json
{
  "id": "chatcmpl-xxx",
  "object": "chat.completion",
  "created": 1234567890,
  "model": "gpt-4o",
  "choices": [
    {
      "index": 0,
      "message": {
        "role": "assistant",
        "content": "你好！有什么可以帮助你的吗？"
      },
      "finish_reason": "stop"
    }
  ],
  "usage": {
    "prompt_tokens": 20,
    "completion_tokens": 10,
    "total_tokens": 30
  }
}
```

## 流式输出

设置 `stream: true` 启用 SSE 流式输出，响应格式为 `text/event-stream`。
```

**Step 3: 创建剩余 API 页面（骨架）**

为 `completions.md`、`images.md`、`audio.md`、`embeddings.md`、`moderation.md` 创建骨架，每个包含：接口说明、请求参数表、示例请求、示例响应。

**Step 4: Commit**

```bash
git add docs-site/api/
git commit -m "feat(docs): add API reference documentation"
```

---

## Task 7: 第三方应用、环境安装、FAQ

**Files:**
- Create: `docs-site/apps/cherry-studio.md`
- Create: `docs-site/apps/next-chat.md`
- Create: `docs-site/apps/lobe-chat.md`
- Create: `docs-site/env/nodejs.md`
- Create: `docs-site/env/python.md`
- Create: `docs-site/faq/common-errors.md`
- Create: `docs-site/faq/troubleshooting.md`

**Step 1: 创建 apps/cherry-studio.md（完整示例）**

```markdown
# CherryStudio 接入

CherryStudio 是一款跨平台 AI 客户端，支持多模型对话。

## 配置步骤

1. 下载并安装 [CherryStudio](https://cherry-ai.com/)
2. 打开设置 → 模型服务商
3. 添加新的服务商，填写：
   - **名称**：New API（自定义）
   - **API 地址**：`https://你的域名`
   - **API Key**：`sk-你的Key`
4. 保存后在对话中选择对应模型即可使用

## 注意事项

- API 地址末尾不要加 `/v1`，CherryStudio 会自动拼接
- 如果模型列表为空，点击「刷新模型」按钮
```

**Step 2: 创建其他第三方应用页面（骨架）**

`next-chat.md` 和 `lobe-chat.md` 结构类似，包含：简介、配置步骤、注意事项。

**Step 3: 创建 env/nodejs.md**

```markdown
# Node.js 安装

部分 AI 编程工具（如 Claude Code）需要 Node.js 环境。

## Windows

1. 访问 [Node.js 官网](https://nodejs.org/) 下载 LTS 版本
2. 运行安装程序，一路 Next 即可
3. 打开 PowerShell 验证：

```powershell
node --version
npm --version
```

## macOS

推荐使用 Homebrew：

```bash
brew install node
```

或使用 nvm：

```bash
curl -o- https://raw.githubusercontent.com/nvm-sh/nvm/v0.40.0/install.sh | bash
nvm install --lts
```

## Linux

```bash
# Ubuntu/Debian
curl -fsSL https://deb.nodesource.com/setup_lts.x | sudo -E bash -
sudo apt-get install -y nodejs

# 或使用 nvm（推荐）
curl -o- https://raw.githubusercontent.com/nvm-sh/nvm/v0.40.0/install.sh | bash
nvm install --lts
```
```

**Step 4: 创建 env/python.md（骨架）**

**Step 5: 创建 faq/common-errors.md**

```markdown
# 常见报错与排查

## 401 Unauthorized

**原因**：API Key 无效或未提供

**排查**：
- 检查请求 Header 中是否包含 `Authorization: Bearer sk-xxx`
- 确认 Key 是否正确复制（注意前后空格）
- 确认 Key 是否已被禁用

## 429 Too Many Requests

**原因**：请求频率超限

**排查**：
- 检查令牌的速率限制设置
- 降低请求频率，添加重试逻辑

## 502 Bad Gateway

**原因**：上游服务暂时不可用

**排查**：
- 稍后重试
- 尝试切换其他模型
- 检查本站公告是否有维护通知

## 模型不存在

**原因**：请求的模型名称不正确或未开放

**排查**：
- 调用 `GET /v1/models` 查看可用模型列表
- 检查模型名称拼写
```

**Step 6: 创建 faq/troubleshooting.md（骨架）**

**Step 7: 验证所有页面**

Run: `cd docs-site && bun run dev`
Expected: 所有侧边栏链接可点击，页面正常渲染，搜索功能可用

**Step 8: Commit**

```bash
git add docs-site/apps/ docs-site/env/ docs-site/faq/
git commit -m "feat(docs): add third-party apps, env setup, and FAQ pages"
```

---

## Task 8: 构建验证

**Step 1: 生产构建**

Run: `cd docs-site && bun run build`
Expected: 构建成功，输出到 `.vitepress/dist/`，无报错

**Step 2: 预览构建产物**

Run: `cd docs-site && bun run preview`
Expected: 本地预览服务器启动，所有页面可正常访问，搜索功能正常
手动 Ctrl+C 停止

**Step 3: Commit（如有构建修复）**

```bash
git add -A docs-site/
git commit -m "fix(docs): fix build issues if any"
```

---

## Task 9: Docker 部署配置

**Files:**
- Create: `docs-site/Dockerfile`
- Modify: `docker-compose.yml` — 新增 docs 服务

**Step 1: 创建 docs-site/Dockerfile**

```dockerfile
FROM oven/bun:1 AS builder
WORKDIR /app
COPY package.json bun.lock* ./
RUN bun install --frozen-lockfile
COPY . .
RUN bun run build

FROM nginx:alpine
COPY --from=builder /app/.vitepress/dist /usr/share/nginx/html
EXPOSE 80
```

**Step 2: 修改 docker-compose.yml**

在 `services:` 下、`networks:` 之前新增：

```yaml
  docs:
    build:
      context: ./docs-site
      dockerfile: Dockerfile
    container_name: docs
    restart: always
    ports:
      - "8080:80"
    networks:
      - new-api-network
```

**Step 3: 验证 Docker 构建**

Run: `docker build -t new-api-docs:local ./docs-site`
Expected: 镜像构建成功

**Step 4: Commit**

```bash
git add docs-site/Dockerfile docker-compose.yml
git commit -m "feat(docs): add Dockerfile and docker-compose integration"
```

---

## Task 10: K3s/K3d 部署配置

**Files:**
- Create: `deploy/k3s/docs.yaml`
- Modify: `deploy/k3d/kustomization.yaml` — 新增 docs 资源和镜像

**Step 1: 创建 deploy/k3s/docs.yaml**

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: docs
  namespace: new-api
spec:
  replicas: 1
  selector:
    matchLabels:
      app: docs
  template:
    metadata:
      labels:
        app: docs
    spec:
      containers:
        - name: docs
          image: new-api-docs:latest
          ports:
            - containerPort: 80
          readinessProbe:
            httpGet:
              path: /
              port: 80
            initialDelaySeconds: 5
            periodSeconds: 10
          livenessProbe:
            httpGet:
              path: /
              port: 80
            initialDelaySeconds: 10
            periodSeconds: 30
          resources:
            requests:
              cpu: 10m
              memory: 16Mi
            limits:
              cpu: 100m
              memory: 64Mi
---
apiVersion: v1
kind: Service
metadata:
  name: docs
  namespace: new-api
spec:
  selector:
    app: docs
  ports:
    - port: 80
      targetPort: 80
  type: ClusterIP
```

**Step 2: 修改 deploy/k3d/kustomization.yaml**

在 `resources:` 列表中新增：
```yaml
  - ../k3s/docs.yaml
```

在 `images:` 列表中新增：
```yaml
  - name: new-api-docs
    newName: new-api-docs
    newTag: local
```

**Step 3: Commit**

```bash
git add deploy/k3s/docs.yaml deploy/k3d/kustomization.yaml
git commit -m "feat(docs): add K3s/K3d deployment manifests"
```

---

## Task 11: 构建脚本集成

**Files:**
- Modify: `makefile` — 新增 build-docs target
- Modify: `manage.sh` — 新增 docs_build() 函数

**Step 1: 修改 makefile**

在文件末尾追加：

```makefile
DOCS_DIR = ./docs-site

.PHONY: build-docs

build-docs:
	@echo "Building docs site..."
	@cd $(DOCS_DIR) && bun install && bun run build
```

同时修改 `.PHONY` 行和 `all` target：

```makefile
.PHONY: all build-frontend start-backend build-docs

all: build-frontend build-docs start-backend
```

**Step 2: 修改 manage.sh**

在 `panel_build()` 函数之后新增：

```bash
docs_build() {
    print_step "构建文档站镜像..."
    podman build -t new-api-docs:local ./docs-site
    print_info "文档站镜像构建完成: new-api-docs:local"
}
```

**Step 3: 验证**

Run: `make build-docs`
Expected: 文档站构建成功

**Step 4: Commit**

```bash
git add makefile manage.sh
git commit -m "feat(docs): integrate docs build into makefile and manage.sh"
```

---

## Task 12: 最终验证

**Step 1: 全量构建验证**

```bash
cd docs-site && bun run build
```
Expected: 构建成功，无警告

**Step 2: Docker 端到端验证**

```bash
docker build -t new-api-docs:local ./docs-site
docker run --rm -p 8080:80 new-api-docs:local
```
Expected: 浏览器访问 `http://localhost:8080` 可看到文档站首页

**Step 3: 检查清单**

- [ ] 首页 Hero 布局正常
- [ ] 侧边栏所有链接可点击
- [ ] 本地搜索功能正常
- [ ] 暗色模式切换正常
- [ ] 页面大纲显示正常
- [ ] 移动端响应式布局正常

**Step 4: 最终 Commit**

```bash
git add -A
git commit -m "feat(docs): complete VitePress docs site setup"
```
