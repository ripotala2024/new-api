# ops-site 项目骨架与开发环境 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 monorepo `extends/new-api/ops-site/` 下建立 Go + React 骨架，能本地启动后端（`:3001/health`）+ 前端 dev server，产出单二进制 + Dockerfile，为后续 W0-W6 story 提供可运行环境。

**Architecture:** 后端 Go module（`github.com/QuantumNous/new-api/ops-site`）+ Gin + GORM + 五层目录（handler/service/repo/upstream/cron）；前端复制 `web/default` 工程文件 + 重写 `src/`（TanStack Router + React 19 + Tailwind 4）；单二进制通过 `go:embed` 内嵌前端产物。

**Tech Stack:** Go 1.25 / Gin v1.9.1 / GORM v1.25.2 / SQLite v1.9.0 / React 19.2.4 / Tailwind v4.2.2 / Bun / TanStack Router 1.168.23

**Source:** `docs/bmad/stories-ops-site-20260602/0-1-project-skeleton.md`

---

## Task 1: 后端 Go module + 目录骨架

**Files:**
- Create: `ops-site/go.mod`
- Create: `ops-site/go.sum`
- Create directories: `ops-site/{cmd/ops-site,internal/{server,handler,service,repo/{opsdb,mainstation},upstream,cron,secret,schemaassert,config},migrations,web,docs,scripts}`

- [ ] **Step 1.1: 创建目录树**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
mkdir -p ops-site/{cmd/ops-site,internal/{server,handler,service,repo/{opsdb,mainstation},upstream,cron,secret,schemaassert,config},migrations,web,docs,scripts}
```

Expected: 目录结构建立，`ls ops-site/internal/` 输出 `server handler service repo upstream cron secret schemaassert config`

- [ ] **Step 1.2: 初始化 Go module**

```bash
cd ops-site
go mod init github.com/QuantumNous/new-api/ops-site
```

Expected: 生成 `go.mod`，首行为 `module github.com/QuantumNous/new-api/ops-site`

- [ ] **Step 1.3: 添加 replace 指令（本地引用主站）**

```bash
go mod edit -replace github.com/QuantumNous/new-api=../
```

Expected: `go.mod` 末尾出现 `replace github.com/QuantumNous/new-api => ../`

- [ ] **Step 1.4: 安装依赖**

```bash
go get github.com/gin-gonic/gin@v1.9.1 \
  gorm.io/gorm@v1.25.2 \
  github.com/glebarez/sqlite@v1.9.0 \
  github.com/go-co-op/gocron/v2@latest \
  github.com/joho/godotenv@v1.5.1 \
  github.com/spf13/cobra@v1.8.1
```

Expected: `go.mod` 的 `require` 块含上述 6 个依赖

- [ ] **Step 1.5: 整理依赖**

```bash
go mod tidy
```

Expected: 生成 `go.sum`，`go list -m` 输出 `github.com/QuantumNous/new-api/ops-site`

- [ ] **Step 1.6: 校验 module 路径**

```bash
go list -m
```

Expected output: `github.com/QuantumNous/new-api/ops-site`

- [ ] **Step 1.7: 提交骨架**

```bash
git add ops-site/go.mod ops-site/go.sum
git commit -m "feat(ops-site): init Go module + directory skeleton

- module: github.com/QuantumNous/new-api/ops-site
- replace: ../（本地引用主站 model/common/logger）
- 五层目录：handler/service/repo/upstream/cron
- 依赖：Gin v1.9.1 + GORM v1.25.2 + SQLite v1.9.0 + gocron/v2

[Story 0.1 Task 1]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 2: 后端配置加载 + 最小启动入口

**Files:**
- Create: `ops-site/internal/config/config.go`
- Create: `ops-site/internal/config/config_test.go`
- Create: `ops-site/.env.example`

- [ ] **Step 2.1: 写配置结构体**

Create `ops-site/internal/config/config.go`:

```go
package config

import (
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	Mode           string
	Port           int
	DBPath         string
	ArchiveDir     string
	SecretKey      string
	MainStationURL string
	LogLevel       string
}

func Load() (*Config, error) {
	// 加载 .env（如果存在）
	_ = godotenv.Load()

	cfg := &Config{
		Mode:           getEnv("OPS_SITE_MODE", "prod"),
		Port:           getEnvInt("OPS_SITE_PORT", 3001),
		DBPath:         getEnv("OPS_SITE_DB_PATH", "./data/ops-site.db"),
		ArchiveDir:     getEnv("OPS_SITE_ARCHIVE_DIR", "./data/archive"),
		SecretKey:      os.Getenv("OPS_SITE_SECRET_KEY"),
		MainStationURL: os.Getenv("OPS_SITE_MAIN_STATION_URL"),
		LogLevel:       getEnv("OPS_SITE_LOG_LEVEL", "info"),
	}

	// 启动期校验
	if cfg.Mode != "dev" && cfg.Mode != "prod" {
		return nil, fmt.Errorf("invalid OPS_SITE_MODE: %s (must be dev or prod)", cfg.Mode)
	}
	if cfg.Port <= 0 {
		return nil, fmt.Errorf("invalid OPS_SITE_PORT: %d", cfg.Port)
	}
	// 主密钥校验：dev 模式警告，prod 模式 fail-fast
	if cfg.SecretKey == "" {
		if cfg.Mode == "prod" {
			return nil, fmt.Errorf("OPS_SITE_SECRET_KEY is required in prod mode")
		}
		fmt.Println("WARNING: OPS_SITE_SECRET_KEY not set (dev mode)")
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}

func IsDev(cfg *Config) bool {
	return cfg.Mode == "dev"
}
```

- [ ] **Step 2.2: 写配置测试**

Create `ops-site/internal/config/config_test.go`:

```go
package config

import (
	"os"
	"testing"
)

func TestLoad_Defaults(t *testing.T) {
	os.Clearenv()
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cfg.Mode != "prod" {
		t.Errorf("expected Mode=prod, got %s", cfg.Mode)
	}
	if cfg.Port != 3001 {
		t.Errorf("expected Port=3001, got %d", cfg.Port)
	}
}

func TestLoad_InvalidMode(t *testing.T) {
	os.Clearenv()
	os.Setenv("OPS_SITE_MODE", "staging")
	_, err := Load()
	if err == nil {
		t.Fatal("expected error for invalid mode, got nil")
	}
}

func TestLoad_ProdRequiresSecretKey(t *testing.T) {
	os.Clearenv()
	os.Setenv("OPS_SITE_MODE", "prod")
	_, err := Load()
	if err == nil {
		t.Fatal("expected error for missing secret key in prod, got nil")
	}
}
```

- [ ] **Step 2.3: 运行测试**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test ./internal/config -v
```

Expected: `PASS` 3 个测试

- [ ] **Step 2.4: 写 .env.example**

Create `ops-site/.env.example`:

```env
# === 运行模式 ===
OPS_SITE_MODE=dev
OPS_SITE_PORT=3001
OPS_SITE_DB_PATH=./data/ops-site.db
OPS_SITE_ARCHIVE_DIR=./data/archive

# === 主密钥（不入库） ===
OPS_SITE_SECRET_KEY=changeme-32-bytes-min

# === 主站接入 ===
OPS_SITE_MAIN_STATION_URL=http://localhost:3000

# === 日志 ===
OPS_SITE_LOG_LEVEL=info
```

- [ ] **Step 2.5: 提交配置模块**

```bash
git add ops-site/internal/config/ ops-site/.env.example
git commit -m "feat(ops-site): add config loader + validation

- 强类型 struct（Mode/Port/DBPath/SecretKey 等）
- 启动期校验：Mode in {dev,prod} + Port > 0
- prod 模式 fail-fast if SecretKey 缺失
- 测试覆盖：默认值 / 非法 mode / prod 密钥校验

[Story 0.1 Task 2 - part 1]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 3: 后端 /health endpoint + Gin 服务器

**Files:**
- Create: `ops-site/cmd/ops-site/main.go`
- Create: `ops-site/internal/server/server.go`
- Create: `ops-site/internal/server/middleware.go`

- [ ] **Step 3.1: 写 Gin 服务器入口**

Create `ops-site/internal/server/server.go`:

```go
package server

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func NewRouter(cfg *config.Config) *gin.Engine {
	if cfg.Mode == "prod" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(RequestIDMiddleware())
	r.Use(CORSMiddleware(cfg))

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

- [ ] **Step 3.2: 写 middleware（request-id + cors）**

Create `ops-site/internal/server/middleware.go`:

```go
package server

import (
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const RequestIDHeader = "X-Request-Id"

func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := c.GetHeader(RequestIDHeader)
		if requestID == "" {
			requestID = uuid.New().String()
		}
		c.Set("request_id", requestID)
		c.Header(RequestIDHeader, requestID)
		c.Next()
	}
}

func CORSMiddleware(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		if config.IsDev(cfg) {
			c.Header("Access-Control-Allow-Origin", "*")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Origin, Content-Type, Authorization")
		}
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		c.Next()
	}
}
```

- [ ] **Step 3.3: 写主程序入口**

Create `ops-site/cmd/ops-site/main.go`:

```go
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

- [ ] **Step 3.4: 安装 uuid 依赖**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go get github.com/google/uuid@latest
go mod tidy
```

- [ ] **Step 3.5: 本地测试启动**

```bash
cd ops-site
cp .env.example .env
go run ./cmd/ops-site
```

Expected: 日志输出 `ops-site listening on :3001 (mode=dev)`

另开终端测试：
```bash
curl http://localhost:3001/health
```

Expected output:
```json
{"success":true,"data":{"version":"dev","mode":"dev"}}
```

按 Ctrl+C 停止服务器。

- [ ] **Step 3.6: 提交后端启动入口**

```bash
git add ops-site/cmd/ ops-site/internal/server/ ops-site/go.mod ops-site/go.sum
git commit -m "feat(ops-site): add Gin server + /health endpoint

- middleware: gin.Recovery → request-id → cors (dev 模式宽松)
- /health 返回 {success:true, data:{version,mode}}
- main.go: config.Load → server.NewRouter → gin.Run
- 本地测试通过：curl :3001/health

[Story 0.1 Task 2 - part 2]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 4: 前端工程文件骨架（复制 web/default + 精简 package.json）

**Files:**
- Create: `ops-site/web/package.json`
- Create: `ops-site/web/bun.lock`
- Copy: `ops-site/web/{rsbuild.config.ts,postcss.config.mjs,tsconfig.json,tsconfig.app.json,tsconfig.node.json,components.json,knip.config.ts,vitest.config.ts,eslint.config.js,scripts/,public/,.prettierrc,.prettierignore,.node-version,.npmrc,index.html}`

- [ ] **Step 4.1: 复制工程文件**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
cp -r ../web/default/{rsbuild.config.ts,postcss.config.mjs,tsconfig.json,tsconfig.app.json,tsconfig.node.json,components.json,knip.config.ts,vitest.config.ts,eslint.config.js,scripts,public,index.html} web/
cp ../web/default/.prettierrc web/ 2>/dev/null || true
cp ../web/default/.prettierignore web/ 2>/dev/null || true
cp ../web/default/.node-version web/ 2>/dev/null || true
cp ../web/default/.npmrc web/ 2>/dev/null || true
```

Expected: `ls web/` 输出包含 `rsbuild.config.ts` / `tsconfig.json` / `scripts/` / `public/` / `index.html`

- [ ] **Step 4.2: 写精简版 package.json**

Create `ops-site/web/package.json`:

```json
{
  "name": "ops-site-web",
  "version": "0.1.0",
  "private": true,
  "type": "module",
  "scripts": {
    "dev": "rsbuild dev",
    "build": "rsbuild build",
    "build:check": "tsc -b && rsbuild build",
    "typecheck": "tsc -b",
    "lint": "eslint .",
    "preview": "rsbuild preview",
    "format:check": "prettier --check .",
    "format": "prettier --write .",
    "knip": "knip",
    "test": "vitest run",
    "test:watch": "vitest"
  },
  "dependencies": {
    "react": "^19.2.4",
    "react-dom": "^19.2.4",
    "@base-ui/react": "^1.4.1",
    "class-variance-authority": "^0.7.1",
    "clsx": "^2.1.1",
    "tailwind-merge": "^3.5.0",
    "lucide-react": "^1.7.0",
    "@tanstack/react-router": "^1.168.23",
    "@tanstack/react-query": "^5.95.2",
    "@tanstack/react-table": "^8.21.3",
    "@tanstack/react-virtual": "^3.13.18",
    "i18next": "^25.7.4",
    "react-i18next": "^16.5.2",
    "i18next-browser-languagedetector": "^8.2.0",
    "axios": "^1.13.6",
    "dayjs": "^1.11.19",
    "postcss": "^8.4.47",
    "sonner": "^2.0.7",
    "zod": "^4.3.6",
    "react-hook-form": "^7.71.0",
    "@hookform/resolvers": "^5.2.2",
    "@fontsource-variable/public-sans": "^5.2.7",
    "tw-animate-css": "^1.4.0"
  },
  "devDependencies": {
    "@rsbuild/core": "^2.0.1",
    "@rsbuild/plugin-react": "^2.0.0",
    "@tanstack/router-plugin": "^1.167.23",
    "@tanstack/react-query-devtools": "^5.95.2",
    "@tanstack/react-router-devtools": "^1.166.13",
    "@tanstack/eslint-plugin-query": "^5.95.2",
    "@tailwindcss/postcss": "^4.2.2",
    "tailwindcss": "^4.2.2",
    "typescript": "~5.9.3",
    "@types/react": "^19.2.14",
    "@types/react-dom": "^19.2.3",
    "@types/node": "^25.5.0",
    "eslint": "^10.1.0",
    "@eslint/js": "^10.0.1",
    "typescript-eslint": "^8.57.2",
    "eslint-plugin-react-hooks": "^7.0.1",
    "eslint-plugin-react-refresh": "^0.5.2",
    "globals": "^17.4.0",
    "prettier": "^3.8.1",
    "prettier-plugin-tailwindcss": "^0.7.2",
    "@trivago/prettier-plugin-sort-imports": "^6.0.2",
    "vitest": "^4.1.6",
    "knip": "^6.0.6",
    "shadcn": "^3.7.0"
  }
}
```

- [ ] **Step 4.3: 安装依赖**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/web
bun install
```

Expected: 生成 `bun.lock`，`node_modules/` 出现

- [ ] **Step 4.4: 校验工具链**

```bash
ls node_modules/@rsbuild/core
```

Expected: 输出 `@rsbuild/core` 目录内容（确认构建工具链到位）

- [ ] **Step 4.5: 提交前端工程文件骨架**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/web/
git commit -m "feat(ops-site): add frontend skeleton (web/default 工程文件)

- 复制 rsbuild.config / tsconfig / eslint / prettier / scripts / public
- 精简 package.json：14 项 deps（React 19 + Tailwind 4 + TanStack Router/Query/Table）
- devDeps：Rsbuild / TypeScript / ESLint / Prettier / Vitest
- 不复制 src/（业务代码重写） / bun.lock（重新生成）
- bun install 通过，工具链就绪

[Story 0.1 Task 3]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 5: 前端 src/ 最小骨架（路由 + 三段布局 + 设计 token）

**Files:**
- Create: `ops-site/web/src/main.tsx`
- Create: `ops-site/web/src/env.d.ts`
- Create: `ops-site/web/src/routes/__root.tsx`
- Create: `ops-site/web/src/routes/index.tsx`
- Create: `ops-site/web/src/routes/{portal,channel,dashboard,balance,token,modeltest}/index.tsx`
- Create: `ops-site/web/src/styles/tokens.css`
- Create: `ops-site/web/src/styles/global.css`

- [ ] **Step 5.1: 创建 src/ 目录树**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/web
mkdir -p src/{routes/{portal,channel,dashboard,balance,token,modeltest},components,features/{portal,channel,dashboard,balance,token,modeltest},api,i18n/locales,styles,lib}
```

- [ ] **Step 5.2: 复制 env.d.ts**

```bash
cp ../../web/default/src/env.d.ts src/
```

- [ ] **Step 5.3: 写 main.tsx（路由 + Query 入口）**

Create `ops-site/web/src/main.tsx`:

```tsx
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { RouterProvider, createRouter } from '@tanstack/react-router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { routeTree } from './routeTree.gen'
import './styles/global.css'

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 60_000,
      retry: 1,
    },
  },
})

const router = createRouter({
  routeTree,
  context: { queryClient },
})

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
)
```

- [ ] **Step 5.4: 写 __root.tsx（三段布局）**

Create `ops-site/web/src/routes/__root.tsx`:

```tsx
import { Outlet, createRootRoute } from '@tanstack/react-router'
import { Home, Settings, Activity, DollarSign, Key, TestTube } from 'lucide-react'

export const Route = createRootRoute({
  component: RootLayout,
})

function RootLayout() {
  return (
    <div className="flex h-screen bg-slate-50">
      {/* Sidebar */}
      <aside className="w-64 bg-white border-r border-slate-200 flex flex-col">
        <div className="p-6 border-b border-slate-200">
          <h1 className="text-xl font-bold text-slate-800">ops-site</h1>
          <p className="text-sm text-slate-500">V1 Dev Mode</p>
        </div>
        <nav className="flex-1 p-4 space-y-1">
          <NavItem href="/" icon={<Home size={20} />} label="号池入口" />
          <NavItem href="/channel" icon={<Settings size={20} />} label="渠道管理" />
          <NavItem href="/dashboard" icon={<Activity size={20} />} label="报错大屏" />
          <NavItem href="/balance" icon={<DollarSign size={20} />} label="余额监控" />
          <NavItem href="/token" icon={<Key size={20} />} label="令牌管理" />
          <NavItem href="/modeltest" icon={<TestTube size={20} />} label="模型测试" />
        </nav>
      </aside>

      {/* Main Content */}
      <div className="flex-1 flex flex-col">
        {/* Topbar */}
        <header className="h-16 bg-white border-b border-slate-200 flex items-center px-6">
          <span className="text-slate-600">ops-site V1 开发环境</span>
        </header>

        {/* Main */}
        <main className="flex-1 overflow-auto p-6">
          <Outlet />
        </main>
      </div>
    </div>
  )
}

function NavItem({ href, icon, label }: { href: string; icon: React.ReactNode; label: string }) {
  return (
    <a
      href={href}
      className="flex items-center gap-3 px-4 py-2 rounded-lg text-slate-700 hover:bg-slate-100 transition-colors"
    >
      {icon}
      <span>{label}</span>
    </a>
  )
}
```

- [ ] **Step 5.5: 写首页占位**

Create `ops-site/web/src/routes/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/')({
  component: HomePage,
})

function HomePage() {
  return (
    <div className="max-w-4xl">
      <h2 className="text-2xl font-bold text-slate-800 mb-4">ops-site V1 dev mode</h2>
      <p className="text-slate-600">环境就绪。后续 Story 将填充 6 页业务功能。</p>
    </div>
  )
}
```

- [ ] **Step 5.6: 写 6 个子路由占位**

Create `ops-site/web/src/routes/portal/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/portal/')({
  component: () => <h1 className="text-2xl font-bold">号池入口 (placeholder)</h1>,
})
```

Create `ops-site/web/src/routes/channel/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/channel/')({
  component: () => <h1 className="text-2xl font-bold">渠道管理 (placeholder)</h1>,
})
```

Create `ops-site/web/src/routes/dashboard/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/dashboard/')({
  component: () => <h1 className="text-2xl font-bold">报错大屏 (placeholder)</h1>,
})
```

Create `ops-site/web/src/routes/balance/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/balance/')({
  component: () => <h1 className="text-2xl font-bold">余额监控 (placeholder)</h1>,
})
```

Create `ops-site/web/src/routes/token/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/token/')({
  component: () => <h1 className="text-2xl font-bold">令牌管理 (placeholder)</h1>,
})
```

Create `ops-site/web/src/routes/modeltest/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/modeltest/')({
  component: () => <h1 className="text-2xl font-bold">模型测试 (placeholder)</h1>,
})
```


- [ ] **Step 5.7: 写设计 token CSS variables**

Create `ops-site/web/src/styles/tokens.css`:

```css
/* 设计 token — 抽取自 ops-site/prototypes/html/号池入口.html */
:root {
  /* Slate 调色板 */
  --ops-color-slate-50: #f8fafc;
  --ops-color-slate-100: #f1f5f9;
  --ops-color-slate-200: #e2e8f0;
  --ops-color-slate-300: #cbd5e1;
  --ops-color-slate-400: #94a3b8;
  --ops-color-slate-500: #64748b;
  --ops-color-slate-600: #475569;
  --ops-color-slate-700: #334155;
  --ops-color-slate-800: #1e293b;
  --ops-color-slate-900: #0f172a;

  /* Blue 调色板 */
  --ops-color-blue-50: #eff6ff;
  --ops-color-blue-100: #dbeafe;
  --ops-color-blue-500: #3b82f6;
  --ops-color-blue-600: #2563eb;
  --ops-color-blue-700: #1d4ed8;

  /* 7 色 badge */
  --ops-badge-green: #10b981;
  --ops-badge-yellow: #f59e0b;
  --ops-badge-red: #ef4444;
  --ops-badge-purple: #8b5cf6;
  --ops-badge-orange: #f97316;
  --ops-badge-gray: #6b7280;
  --ops-badge-blue: #3b82f6;

  /* 圆角 */
  --ops-radius-sm: 6px;
  --ops-radius-md: 8px;
  --ops-radius-lg: 12px;

  /* 阴影 */
  --ops-shadow-sm: 0 1px 2px 0 rgba(0, 0, 0, 0.05);
  --ops-shadow-md: 0 4px 6px -1px rgba(0, 0, 0, 0.1);

  /* 字体 */
  --ops-font-sans: 'Noto Sans SC', 'Public Sans Variable', system-ui, -apple-system, sans-serif;
}
```

- [ ] **Step 5.8: 写 global.css（Tailwind 4 + token 映射）**

Create `ops-site/web/src/styles/global.css`:

```css
@import 'tw-animate-css';
@import './tokens.css';
@import '@fontsource-variable/public-sans';

@theme inline {
  --color-slate-50: var(--ops-color-slate-50);
  --color-slate-100: var(--ops-color-slate-100);
  --color-slate-200: var(--ops-color-slate-200);
  --color-slate-300: var(--ops-color-slate-300);
  --color-slate-400: var(--ops-color-slate-400);
  --color-slate-500: var(--ops-color-slate-500);
  --color-slate-600: var(--ops-color-slate-600);
  --color-slate-700: var(--ops-color-slate-700);
  --color-slate-800: var(--ops-color-slate-800);
  --color-slate-900: var(--ops-color-slate-900);

  --color-blue-50: var(--ops-color-blue-50);
  --color-blue-100: var(--ops-color-blue-100);
  --color-blue-500: var(--ops-color-blue-500);
  --color-blue-600: var(--ops-color-blue-600);
  --color-blue-700: var(--ops-color-blue-700);

  --radius-sm: var(--ops-radius-sm);
  --radius-md: var(--ops-radius-md);
  --radius-lg: var(--ops-radius-lg);

  --shadow-sm: var(--ops-shadow-sm);
  --shadow-md: var(--ops-shadow-md);
}

body {
  font-family: var(--ops-font-sans);
  font-feature-settings: 'rlig' 1, 'calt' 1;
}
```

- [ ] **Step 5.9: 启动前端 dev server**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/web
bun run dev
```

Expected: 日志输出 `Local: http://localhost:3000/`

- [ ] **Step 5.10: 浏览器验证三段布局**

打开 `http://localhost:3000/`，验证：
- Sidebar 含 6 个 nav（号池入口 / 渠道管理 / 报错大屏 / 余额监控 / 令牌管理 / 模型测试）+ lucide-react 图标
- Topbar 显示 "ops-site V1 开发环境"
- Main 区域显示 "ops-site V1 dev mode" + "环境就绪"
- 浏览器开发者工具 → Elements → `<body>` computed style → `font-family` 包含 "Noto Sans SC"

- [ ] **Step 5.11: 运行 typecheck + lint**

```bash
bun run typecheck
bun run lint
```

Expected: 两者均 PASS（无错误）

按 Ctrl+C 停止 dev server。

- [ ] **Step 5.12: 提交前端 src/ 骨架**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/web/src/
git commit -m "feat(ops-site): add frontend src/ skeleton + 3-section layout

- main.tsx: RouterProvider + QueryClientProvider
- __root.tsx: sidebar (6 nav) + topbar + main (三段布局)
- index.tsx: 首页占位 (\"环境就绪\")
- portal/channel/dashboard/balance/token/modeltest: 6 子路由占位
- tokens.css: 设计 token (slate/blue 调色板 + 7 色 badge + 圆角 + 阴影)
- global.css: @theme inline 映射 token → Tailwind 4 + Noto Sans SC 字体
- 本地验证：三段布局可见 + typecheck/lint 通过

[Story 0.1 Task 4]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```


---

## Task 6: embed 前端产物 + 单二进制构建

**Files:**
- Create: `ops-site/internal/server/embed.go`
- Modify: `ops-site/internal/server/server.go` (添加静态资源路由)
- Create: `ops-site/internal/server/web_dist/.gitkeep`
- Create: `ops-site/scripts/build.sh`

- [ ] **Step 6.1: 写 embed.go（声明 embed.FS）**

Create `ops-site/internal/server/embed.go`:

```go
package server

import "embed"

//go:embed all:web_dist
var WebDist embed.FS
```

- [ ] **Step 6.2: 创建空目录 placeholder**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
mkdir -p internal/server/web_dist
touch internal/server/web_dist/.gitkeep
```

- [ ] **Step 6.3: 在 server.go 注册静态资源路由**

Edit `ops-site/internal/server/server.go`，在 `r.GET("/health", ...)` 后追加：

```go
	// 静态资源：/assets/* → embed://web_dist/assets/*
	sub, err := fs.Sub(WebDist, "web_dist")
	if err == nil {
		r.StaticFS("/assets", http.FS(sub))
	}

	// SPA fallback：所有未匹配路径返回 index.html
	r.NoRoute(func(c *gin.Context) {
		data, err := WebDist.ReadFile("web_dist/index.html")
		if err != nil {
			c.String(http.StatusNotFound, "index.html not found")
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})

	return r
}
```

并在文件顶部 `import` 块追加：

```go
	"io/fs"
```

- [ ] **Step 6.4: 写构建脚本**

Create `ops-site/scripts/build.sh`:

```bash
#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

echo "==> Building frontend..."
cd web
bun run build

echo "==> Syncing frontend dist to internal/server/web_dist..."
cd ..
rm -rf internal/server/web_dist/*
cp -r web/dist/* internal/server/web_dist/
touch internal/server/web_dist/.gitkeep

echo "==> Building Go binary..."
mkdir -p bin
go build -o bin/ops-site ./cmd/ops-site

echo "==> Done! Binary: bin/ops-site"
```

- [ ] **Step 6.5: 赋予脚本执行权限**

```bash
chmod +x ops-site/scripts/build.sh
```

- [ ] **Step 6.6: 执行构建**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
./scripts/build.sh
```

Expected: 
- 日志输出 `Building frontend...` → `Syncing...` → `Building Go binary...` → `Done! Binary: bin/ops-site`
- `ls bin/` 输出 `ops-site`

- [ ] **Step 6.7: 测试单二进制**

```bash
./bin/ops-site
```

另开终端：
```bash
curl http://localhost:3001/
```

Expected: 返回 HTML（`<!DOCTYPE html>`）

```bash
curl http://localhost:3001/health
```

Expected: 返回 JSON `{"success":true,...}`

按 Ctrl+C 停止服务器。

- [ ] **Step 6.8: 提交 embed + 构建脚本**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/server/embed.go \
         ops-site/internal/server/server.go \
         ops-site/internal/server/web_dist/.gitkeep \
         ops-site/scripts/build.sh
git commit -m "feat(ops-site): add frontend embed + build script

- embed.go: //go:embed all:web_dist + WebDist embed.FS
- server.go: r.StaticFS(/assets) + r.NoRoute(SPA fallback)
- web_dist/.gitkeep: 空目录 placeholder（避免 embed 编译失败）
- scripts/build.sh: bun build → sync dist → go build（单二进制）
- 本地验证：bin/ops-site 启动 → curl :3001/ 返回 HTML

[Story 0.1 Task 5]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```


---

## Task 7: Dockerfile（multi-stage）

**Files:**
- Create: `ops-site/Dockerfile`
- Create: `ops-site/.dockerignore`

- [ ] **Step 7.1: 写 Dockerfile**

Create `ops-site/Dockerfile`:

```dockerfile
# Stage 1: Build frontend
FROM oven/bun:latest AS builder-frontend

WORKDIR /build
COPY web/package.json web/bun.lock* ./
RUN echo '[install]' > bunfig.toml \
    && echo 'registry = "https://registry.npmmirror.com/"' >> bunfig.toml \
    && bun install
COPY web/ ./
RUN bun run build

# Stage 2: Build Go binary
FROM library/golang:alpine AS builder-go

ENV GO111MODULE=on CGO_ENABLED=0 \
    GOPROXY=https://goproxy.cn,direct

WORKDIR /build

# Copy Go modules first (for caching)
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Copy source
COPY . .
COPY --from=builder-frontend /build/dist ./internal/server/web_dist

# Build
RUN --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags "-s -w" -o ops-site ./cmd/ops-site

# Stage 3: Runtime
FROM library/debian:bookworm-slim

RUN sed -i 's|deb.debian.org|mirrors.tencentyun.com|g' /etc/apt/sources.list.d/debian.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates

COPY --from=builder-go /build/ops-site /

EXPOSE 3001
WORKDIR /data
ENTRYPOINT ["/ops-site"]
```

- [ ] **Step 7.2: 写 .dockerignore**

Create `ops-site/.dockerignore`:

```
data/
*.db
bin/
web/node_modules/
web/dist/
.env
internal/server/web_dist/*
!internal/server/web_dist/.gitkeep
```

- [ ] **Step 7.3: 构建 Docker 镜像**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
docker build -t ops-site:dev -f ops-site/Dockerfile ops-site/
```

Expected: 构建成功，最后一行 `Successfully tagged ops-site:dev`

- [ ] **Step 7.4: 提交 Dockerfile**

```bash
git add ops-site/Dockerfile ops-site/.dockerignore
git commit -m "feat(ops-site): add multi-stage Dockerfile

- Stage 1: oven/bun:latest 编译前端（bun build）
- Stage 2: golang:alpine 编译 Go（go build -ldflags \"-s -w\"）
- Stage 3: debian:bookworm-slim 运行时（COPY 二进制 + ca-certificates）
- EXPOSE 3001 + ENTRYPOINT /ops-site
- .dockerignore: 排除 data/ / bin/ / node_modules/ / dist/ / .env
- 本地验证：docker build -t ops-site:dev 成功

[Story 0.1 Task 6]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 8: README + dev runbook

**Files:**
- Create: `ops-site/README.md`

- [ ] **Step 8.1: 写 README**

Create `ops-site/README.md`:

```markdown
# ops-site — AI 运营管理子站

> ⚠️ **开发者注意**: 本子站受 `ops-site/CLAUDE.md` 10 条铁律 + 架构文档约束；先读再动手。

## Quick Start（本地启动）

从 monorepo 根 `extends/new-api/` 执行：

```bash
# 1. 准备配置
cd ops-site
cp .env.example .env

# 2. 启动前端 dev server（终端 A）
cd web
bun install
bun run dev
# 访问 http://localhost:3000

# 3. 启动后端（终端 B）
cd ops-site
go run ./cmd/ops-site
# 访问 http://localhost:3001/health
```

## Build（构建单二进制）

```bash
cd ops-site
./scripts/build.sh
# 产出：bin/ops-site（含前端 embed）

# 运行
./bin/ops-site
```

## Project Layout

**后端（Go）**:
- `cmd/ops-site/main.go` — 启动入口
- `internal/server/` — Gin 路由 + middleware
- `internal/handler/` — HTTP handlers（6 模块：portal/channel/dashboard/balance/token/modeltest）
- `internal/service/` — 业务服务层（probe/degradation/aggregator/balancepoll/selfcheck/archiver/alerter/auditor）
- `internal/repo/` — 数据访问（opsdb 自有库 + mainstation 主站只读）
- `internal/upstream/` — 跨进程调用（adminclient/sqlexecclient/providerclient）
- `internal/cron/` — 调度器封装
- `internal/secret/` — secret 加密存储
- `internal/schemaassert/` — 启动期 schema 漂移断言
- `internal/config/` — 配置加载
- `migrations/` — DDL 迁移脚本

**前端（React）**:
- `web/src/routes/` — TanStack Router file-based 路由（6 页）
- `web/src/components/` — 跨 page 复用 UI 组件
- `web/src/features/<domain>/` — 业务组件 + hooks + api（按模块分组）
- `web/src/lib/` — 纯函数工具
- `web/src/api/` — 全局 axios + queryClient
- `web/src/i18n/locales/` — 国际化词条（zh/en）
- `web/src/styles/` — 设计 token + global styles

## 架构文档

- [PRD](../docs/bmad/prd/prd-ops-site-20260602/prd.md)
- [Architecture](../docs/bmad/architecture/architecture-ops-site-20260602/architecture.md)
- [Briefs](../docs/bmad/briefs/brief-ops-site-20260602/brief.md)
- [原型 HTML](prototypes/html/)
- [10 条铁律](CLAUDE.md)
```

- [ ] **Step 8.2: 提交 README**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/README.md
git commit -m "docs(ops-site): add README + dev runbook

- Quick Start: 本地启动步骤（前端 + 后端）
- Build: scripts/build.sh → bin/ops-site 单二进制
- Project Layout: 后端五层 + 前端 src/ 目录用途
- 架构文档引用（PRD / Architecture / Briefs / 原型 / 铁律）

[Story 0.1 Task 7]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```


---

## Task 9: 项目级 .gitignore 收尾

**Files:**
- Modify: `.gitignore`

- [ ] **Step 9.1: 在 .gitignore 追加 ops-site 专用规则**

Edit `/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/.gitignore`，在文件末尾追加：

```
# ops-site 专用规则
ops-site/data/
ops-site/bin/
ops-site/web/dist/
ops-site/internal/server/web_dist/
ops-site/.env
```

注意：`.env.example` 不要忽略（已提交进 git）

- [ ] **Step 9.2: 校验 git status**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git status --short
```

Expected: 不出现 `ops-site/data/` / `ops-site/bin/` / `ops-site/web/dist/` / `ops-site/internal/server/web_dist/` 噪音（如果有，说明 .gitignore 未生效，检查路径）

- [ ] **Step 9.3: 提交 .gitignore**

```bash
git add .gitignore
git commit -m "chore: add ops-site rules to .gitignore

- ops-site/data/（SQLite + 归档库）
- ops-site/bin/（构建产物）
- ops-site/web/dist/（前端构建产物）
- ops-site/internal/server/web_dist/（embed 同步目标）
- ops-site/.env（运行时配置，不提交）

保留 .env.example 提交（模板）

[Story 0.1 Task 8]

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 10: 完整性验证与 Story 收尾

**Files:**
- Run integration tests

- [ ] **Step 10.1: 完整 AC 验证 — 后端启动 + /health**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go run ./cmd/ops-site
```

另开终端：
```bash
curl http://localhost:3001/health
```

Expected output:
```json
{"success":true,"data":{"version":"dev","mode":"dev"}}
```

AC-1 ✅（后端启动在 :3001 + /health 返回 JSON）

- [ ] **Step 10.2: 完整 AC 验证 — 前端三段布局**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/web
bun run dev
```

打开浏览器 `http://localhost:3000/`，验证：
- Sidebar 含 6 个 nav（号池入口 / 渠道管理 / 报错大屏 / 余额监控 / 令牌管理 / 模型测试）
- Topbar 显示 "ops-site V1 开发环境"
- Main 区域显示 "ops-site V1 dev mode" + "环境就绪"

AC-1 ✅（前端首页渲染三段布局占位）

- [ ] **Step 10.3: 完整 AC 验证 — go.mod 路径与依赖**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
head -5 go.mod
```

Expected output（前 5 行）:
```
module github.com/QuantumNous/new-api/ops-site

go 1.25.1

require (
```

```bash
grep "replace github.com/QuantumNous/new-api" go.mod
```

Expected output:
```
replace github.com/QuantumNous/new-api => ../
```

```bash
grep "github.com/gin-gonic/gin" go.mod
grep "gorm.io/gorm" go.mod
grep "github.com/glebarez/sqlite" go.mod
grep "github.com/go-co-op/gocron" go.mod
```

Expected: 4 个依赖都在 go.mod 中，版本 v1.9.1 / v1.25.2 / v1.9.0 / v2.x.x

AC-2 ✅（go.mod 路径 + 依赖版本正确 + replace 指令存在）

- [ ] **Step 10.4: 完整 AC 验证 — 前端依赖白名单**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/web
grep "react" package.json | head -2
grep "tailwindcss" package.json
grep "@tanstack/react-router" package.json
grep "lucide-react" package.json
```

Expected: 上述依赖都在 package.json 中

```bash
grep "@hugeicons" package.json
grep "@lobehub/icons" package.json
grep "react-icons" package.json
```

Expected: 上述 3 个依赖**不在** package.json 中（输出为空）

AC-3 ✅（前端依赖白名单正确 + 禁止引入项已排除）

- [ ] **Step 10.5: 完整 AC 验证 — README dev runbook**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
grep -E "Quick Start|Build|Project Layout" README.md
```

Expected output: 3 段标题都在

AC-4 ✅（README 含本地启动 / 构建 / 目录说明）

- [ ] **Step 10.6: 运行所有 Go 测试**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test ./... -v
```

Expected: `PASS`（config_test.go 3 个测试通过）

- [ ] **Step 10.7: 前端 lint + typecheck**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site/web
bun run lint
bun run typecheck
```

Expected: 两者均无错误

- [ ] **Step 10.8: 构建验证**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
./scripts/build.sh
./bin/ops-site &
sleep 2
curl http://localhost:3001/
curl http://localhost:3001/health
pkill ops-site
```

Expected: 
- `curl :3001/` 返回 HTML（前端 index.html embed 生效）
- `curl :3001/health` 返回 JSON

- [ ] **Step 10.9: Docker 构建验证**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
docker build -t ops-site:story-0.1 -f ops-site/Dockerfile ops-site/
```

Expected: 构建成功

- [ ] **Step 10.10: 最终提交（Story 0.1 完成标记）**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git log --oneline -10
```

Expected: 最近 10 条 commit 包含 Story 0.1 的 8 个 Task 提交

创建 Story 完成标记：

```bash
git tag -a story-0.1-done -m "Story 0.1: 项目骨架与开发环境 — 完成

- 后端：Go module + Gin + /health + 五层目录 + 配置加载
- 前端：React 19 + Tailwind 4 + TanStack Router + 三段布局 + 设计 token
- 构建：单二进制 embed + Dockerfile + README
- 测试：config_test 通过 + lint/typecheck 通过
- 验证：4 AC 全部通过

Next: Story 0.2 (自有库初始化与 schema 断言)"

git push origin story-0.1-done
```

---

## 🎯 Story 0.1 Implementation Complete

**交付物清单：**

1. ✅ 后端 Go module + 目录骨架（handler/service/repo/upstream/cron 五层）
2. ✅ 配置加载（`.env` + 强类型 struct + 启动期校验 + 测试覆盖）
3. ✅ Gin 服务器 + `/health` endpoint（middleware: recovery → request-id → cors）
4. ✅ 前端工程文件骨架（复制 `web/default` 工程文件 + 精简 `package.json`）
5. ✅ 前端 `src/` 最小骨架（路由 + 三段布局 + 设计 token）
6. ✅ embed 前端产物 + 单二进制构建（`go:embed` + `scripts/build.sh`）
7. ✅ Dockerfile（multi-stage）
8. ✅ README + dev runbook
9. ✅ .gitignore 收尾
10. ✅ 完整性验证（4 AC + 测试 + 构建 + Docker）

**验证通过：**
- AC-1: 本地启动 ✅（后端 :3001/health + 前端三段布局）
- AC-2: go.mod 路径与依赖 ✅
- AC-3: 前端依赖白名单 ✅
- AC-4: README dev runbook ✅

**下一步：**
- Story 0.2: 自有库初始化与 schema 断言（12 张表 baseline + 启动期漂移校验）

