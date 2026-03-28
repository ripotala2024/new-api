# VitePress 文档站设计方案

> 日期：2026-03-28
> 状态：已批准

## 1. 背景与目标

为 new-api 项目创建一个面向普通用户（开发者/AI 工具使用者）的在线帮助文档站，指导新用户如何使用本站和配置相关环境。

参考站点：
- [88code 文档站](https://docs.88code.org/) — VitePress v2.0.0-alpha，6 组侧边栏
- [IKunCode 使用文档](https://docs.ikuncode.cc/) — VitePress v1.6.4，10 组侧边栏
- [Cubence Documentation](https://docs.cubence.com/zh/docs) — Next.js 自研，4 组侧边栏

## 2. 技术选型

| 维度 | 决策 | 理由 |
|------|------|------|
| 框架 | VitePress v1.x 最新稳定版 | 88code/IKunCode 同类站点验证可行，生态成熟，Markdown 驱动 |
| 包管理器 | Bun | 与主项目前端保持一致 |
| 部署方式 | 独立 Docker 容器 + Nginx | 类似 panel 的独立服务模式 |
| 语言 | 中文为主，预留 i18n | VitePress 原生支持多语言目录结构 |

## 3. 项目结构

```
docs-site/                      # 项目根目录下，与 web/、panel/ 平级
├── .vitepress/
│   ├── config.ts               # 主配置（导航、侧边栏、搜索、主题色等）
│   └── theme/
│       └── index.ts            # 主题定制入口（预留自定义组件扩展）
├── public/
│   ├── favicon.ico
│   ├── logo.svg                # 复用主应用 logo
│   └── images/                 # 文档图片资源
├── index.md                    # 首页（Hero + Features）
├── guide/                      # 快速开始 & 使用指南
│   ├── welcome.md              # 欢迎使用
│   ├── what-is-relay.md        # 什么是 API 中转站
│   ├── quickstart.md           # 快速上手（注册→Key→调用）
│   ├── registration.md         # 注册账号
│   ├── create-key.md           # 创建 API Key
│   ├── token-settings.md       # 令牌设置说明
│   └── recharge.md             # 充值与额度
├── tools/                      # AI 编程工具配置教程
│   ├── claude-code/
│   │   ├── windows.md
│   │   ├── macos.md
│   │   └── linux.md
│   ├── codex/
│   │   ├── windows.md
│   │   ├── macos.md
│   │   └── linux.md
│   └── gemini-cli/
│       ├── windows.md
│       ├── macos.md
│       └── linux.md
├── api/                        # API 接口文档
│   ├── overview.md             # 接口概览
│   ├── chat.md                 # 聊天补全
│   ├── completions.md          # 文本补全
│   ├── images.md               # 图像生成
│   ├── audio.md                # 语音
│   ├── embeddings.md           # 嵌入
│   └── moderation.md           # 审查
├── apps/                       # 第三方应用接入
│   ├── cherry-studio.md
│   ├── next-chat.md
│   └── lobe-chat.md
├── env/                        # 环境安装指南
│   ├── nodejs.md               # Node.js 安装（含 Windows/macOS/Linux）
│   └── python.md               # Python 环境配置
├── faq/                        # 常见问题
│   ├── common-errors.md        # 常见报错与排查
│   └── troubleshooting.md      # 疑难杂症
├── package.json
├── tsconfig.json
└── Dockerfile
```

## 4. 侧边栏导航

```
📖 快速开始
  ├── 欢迎使用
  ├── 什么是 API 中转站
  └── 快速上手

📘 使用指南
  ├── 注册账号
  ├── 创建 API Key
  ├── 令牌设置说明
  └── 充值与额度

🛠️ AI 编程工具配置
  ├── Claude Code (Windows / macOS / Linux)
  ├── Codex (Windows / macOS / Linux)
  ├── Gemini CLI (Windows / macOS / Linux)
  └── 其他工具（按需扩展）

📡 API 接口文档
  ├── 接口概览
  ├── 聊天补全
  ├── 文本补全
  ├── 图像生成
  ├── 语音
  ├── 嵌入
  └── 审查

📱 第三方应用接入
  ├── CherryStudio
  ├── NextChat
  └── Lobe Chat

💻 环境安装指南
  ├── Node.js 安装
  └── Python 环境配置

❓ 常见问题
  ├── 常见报错与排查
  └── 疑难杂症
```

顶部导航栏：`首页 | 使用指南 | 工具配置 | API 文档 | FAQ`

## 5. 首页设计

采用 VitePress 默认 Hero 布局：

- **Hero 区域**：Logo + 站点名称 + 一句话描述（如"AI API 网关使用指南"）+ "快速开始"按钮
- **Features 区域**：3-4 个特性卡片
  - 40+ 模型支持（OpenAI、Claude、Gemini 等）
  - 兼容 OpenAI API 格式
  - 多种 AI 编程工具接入
  - 按量计费，灵活透明

## 6. 功能特性

| 功能 | 实现方式 |
|------|---------|
| 本地全文搜索 | VitePress 内置 `search.provider: 'local'` |
| 暗色模式 | VitePress 内置 `appearance: true` |
| 页面大纲 | VitePress 内置 `outline: { level: [2, 3] }` |
| 中文本地化 | 配置 `docFooter`、`sidebarMenuLabel` 等中文文案 |
| 响应式布局 | VitePress 默认主题自带 |

## 7. 多语言预留

- 当前：中文内容放在根目录（作为默认语言）
- 未来：新建 `en/` 目录镜像中文结构
- config.ts 中预留 `locales` 配置：

```ts
export default defineConfig({
  lang: 'zh-CN',
  locales: {
    root: {
      label: '简体中文',
      lang: 'zh-CN',
    },
    // 未来扩展：
    // en: {
    //   label: 'English',
    //   lang: 'en-US',
    //   link: '/en/',
    // },
  },
})
```

## 8. 部署方案

### Docker 独立容器

`docs-site/Dockerfile`：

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

### docker-compose.yml 新增服务

```yaml
docs:
  build:
    context: ./docs-site
    dockerfile: Dockerfile
  ports:
    - "8080:80"
  restart: always
  networks:
    - new-api-network
```

### K3s/K3d 部署

在 `deploy/k3s/` 下新增 `docs.yaml`，包含 Deployment + Service，复用现有的 namespace 和网络。

### 构建集成

- `manage.sh` 新增 `build_docs()` 函数
- `makefile` 新增 `build-docs` target
- 文档站独立构建，Markdown 变更时触发

## 9. 开发体验

- 本地开发：`cd docs-site && bun run dev`，VitePress 热更新
- 文档编写者只需会 Markdown，无需前端知识
- 图片资源放 `public/images/`，Markdown 中直接引用
- package.json scripts：
  - `dev` — 本地开发服务器
  - `build` — 生产构建
  - `preview` — 预览构建产物

## 10. 被排除的方案

| 方案 | 排除理由 |
|------|---------|
| VitePress + 动态数据注入 | 构建流程复杂，当前需求不需要实时数据 |
| Next.js/Nuxt 自研 | 开发量大，维护成本高，对文档站需求过度设计 |
| 嵌入主应用（子路径 /docs） | 耦合度高，不利于独立维护和部署 |
| VitePress v2.0.0-alpha | 尚不稳定，v1.x 功能已满足需求 |
