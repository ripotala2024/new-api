---
storyKey: 0-1-project-skeleton
epic: 0
story: 1
title: 项目骨架与开发环境
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.1
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - ops-site/CLAUDE.md
  - web/default/package.json
  - web/default/rsbuild.config.ts
  - go.mod
  - Dockerfile
---

# Story 0.1: 项目骨架与开发环境

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 之前先用 validate-create-story 跑一遍 quality check。 -->

## Story

As a **ops-site 开发者**，
I want 在 monorepo 子路径 `ops-site/` 下建立 **Go module + React 前端骨架并能本地启动**，
so that **后续所有 W0 PoC（K1-K6）与 W1-W6 业务 story 都有可运行环境，本 story 是 V1 hard-done 链路的零号石头**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.1`（4 组 Given/When/Then）。每条都已映射到下方 Tasks。

1. **AC-1（本地启动 + /health + 三段布局占位）**
   - **Given** 开发者在 monorepo `extends/new-api/` 下
   - **When** 执行 `cd ops-site && go run ./cmd/ops-site` 与 `cd ops-site/web && bun run dev`
   - **Then** 后端启动在 `OPS_SITE_PORT`（默认 3001）+ 前端 dev server 启动
   - **And** 后端 `GET /health` 返回 200 与 JSON `{"success":true}`
   - **And** 前端首页能加载并渲染 sidebar+topbar+main 三段布局占位（UX-DR1）

2. **AC-2（go.mod 路径与依赖版本）**
   - **Given** 后端 `go.mod` module 路径
   - **When** 检查 module 声明
   - **Then** 是 `github.com/QuantumNous/new-api/ops-site`
   - **And** 依赖 `github.com/gin-gonic/gin@v1.9.1` + `gorm.io/gorm@v1.25.2` + `github.com/glebarez/sqlite@v1.9.0` + `github.com/go-co-op/gocron/v2`，版本跟随主站 `go.mod`
   - **And** 含 `replace github.com/QuantumNous/new-api => ../`（本地 working copy 引用，便于 import 主站 `model/` `common/` `logger/`）

3. **AC-3（前端依赖白名单）**
   - **Given** 前端 `ops-site/web/package.json`
   - **When** 检查依赖
   - **Then** 包含 React 19.2.4 + Tailwind v4.2.2 + `@tanstack/react-router`/`react-query`/`react-table`/`react-virtual` + `lucide-react`
   - **And** **不**直接 import 主站 `web/default` 任何 `src/` 路径下的组件（C7 / NFR-6）
   - **And** **未**引入 `@hugeicons/*` / `@lobehub/icons` / `react-icons`（CC-10 精简，UX-DR4）

4. **AC-4（README dev runbook）**
   - **Given** 仓库中存在 `ops-site/README.md`
   - **When** 阅读 dev runbook 章节
   - **Then** 给出本地启动、构建（`cd ops-site/web && bun run build` → `cd ops-site && go build -o ops-site ./cmd/ops-site`）、单二进制 embed 前端产物的步骤

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号。完成顺序按列表执行。

- [ ] **Task 1：后端 Go module + 目录骨架**（AC: 1, 2）
  - [ ] 1.1 在 `ops-site/` 下创建空目录树：`cmd/ops-site/`、`internal/{server,handler,service,repo/{opsdb,mainstation},upstream,cron,secret,schemaassert,config}`、`migrations/`、`web/`、`docs/`、`scripts/`
  - [ ] 1.2 `cd ops-site && go mod init github.com/QuantumNous/new-api/ops-site`
  - [ ] 1.3 `go mod edit -replace github.com/QuantumNous/new-api=../`
  - [ ] 1.4 `go get github.com/gin-gonic/gin@v1.9.1 gorm.io/gorm@v1.25.2 github.com/glebarez/sqlite@v1.9.0 github.com/go-co-op/gocron/v2 github.com/joho/godotenv@v1.5.1 github.com/spf13/cobra@v1.8.1`
  - [ ] 1.5 `go mod tidy`，确认 `go.mod` 与 `go.sum` 提交
  - [ ] 1.6 校验本 task：`go list -m` 输出 `github.com/QuantumNous/new-api/ops-site`

- [ ] **Task 2：后端最小启动入口 + /health endpoint**（AC: 1）
  - [ ] 2.1 写 `cmd/ops-site/main.go`：仅做 wire（load `.env` → init gin → 注册 `/health` → 监听 `OPS_SITE_PORT`），具体业务初始化（opsdb/cron/audit/alert）留空 TODO 注释（后续 story 填充）
  - [ ] 2.2 写 `internal/server/server.go`：`NewRouter(cfg)` 返回 `*gin.Engine`；先注册 `GET /health` 返回 `{"success":true,"data":{"version":"dev"}}`；middleware 顺序参照主站 `router/main.go`（本 story 最小集：`gin.Recovery() → request-id → cors`；logger 暂不加，留 Story 0.5+；cors 在 dev 模式允许所有 origin `*`）
  - [ ] 2.3 写 `internal/config/config.go`：用 `joho/godotenv` 加载 `.env`，强类型 struct 定义 `Port` / `Mode` / `DBPath` / `MainStationURL` / `SecretKey`；启动期校验 `Mode in {dev,prod}` + `Port > 0`；缺失主密钥时仅 dev 模式给警告，prod 模式 fail-fast
  - [ ] 2.4 写 `.env.example`（按架构 D5.2.2 清单），把 `OPS_SITE_*` 全部列出，含注释；提交进 git
  - [ ] 2.5 校验：`cd ops-site && cp .env.example .env && go run ./cmd/ops-site`，访问 `http://localhost:3001/health` 返回 200 + JSON

- [ ] **Task 3：前端骨架（复制 web/default 工程文件 + 精简 package.json）**（AC: 1, 3）
  - [ ] 3.1 进入 `ops-site/web/`，从 `../../web/default/` 复制工程文件：`rsbuild.config.ts`、`postcss.config.mjs`、`tsconfig.json`、`tsconfig.app.json`、`tsconfig.node.json`、`components.json`、`knip.config.ts`、`vitest.config.ts`、`eslint.config.js`、`scripts/`、`public/`、`.prettierrc`、`.prettierignore`、`.node-version`、`.npmrc`、`index.html`
  - [ ] 3.2 **不复制**：`src/`（业务代码） / `bun.lock`（重新生成）
  - [ ] 3.3 写 `ops-site/web/package.json`（精简版）：name=`ops-site-web`，version=`0.1.0`，type=`module`；scripts 完全照抄 `web/default`；dependencies 仅保留 14 项白名单（详见 Dev Notes 「前端依赖白名单」），devDependencies 仅保留构建 / lint / test 必需
  - [ ] 3.4 `cd ops-site/web && bun install`，提交 `bun.lock`
  - [ ] 3.5 校验：`bun install` 成功 + `ls node_modules/@rsbuild/core` 确认构建工具链到位（typecheck / lint 依赖 `src/` 存在，留到 Task 4.8 一起执行）

- [ ] **Task 4：前端 src/ 最小骨架（路由 + 三段布局占位 + 设计 token 占位）**（AC: 1, 3）
  - [ ] 4.1 创建目录 `web/src/{routes,components,features/{portal,channel,dashboard,balance,token,modeltest},api,i18n/locales,styles,lib}`
  - [ ] 4.2 写 `web/src/main.tsx`：仅做 `RouterProvider` + `QueryClientProvider`；`createRouter` 引用 `routeTree.gen.ts`（由 TanStack Router plugin 生成）
  - [ ] 4.3 写 `web/src/routes/__root.tsx`：渲染 sidebar + topbar + `<Outlet/>`（三段布局，UX-DR1）；sidebar 含 6 个 nav 占位（Portal / 渠道管理 / 报错大屏 / 余额监控 / 令牌管理 / 模型测试）+ lucide-react 图标
  - [ ] 4.4 写 `web/src/routes/index.tsx`：首页，渲染"ops-site V1 dev mode" + 一句"环境就绪"；首页加载 ≤ 1s（NFR-2）
  - [ ] 4.5 创建 6 个子路由占位文件 `web/src/routes/{portal,channel,dashboard,balance,token,modeltest}/index.tsx`，每个仅渲染 `<h1>{页面名} (placeholder)</h1>`（后续 Epic 填充）
  - [ ] 4.6 写 `web/src/styles/tokens.css`：把原型 `ops-site/prototypes/html/号池入口.html` 的 `<style>` 块中调色板（slate 50-900 + blue 50-700 + 7 色 badge）+ Noto Sans SC 字体 + 间距 + 圆角 + 阴影 抽成 CSS variables（命名空间 `--ops-color-*` / `--ops-spacing-*` / `--ops-radius-*` / `--ops-shadow-*`）（CC-9，UX-DR2）
  - [ ] 4.7 写 `web/src/styles/global.css`：`@import "tw-animate-css"; @import "./tokens.css";` + `@theme inline { ... }` 把 tokens.css 的 CSS variables 映射到 Tailwind 4 design tokens；引入 `@fontsource-variable/public-sans`；body 默认字体设为 Noto Sans SC 优先 + Public Sans 兜底
  - [ ] 4.8 校验：`bun run dev` → 访问 `http://localhost:3000/`，三段布局可见 + sidebar 6 个 nav 占位 + 首页文案 + Noto Sans SC 字体生效（浏览器开发者工具确认 `body` computed style）；同时执行 `bun run typecheck` 与 `bun run lint` 确认工程文件配置正确

- [ ] **Task 5：embed 前端产物 + 单二进制构建**（AC: 1, 4）
  - [ ] 5.1 在 `internal/server/embed.go` 中声明：
    ```go
    package server

    import "embed"

    //go:embed all:web_dist
    var WebDist embed.FS
    ```
    并在 `server.go` 的 `NewRouter` 中注册静态资源路由（放在 `/health` 后）：
    ```go
    import (
        "io/fs"
        "net/http"
    )
    
    // 静态资源：/assets/* → embed://web_dist/assets/*
    sub, _ := fs.Sub(WebDist, "web_dist")
    r.StaticFS("/assets", http.FS(sub))
    
    // SPA fallback：所有未匹配路径返回 index.html
    r.NoRoute(func(c *gin.Context) {
        data, _ := WebDist.ReadFile("web_dist/index.html")
        c.Data(http.StatusOK, "text/html; charset=utf-8", data)
    })
    ```
    同时把空目录 placeholder 文件 `internal/server/web_dist/.gitkeep` 提交进 git，避免 `go:embed` 因目录不存在而编译失败
  - [ ] 5.2 写 `ops-site/scripts/build.sh`：`cd web && bun run build` → 清空并把 `web/dist/` 内容同步到 `internal/server/web_dist/`（保留 `.gitkeep`）→ `cd .. && go build -o bin/ops-site ./cmd/ops-site`；脚本头加 `set -euo pipefail`
  - [ ] 5.3 校验：执行 `scripts/build.sh` → 产出 `bin/ops-site` 单二进制 → 直接运行 `./bin/ops-site` → `curl http://localhost:3001/` 返回前端 `index.html`，`/health` 返回 JSON

- [ ] **Task 6：Dockerfile（multi-stage）**（AC: 4）
  - [ ] 6.1 写 `ops-site/Dockerfile`：参照根 `Dockerfile` 的 multi-stage 模式，stage 1 = `oven/bun:latest` 编译前端，stage 2 = `library/golang:alpine` 编译 Go，stage 3 = `library/debian:bookworm-slim` 仅 COPY 二进制 + ca-certificates；EXPOSE 3001；ENTRYPOINT `["/ops-site"]`
  - [ ] 6.2 写 `ops-site/.dockerignore`：排除 `data/`、`*.db`、`bin/`、`web/node_modules/`、`web/dist/`、`.env`
  - [ ] 6.3 校验：`docker build -t ops-site:dev -f ops-site/Dockerfile .` 通过（不要求实际推镜像）

- [ ] **Task 7：README + dev runbook**（AC: 4）
  - [ ] 7.1 写 `ops-site/README.md`：含三个章节
    - **Quick Start**（本地启动）：先 `cp .env.example .env` → `cd web && bun install && bun run dev`（终端 A） → `cd ops-site && go run ./cmd/ops-site`（终端 B）
    - **Build**（构建）：`scripts/build.sh` → 产出 `bin/ops-site` 单二进制（含前端 embed）
    - **Project Layout**：列出后端 `internal/` 五层 + 前端 `web/src/` 目录用途（一行一项）
  - [ ] 7.2 README 顶部加 1 行注解："本子站受 `ops-site/CLAUDE.md` 10 条铁律 + 架构文档约束；先读再动手"
  - [ ] 7.3 校验：`grep -E "Quick Start|Build|Project Layout" ops-site/README.md` 三段都在

- [ ] **Task 8：项目级 .gitignore 收尾**（AC: 1）
  - [ ] 8.1 在根 `.gitignore` 末尾追加 ops-site 专用行：`ops-site/data/`、`ops-site/bin/`、`ops-site/web/dist/`、`ops-site/internal/server/web_dist/`、`ops-site/.env`（注意 `.env.example` 不要忽略）
  - [ ] 8.2 校验：`git status --short` 不出现 `ops-site/data/` / `bin/` / `web/dist/` 噪音

## Dev Notes

### 架构守则（必须遵守）

- **后端目录铁律（D5 + Naming Patterns）**：handler / service / repo / upstream / cron 五层，禁止跨层短路 [Source: architecture.md#Structure-Patterns]
- **module path 必须**是 `github.com/QuantumNous/new-api/ops-site`，**不能**是其他名字（架构 §Backend Starter Decision 明文）；在 monorepo 内通过 `replace` 指向 `../` 来直接 import 主站包 [Source: architecture.md#Backend-Starter-Decision]
- **不复制主站 web/default/src/ 业务代码**（C7 强约束）：只复制工程文件 + 重新写 `src/`；这是 NFR-6 与 CC-7 可回滚的实现路径 [Source: architecture.md#Frontend-Starter-Decision]
- **`web/embed` 路径**：通过 `go:embed` 内嵌前端 `dist/` 进单二进制，与主站发布形态一致 [Source: architecture.md#D5.1]
- **端口 3001**（默认）：避开主站 3000；通过 env `OPS_SITE_PORT` 可覆盖 [Source: architecture.md#D5.1]
- **配置分层**（C4 + D5.2.2）：本 story 仅落 `.env.example` + `internal/config/config.go` 强类型 struct；`system_config` 表 + `service/config_service` 是 Story 0.2 范围，本 story **不要**提前实现，避免越界 [Source: architecture.md#D5.2.2]

### 前端依赖白名单（精简版 package.json — 这是本 story 的关键交付物之一）

> 来源：架构 §Frontend Starter Decision 表 + 初始化命令 §3 + UX-DR4（CC-10 精简）

dependencies（14 项）：
- `react@^19.2.4`、`react-dom@^19.2.4`
- `@base-ui/react@^1.4.1`
- `class-variance-authority@^0.7.1`、`clsx@^2.1.1`、`tailwind-merge@^3.5.0`
- `lucide-react@^1.7.0`
- `@tanstack/react-router@^1.168.23`、`@tanstack/react-query@^5.95.2`
- `@tanstack/react-table@^8.21.3`、`@tanstack/react-virtual@^3.13.18`
- `i18next@^25.7.4`、`react-i18next@^16.5.2`、`i18next-browser-languagedetector@^8.2.0`
- `axios@^1.13.6`
- `dayjs@^1.11.19`
- `postcss@^8.4.47`（Tailwind 4 运行时依赖）
- `sonner@^2.0.7`（Toast，被 lib/notify 包装；page 不直接 import — `ops-site/CLAUDE.md` 铁律 #8）
- `zod@^4.3.6`、`react-hook-form@^7.71.0`、`@hookform/resolvers@^5.2.2`
- `@fontsource-variable/public-sans@^5.2.7`、`tw-animate-css@^1.4.0`

devDependencies（构建 / lint / test 必需）：
- `@rsbuild/core@^2.0.1`、`@rsbuild/plugin-react@^2.0.0`
- `@tanstack/router-plugin@^1.167.23`、`@tanstack/react-query-devtools@^5.95.2`、`@tanstack/react-router-devtools@^1.166.13`、`@tanstack/eslint-plugin-query@^5.95.2`
- `@tailwindcss/postcss@^4.2.2`、`tailwindcss@^4.2.2`
- `typescript@~5.9.3`、`@types/react@^19.2.14`、`@types/react-dom@^19.2.3`、`@types/node@^25.5.0`
- `eslint@^10.1.0`、`@eslint/js@^10.0.1`、`typescript-eslint@^8.57.2`、`eslint-plugin-react-hooks@^7.0.1`、`eslint-plugin-react-refresh@^0.5.2`、`globals@^17.4.0`
- `prettier@^3.8.1`、`prettier-plugin-tailwindcss@^0.7.2`、`@trivago/prettier-plugin-sort-imports@^6.0.2`
- `vitest@^4.1.6`
- `knip@^6.0.6`
- `shadcn@^3.7.0`

**禁止引入（Story 0.1 显式排除清单）**：
- `@hugeicons/*`、`@lobehub/icons`、`react-icons`（CC-10 + UX-DR4：图标只用 `lucide-react`）
- `zustand`、`recharts`、`@visactor/*`（V1 不引；图表库由 Step 7 决策后在专门 story 里加）
- `next-themes`（V1 不做主题切换）

### 前端 src/ 最小骨架文件清单（本 story 必须落地）

```
ops-site/web/src/
├── main.tsx                              # RouterProvider + QueryClientProvider
├── env.d.ts                              # 复制 web/default/src/env.d.ts
├── routes/
│   ├── __root.tsx                        # 三段布局（sidebar+topbar+main） UX-DR1
│   ├── index.tsx                         # 首页（"环境就绪"占位）
│   ├── portal/index.tsx                  # 占位
│   ├── channel/index.tsx                 # 占位
│   ├── dashboard/index.tsx               # 占位
│   ├── balance/index.tsx                 # 占位
│   ├── token/index.tsx                   # 占位
│   └── modeltest/index.tsx               # 占位
├── components/                           # （本 story 留空目录）
├── features/{portal,channel,dashboard,balance,token,modeltest}/   # （本 story 留空目录）
├── api/                                  # （本 story 留空目录）
├── i18n/locales/                         # （本 story 留空目录）
├── lib/                                  # （本 story 留空目录）
└── styles/
    ├── tokens.css                        # 设计 token CSS variables（CC-9 / UX-DR2）
    └── global.css                        # @import tokens.css + @theme inline
```

### 设计 token 抽取参考（Task 4.6）

打开 `ops-site/prototypes/html/号池入口.html`，提取 `<style>` 块中如下变量映射到 `tokens.css`：

| 原型 inline 值 | 落到 tokens.css | Tailwind 4 暴露名 |
|---|---|---|
| `#f8fafc` (sidebar bg) | `--ops-color-slate-50` | `slate-50` |
| `#1e293b` (text primary) | `--ops-color-slate-800` | `slate-800` |
| `#3b82f6` (active blue) | `--ops-color-blue-500` | `blue-500` |
| 7 色 badge（绿/黄/红/紫/橙/灰/蓝） | `--ops-badge-{green,yellow,red,purple,orange,gray,blue}` | `badge-{...}` |
| 圆角（`6px` / `8px` / `12px`） | `--ops-radius-{sm,md,lg}` | `radius-sm/md/lg` |
| 阴影 | `--ops-shadow-{sm,md}` | `shadow-{sm,md}` |
| 字体 `'Noto Sans SC'` | `--ops-font-sans` | `font-sans` 默认 |

> Story 0.8（鉴权链路与前端外壳）会进一步细化，本 story 只落基础骨架，确认能跑就行。**不要**强求像素级还原原型，留给 Story 0.8。

### 后端启动入口最小骨架（Task 2 参考代码 — 仅供示意，写时按 CLAUDE.md Rule 1 约束）

```go
// cmd/ops-site/main.go
package main

import (
    "fmt"
    "log"

    "github.com/QuantumNous/new-api/ops-site/internal/config"
    "github.com/QuantumNous/new-api/ops-site/internal/server"
)

func main() {
    cfg, err := config.Load()
    if err != nil {
        log.Fatalf("config load failed: %v", err)
    }
    r := server.NewRouter(cfg)
    addr := fmt.Sprintf(":%d", cfg.Port)
    log.Printf("ops-site listening on %s (mode=%s)", addr, cfg.Mode)
    if err := r.Run(addr); err != nil {
        log.Fatalf("gin run failed: %v", err)
    }
}
```

```go
// internal/server/server.go
package server

import (
    "net/http"

    "github.com/QuantumNous/new-api/ops-site/internal/config"
    "github.com/gin-gonic/gin"
)

func NewRouter(cfg *config.Config) *gin.Engine {
    if cfg.Mode == "prod" {
        gin.SetMode(gin.ReleaseMode)
    }
    r := gin.New()
    r.Use(gin.Recovery())
    // TODO(Story 0.5+): 注册 cron / audit / alert middleware
    // TODO(Story 0.8): 接入主站登录鉴权 middleware

    r.GET("/health", func(c *gin.Context) {
        c.JSON(http.StatusOK, gin.H{
            "success": true,
            "data": gin.H{
                "version": "dev",
                "mode":    cfg.Mode,
            },
        })
    })
    return r
}
```

> 注意：本 story **不要**实现 SQLite 连接、cron 注册、audit 写入；这些是后续 story 的范围。`main.go` 与 `server.go` 留 `TODO` 注释占位。

### 测试标准

- **单元测试**（Go）：`internal/config/config_test.go` 至少 1 个用例，验证 `.env` 加载 + 必填项校验；`<file>_test.go` 同包，遵循主站约定 [Source: architecture.md#Naming-Patterns]
- **构建验证**（手动）：Task 5.3 + Task 6.3
- **Lint**：`bun run lint` + `go vet ./...` 全绿
- **TypeCheck**：`bun run typecheck` 全绿
- **E2E**：本 story **不**引入 E2E（留 Phase 9 决策）

### Project Structure Notes

- 与 architecture.md §Backend Starter Decision + §Frontend Starter Decision 完全对齐；本 story 只落"目录 + 工程文件 + 最小启动入口 + README"
- **绝对不能**在本 story 提前实现：12 张表 baseline 迁移（Story 0.2）/ sqlexecclient（Story 0.3）/ adminclient + secret store（Story 0.4）/ cron 框架（Story 0.5）/ audit middleware（Story 0.6）/ alert 通道（Story 0.7）/ 主站登录鉴权（Story 0.8）
- 本 story 完成后，下一步直接是 Story 0.2（自有库初始化与 schema 断言）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.1]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Backend-Starter-Decision]（行 161-240）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Frontend-Starter-Decision]（行 242-307）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Architectural-Decisions-Made-by-Starter-Choice]（行 309-330）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D5.1-部署形态]（行 459-463）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D5.2.2-配置分层]（行 492-566）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Naming-Patterns]（行 611-651）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#Structure-Patterns]（行 652-695）
- [Source: ops-site/CLAUDE.md]（10 条铁律）
- [Source: web/default/package.json]（前端依赖版本来源）
- [Source: Dockerfile]（multi-stage 模式参考）
- [Source: go.mod]（主站依赖版本对齐）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入：模型 ID + 版本）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入：实现差异 / 决策 / 后续 story 应注意的事项）

### File List

（dev-story 阶段填入：本 story 创建/修改的文件清单）
