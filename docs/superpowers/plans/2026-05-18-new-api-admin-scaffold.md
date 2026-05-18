# New-API Admin 脚手架实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `d:/Workspace/Project/GoProjects/ydy/new-api-admin` 创建一个全新独立项目（与 new-api 兄弟目录），完成可运行的 Go + React 脚手架，6 个 Gate 全部通过，Git 仓库初始化完成但不 push。

**Architecture:** Go 1.25.1 + Gin + GORM v2（仅 PG），完整七层目录（router/controller/service/model/middleware/common/dto/constant），前端从 new-api/web/default 复制并清空业务页面，单二进制通过 `go:embed` 嵌入前端 dist；端口 3003，连接 new-api 同一 PostgreSQL 实例（postgresql://root:123456@localhost:5432/new-api），暂不鉴权。

**Tech Stack:** Go 1.25.1, Gin v1.9, GORM v2 (driver/postgres), godotenv, go-redis/v8, uuid; React 19, Rsbuild, Base UI, Tailwind 4, TanStack Router/Query, i18next, Bun, Axios.

**Spec:** `d:/Workspace/Project/GoProjects/ydy/new-api/new-api/docs/superpowers/specs/2026-05-18-new-api-admin-scaffold-design.md` (commit 3e855c0dc)

---

## 文件结构总览

新项目根：`d:/Workspace/Project/GoProjects/ydy/new-api-admin/`

**Go 后端文件：**

| 文件 | 职责 |
|---|---|
| `main.go` | 入口、embed dist、InitResources、graceful shutdown |
| `go.mod` / `go.sum` | module = `cnb.cool/lingmiaoai/PRO/new-api-admin` |
| `router/main.go` | `SetRouter(engine)` + middleware 链 + API + SPA fallback |
| `controller/health.go` | `GET /api/v1/health`（DB ping + 可选 Redis ping） |
| `controller/version.go` | `GET /api/v1/version` |
| `service/README.md` | 占位 |
| `model/main.go` | `InitDB` / `CloseDB` / 全局 `DB` / 跨 DB 兼容变量 |
| `model/README.md` | admin_* + newapi_*_readonly 约定 |
| `middleware/main.go` | RequestID / Recover / CORS / Logger |
| `middleware/auth.go` | 占位 + TODO 注释 |
| `common/constants.go` | `Version` / `StartTime` |
| `common/env.go` | `GetEnv` / `GetEnvOrDefault` / `GetEnvBool` / `GetEnvInt` |
| `common/json.go` | Marshal / Unmarshal / DecodeJson 包装（Rule 1） |
| `common/logger.go` | SysLog / SysError / FatalLog |
| `common/redis.go` | InitRedisClient（可选） |
| `dto/common.go` | HealthResponse / VersionResponse / ApiResponse |
| `constant/context_keys.go` | RequestIDKey 等常量 |

**前端文件：** 详见 Task 11+

**配置/构建文件：** `.gitignore` / `.env.example` / `.env.local` / `Makefile` / `Dockerfile` / `README.md` / `CHANGELOG.md` / `CLAUDE.md`

---

## 实施约定

- **工作目录**：除 Task 1 外，所有命令默认在 `d:/Workspace/Project/GoProjects/ydy/new-api-admin/` 下执行。
- **Shell**：bash（Windows MSYS2/Git Bash），Unix 路径分隔符。
- **测试策略**：脚手架阶段不写单元测试用例（Spec §6.3 已明确）。每个 Task 的"验证"步骤是手动 build + 运行检查；Gate 阶段（Task 18-23）是端到端验收。
- **提交策略**：每个 Task 完成后 commit 一次，commit message 用 conventional commits（feat/chore/docs）。
- **Git 初始化**：在 Task 1 就 `git init`，过程中持续 commit；最后一步（Task 23）配置 remote 但**不 push**。

---

## Task 1：创建项目目录与 git init

**Files:**
- Create: `d:/Workspace/Project/GoProjects/ydy/new-api-admin/`
- Create: `new-api-admin/.gitignore`

- [ ] **Step 1：创建项目根目录**

```bash
mkdir -p d:/Workspace/Project/GoProjects/ydy/new-api-admin
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
```

- [ ] **Step 2：git init + main 分支**

```bash
git init
git branch -M main
```

预期输出：`Initialized empty Git repository in .../new-api-admin/.git/`

- [ ] **Step 3：写 .gitignore**

Create `.gitignore`:

```gitignore
# Go
bin/
*.exe
*.test
*.out
vendor/

# Env
.env
.env.local
.env.*.local

# Logs
*.log
logs/

# IDE
.idea/
.vscode/
*.swp

# OS
.DS_Store
Thumbs.db

# Frontend - bun
web/default/node_modules/
web/default/.rsbuild/
web/default/.cache/

# Frontend - dist 总体忽略，但保留 stub 文件以解决 go embed 鸡生蛋
web/default/dist/*
!web/default/dist/.gitkeep
!web/default/dist/index.html

# Frontend 自动生成
web/default/src/routeTree.gen.ts
```

- [ ] **Step 4：commit**

```bash
git add .gitignore
git commit -m "chore: init repo with .gitignore"
```

预期：`[main (root-commit) <hash>] chore: init repo with .gitignore`

---

## Task 2：初始化 Go module 与基础依赖

**Files:**
- Create: `go.mod`
- Create: `go.sum`（由 `go mod tidy` 生成）

- [ ] **Step 1：go mod init**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
go mod init cnb.cool/lingmiaoai/PRO/new-api-admin
```

预期：生成 `go.mod`，第一行为 `module cnb.cool/lingmiaoai/PRO/new-api-admin`，含 `go 1.25.1`。

- [ ] **Step 2：拉取依赖**

```bash
go get github.com/gin-gonic/gin@v1.9.1
go get github.com/gin-contrib/cors@v1.7.2
go get gorm.io/gorm@v1.25.2
go get gorm.io/driver/postgres@v1.5.2
go get github.com/joho/godotenv@v1.5.1
go get github.com/go-redis/redis/v8@v8.11.5
go get github.com/google/uuid@v1.6.0
```

预期：每条命令输出 `go: added <pkg> <ver>`；`go.sum` 自动生成。

- [ ] **Step 3：验证 go build 空项目（暂时无 main.go，仅验证 mod 有效）**

```bash
go mod tidy
```

预期：无报错（此时尚无 .go 源文件，tidy 不会清理依赖）。

- [ ] **Step 4：commit**

```bash
git add go.mod go.sum
git commit -m "chore: init go module and base deps"
```

---

## Task 3：写入项目 CLAUDE.md（继承强制规则）

**Files:**
- Create: `CLAUDE.md`

- [ ] **Step 1：写入 CLAUDE.md**

Create `CLAUDE.md`:

```markdown
# CLAUDE.md — Project Conventions for new-api-admin

## Overview

new-api-admin 是 new-api（AI API 网关）的运管/管理后台，独立项目、独立部署。
读取 new-api 的 PostgreSQL 数据，并维护自身 admin_* 业务表。

## Tech Stack

- Backend: Go 1.25.1, Gin, GORM v2 (PostgreSQL only)
- Frontend: React 19, Rsbuild, Base UI, Tailwind 4, TanStack Router/Query, i18next
- Package manager (frontend): Bun
- Cache: Redis (optional)

## Architecture

Layered: Router -> Controller -> Service -> Model

Directory layout mirrors new-api for cognitive consistency:
router/ controller/ service/ model/ middleware/ common/ dto/ constant/

Frontend: web/default/ (Bun + Rsbuild)
Binary embeds web/default/dist/ via go:embed.

## Rules

### Rule 1: JSON — Use common/json.go

All JSON marshal/unmarshal MUST go through `common/json.go` wrappers
(Marshal / Unmarshal / UnmarshalJsonStr / DecodeJson).
Do NOT directly call `encoding/json` in business code.

### Rule 2: Database — PostgreSQL only

Only PostgreSQL is supported. Use GORM abstractions; for raw SQL,
use double-quoted column names (PG syntax) and PG boolean literals.
Keep `common.UsingPostgreSQL = true` switch for future extensibility.

### Rule 3: Frontend — Use Bun

bun install / bun run dev / bun run build.

### R-Admin-1: new-api tables are READ-ONLY

When mirroring new-api tables in `model/`, name files `newapi_*_readonly.go`
and use only Find/First/Where. Code review must verify no write ops on these structs.

### R-Admin-2: New tables MUST be prefixed `admin_`

Avoid namespace collision with new-api tables.

### Rule 4: Protected Identity

Do NOT remove or modify references to nеw-аρi or QuаntumΝоuѕ.
new-api-admin is a downstream product; upstream attribution must be preserved.
```

- [ ] **Step 2：commit**

```bash
git add CLAUDE.md
git commit -m "docs: add project CLAUDE.md with inherited rules"
```

---

## Task 4：写入 .env.example 与本地 .env.local

**Files:**
- Create: `.env.example`
- Create: `.env.local`（gitignored）

- [ ] **Step 1：写 .env.example**

Create `.env.example`:

```bash
# 服务端口
PORT=3003

# 数据库（PostgreSQL，连接 new-api 同一实例同一库）
SQL_DSN=postgresql://root:123456@localhost:5432/new-api

# Redis（可选；未配置则禁用缓存层）
REDIS_CONN_STRING=redis://:@localhost:6379

# 会话/JWT 密钥（占位，鉴权落地后启用）
SESSION_SECRET=local-dev-secret-change-in-production

# 时区
TZ=Asia/Shanghai

# 调试
DEBUG=false
GIN_MODE=debug

# CORS（可选；生产收紧）
ALLOWED_ORIGINS=*
```

- [ ] **Step 2：写 .env.local（gitignored）**

Create `.env.local`：

```bash
PORT=3003
SQL_DSN=postgresql://root:123456@localhost:5432/new-api
REDIS_CONN_STRING=redis://:@localhost:6379
SESSION_SECRET=local-dev-secret-change-in-production
TZ=Asia/Shanghai
DEBUG=true
GIN_MODE=debug
ALLOWED_ORIGINS=*
```

- [ ] **Step 3：commit（仅 .env.example 入仓）**

```bash
git add .env.example
git commit -m "chore: add .env.example with required config keys"
```

注：`.env.local` 已被 `.gitignore` 忽略，不会被 add。

---

## Task 5：实现 common/ 工具层

**Files:**
- Create: `common/constants.go`
- Create: `common/env.go`
- Create: `common/json.go`
- Create: `common/logger.go`
- Create: `common/redis.go`

- [ ] **Step 1：写 common/constants.go**

Create `common/constants.go`:

```go
package common

import "time"

const Version = "0.1.0"

var (
	StartTime  = time.Now()
	BuildTime  = "" // 编译时通过 -ldflags 注入
	GitCommit  = "" // 编译时通过 -ldflags 注入

	// UsingPostgreSQL 标识当前使用 PG（保留位，用于跨 DB 兼容扩展）
	UsingPostgreSQL = true

	// MemoryCacheEnabled / RedisEnabled 由 InitRedisClient 设置
	RedisEnabled       = false
	MemoryCacheEnabled = false

	DebugEnabled = false
)
```

- [ ] **Step 2：写 common/env.go**

Create `common/env.go`:

```go
package common

import (
	"os"
	"strconv"
	"strings"
)

func GetEnv(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

func GetEnvOrDefault(key, def string) string {
	v := GetEnv(key)
	if v == "" {
		return def
	}
	return v
}

func GetEnvBool(key string, def bool) bool {
	v := GetEnv(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func GetEnvInt(key string, def int) int {
	v := GetEnv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
```

- [ ] **Step 3：写 common/json.go（Rule 1 强制）**

Create `common/json.go`:

```go
package common

import (
	"bytes"
	"encoding/json"
	"io"
)

func Marshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

func Unmarshal(data []byte, v any) error {
	return json.Unmarshal(data, v)
}

func UnmarshalJsonStr(data string, v any) error {
	return json.Unmarshal([]byte(data), v)
}

func DecodeJson(reader io.Reader, v any) error {
	return json.NewDecoder(reader).Decode(v)
}

func GetJsonType(data json.RawMessage) string {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return "unknown"
	}
	switch trimmed[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	default:
		return "number"
	}
}
```

- [ ] **Step 4：写 common/logger.go**

Create `common/logger.go`:

```go
package common

import (
	"fmt"
	"log"
	"os"
)

func init() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
}

func SysLog(msg string) {
	log.Printf("[INFO]  %s", msg)
}

func SysError(msg string) {
	log.Printf("[ERROR] %s", msg)
}

func SysWarn(msg string) {
	log.Printf("[WARN]  %s", msg)
}

func SysDebug(msg string) {
	if DebugEnabled {
		log.Printf("[DEBUG] %s", msg)
	}
}

func FatalLog(msg string) {
	log.Printf("[FATAL] %s", msg)
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
```

- [ ] **Step 5：写 common/redis.go**

Create `common/redis.go`:

```go
package common

import (
	"context"
	"time"

	"github.com/go-redis/redis/v8"
)

var RDB *redis.Client

func InitRedisClient() error {
	connStr := GetEnv("REDIS_CONN_STRING")
	if connStr == "" {
		SysLog("REDIS_CONN_STRING not set, skipping Redis init")
		return nil
	}

	opt, err := redis.ParseURL(connStr)
	if err != nil {
		return err
	}
	RDB = redis.NewClient(opt)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := RDB.Ping(ctx).Err(); err != nil {
		return err
	}

	RedisEnabled = true
	SysLog("Redis connected")
	return nil
}

func CloseRedis() {
	if RDB != nil {
		_ = RDB.Close()
	}
}
```

- [ ] **Step 6：验证 common/ 包编译**

```bash
go build ./common/...
```

预期：无输出，编译成功。

- [ ] **Step 7：commit**

```bash
git add common/
git commit -m "feat(common): add constants/env/json/logger/redis utilities"
```

---

## Task 6：实现 constant/ 与 dto/ 层

**Files:**
- Create: `constant/context_keys.go`
- Create: `dto/common.go`

- [ ] **Step 1：写 constant/context_keys.go**

Create `constant/context_keys.go`:

```go
package constant

// HTTP 头与 gin Context key
const (
	HeaderRequestID = "X-Request-Id"

	CtxKeyRequestID = "request_id"
	CtxKeyStartTime = "start_time"
)
```

- [ ] **Step 2：写 dto/common.go**

Create `dto/common.go`:

```go
package dto

// ApiResponse 是统一的 API 响应包装。
// 业务接口返回时建议都包一层，便于前端统一处理。
type ApiResponse[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Data    T      `json:"data,omitempty"`
}

// HealthCheck 单项健康状态
type HealthCheck struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// HealthResponse 健康检查响应体
type HealthResponse struct {
	Status  string                 `json:"status"`           // ok | degraded
	Version string                 `json:"version"`
	Checks  map[string]HealthCheck `json:"checks"`
}

// VersionResponse 版本信息响应体
type VersionResponse struct {
	Version   string `json:"version"`
	BuildTime string `json:"build_time,omitempty"`
	GitCommit string `json:"git_commit,omitempty"`
	StartedAt string `json:"started_at"`
}
```

- [ ] **Step 3：验证编译**

```bash
go build ./constant/... ./dto/...
```

预期：无输出，编译成功。

- [ ] **Step 4：commit**

```bash
git add constant/ dto/
git commit -m "feat: add constant and dto packages"
```

---

## Task 7：实现 model/ 层（DB 初始化）

**Files:**
- Create: `model/main.go`
- Create: `model/README.md`

- [ ] **Step 1：写 model/main.go**

Create `model/main.go`:

```go
package model

import (
	"context"
	"errors"
	"time"

	"cnb.cool/lingmiaoai/PRO/new-api-admin/common"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

// allModels 用于 AutoMigrate；首版为空
func allModels() []any {
	return []any{
		// 后续在此追加 admin_* 表 struct
	}
}

func InitDB() error {
	dsn := common.GetEnv("SQL_DSN")
	if dsn == "" {
		return errors.New("SQL_DSN is required")
	}

	gormLogLevel := logger.Warn
	if common.DebugEnabled {
		gormLogLevel = logger.Info
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(gormLogLevel),
	})
	if err != nil {
		return err
	}

	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetMaxOpenConns(100)
	sqlDB.SetConnMaxLifetime(time.Hour)

	// ping
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return err
	}

	DB = db

	if migrations := allModels(); len(migrations) > 0 {
		if err := db.AutoMigrate(migrations...); err != nil {
			return err
		}
	}

	common.SysLog("PostgreSQL connected, migrations applied")
	return nil
}

// Ping 用于 health check
func Ping(ctx context.Context) error {
	if DB == nil {
		return errors.New("DB not initialized")
	}
	sqlDB, err := DB.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

func CloseDB() error {
	if DB == nil {
		return nil
	}
	sqlDB, err := DB.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
```

- [ ] **Step 2：写 model/README.md**

Create `model/README.md`:

```markdown
# model/ 包约定

## admin_* 表（业务表，可读可写）

new-api-admin 自身的业务表必须以 `admin_` 前缀命名，避免与 new-api 命名空间冲突。
新表 struct 需在 `allModels()` 中注册，由 `InitDB` 自动执行 `AutoMigrate`。

示例（后续业务上来时启用）：

```go
type AdminAuditLog struct {
    ID        uint      `gorm:"primaryKey"`
    Action    string    `gorm:"size:64;index"`
    CreatedAt time.Time
}

func (AdminAuditLog) TableName() string { return "admin_audit_logs" }
```

## newapi_*_readonly 表（new-api 表只读镜像）

读 new-api 表必须使用只读镜像 struct，文件名 `newapi_<table>_readonly.go`，并：

1. 不在 `allModels()` 中注册（不参与 AutoMigrate）
2. 仅使用 `Find` / `First` / `Where` / `Count` / `Pluck`
3. 严禁 `Create` / `Save` / `Updates` / `Delete`
4. Code review 检查点：搜索 `newapi_*_readonly` 不应出现写操作

首版无任何只读镜像 struct，待业务需要时再添加。
```

- [ ] **Step 3：验证编译**

```bash
go build ./model/...
```

预期：无输出。

- [ ] **Step 4：commit**

```bash
git add model/
git commit -m "feat(model): add DB init with PostgreSQL driver and conventions"
```

---

## Task 8：实现 middleware/ 层

**Files:**
- Create: `middleware/main.go`
- Create: `middleware/auth.go`

- [ ] **Step 1：写 middleware/main.go**

Create `middleware/main.go`:

```go
package middleware

import (
	"time"

	"cnb.cool/lingmiaoai/PRO/new-api-admin/common"
	"cnb.cool/lingmiaoai/PRO/new-api-admin/constant"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// RequestID 注入请求 ID
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := c.GetHeader(constant.HeaderRequestID)
		if rid == "" {
			rid = uuid.New().String()
		}
		c.Set(constant.CtxKeyRequestID, rid)
		c.Set(constant.CtxKeyStartTime, time.Now())
		c.Header(constant.HeaderRequestID, rid)
		c.Next()
	}
}

```go
// Logger 结构化访问日志
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start, _ := c.Get(constant.CtxKeyStartTime)
		startTime, _ := start.(time.Time)
		c.Next()
		latency := time.Since(startTime)
		rid, _ := c.Get(constant.CtxKeyRequestID)
		common.SysLog(
			"req=" + rid.(string) +
				" method=" + c.Request.Method +
				" path=" + c.Request.URL.Path +
				" status=" + itoa(c.Writer.Status()) +
				" latency=" + latency.String() +
				" ip=" + c.ClientIP(),
		)
	}
}

func itoa(n int) string {
	// 避免拉 strconv 单独一行
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	pos := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		pos--
		buf[pos] = digits[n%10]
		n /= 10
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}

// CORS 默认放开；生产可通过 ALLOWED_ORIGINS 收紧
func CORS() gin.HandlerFunc {
	allowed := common.GetEnvOrDefault("ALLOWED_ORIGINS", "*")
	cfg := cors.DefaultConfig()
	if allowed == "*" {
		cfg.AllowAllOrigins = true
	} else {
		cfg.AllowOrigins = splitCSV(allowed)
	}
	cfg.AllowCredentials = !cfg.AllowAllOrigins
	cfg.AllowHeaders = []string{"Origin", "Content-Type", "Accept", "Authorization", constant.HeaderRequestID}
	cfg.AllowMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	cfg.ExposeHeaders = []string{constant.HeaderRequestID}
	return cors.New(cfg)
}

func splitCSV(s string) []string {
	out := make([]string, 0, 4)
	cur := ""
	for _, r := range s {
		if r == ',' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
		} else if r != ' ' {
			cur += string(r)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
```

- [ ] **Step 2：写 middleware/auth.go（占位）**

Create `middleware/auth.go`:

```go
package middleware

import "github.com/gin-gonic/gin"

// AuthRequired 是鉴权中间件占位。
//
// TODO: 鉴权方案落地后实现：
//   - 解析 Authorization: Bearer <jwt>
//   - 校验签名（SESSION_SECRET）
//   - 注入 admin user 到 gin context
//
// 当前不挂入路由链，所有 API 处于公开状态。脚手架阶段仅本地运行；
// 生产部署前必须完成鉴权实现。
func AuthRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
	}
}
```

- [ ] **Step 3：验证编译**

```bash
go build ./middleware/...
```

预期：无输出。

- [ ] **Step 4：commit**

```bash
git add middleware/
git commit -m "feat(middleware): add RequestID/Logger/CORS and auth placeholder"
```

---

## Task 9：实现 controller/ 层与 service/ 占位

**Files:**
- Create: `controller/health.go`
- Create: `controller/version.go`
- Create: `service/README.md`

- [ ] **Step 1：写 controller/health.go**

Create `controller/health.go`:

```go
package controller

import (
	"context"
	"net/http"
	"time"

	"cnb.cool/lingmiaoai/PRO/new-api-admin/common"
	"cnb.cool/lingmiaoai/PRO/new-api-admin/dto"
	"cnb.cool/lingmiaoai/PRO/new-api-admin/model"

	"github.com/gin-gonic/gin"
)

func Health(c *gin.Context) {
	resp := dto.HealthResponse{
		Status:  "ok",
		Version: common.Version,
		Checks:  map[string]dto.HealthCheck{},
	}

	// DB
	{
		start := time.Now()
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		err := model.Ping(ctx)
		cancel()
		check := dto.HealthCheck{
			OK:        err == nil,
			LatencyMS: time.Since(start).Milliseconds(),
		}
		if err != nil {
			check.Error = err.Error()
			resp.Status = "degraded"
		}
		resp.Checks["database"] = check
	}

	// Redis（可选）
	if common.RedisEnabled && common.RDB != nil {
		start := time.Now()
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		err := common.RDB.Ping(ctx).Err()
		cancel()
		check := dto.HealthCheck{
			OK:        err == nil,
			LatencyMS: time.Since(start).Milliseconds(),
		}
		if err != nil {
			check.Error = err.Error()
			resp.Status = "degraded"
		}
		resp.Checks["redis"] = check
	}

	status := http.StatusOK
	if resp.Status != "ok" {
		status = http.StatusServiceUnavailable
	}
	c.JSON(status, resp)
}
```

- [ ] **Step 2：写 controller/version.go**

Create `controller/version.go`:

```go
package controller

import (
	"net/http"

	"cnb.cool/lingmiaoai/PRO/new-api-admin/common"
	"cnb.cool/lingmiaoai/PRO/new-api-admin/dto"

	"github.com/gin-gonic/gin"
)

func Version(c *gin.Context) {
	c.JSON(http.StatusOK, dto.VersionResponse{
		Version:   common.Version,
		BuildTime: common.BuildTime,
		GitCommit: common.GitCommit,
		StartedAt: common.StartTime.Format("2006-01-02T15:04:05Z07:00"),
	})
}
```

- [ ] **Step 3：写 service/README.md**

Create `service/README.md`:

```markdown
# service/ 包

业务逻辑层。当前为占位空目录；后续业务上来时按"一个业务模块一个文件"组织：

- `service/audit.go`（审计日志）
- `service/user_query.go`（new-api 用户读查询）
- ...

调用规则：
- 仅 controller 调用 service
- service 调用 model
- service 内部不直接持有 *gin.Context，改为传 context.Context + 入参 struct
```

- [ ] **Step 4：验证编译**

```bash
go build ./controller/...
```

预期：无输出。

- [ ] **Step 5：commit**

```bash
git add controller/ service/
git commit -m "feat(controller): add health and version endpoints"
```

---

## Task 10：实现 router/ 层（含 SPA 静态回退）

**Files:**
- Create: `router/main.go`

- [ ] **Step 1：写 router/main.go**

Create `router/main.go`:

```go
package router

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"

	"cnb.cool/lingmiaoai/PRO/new-api-admin/controller"
	"cnb.cool/lingmiaoai/PRO/new-api-admin/middleware"

	"github.com/gin-gonic/gin"
)

// SetRouter 注册全部 HTTP 路由。
//   - buildFS: 编译期 embed 的 web/default/dist 目录（含子目录）
//   - indexHTML: dist/index.html 的字节内容（SPA 兜底返回）
func SetRouter(engine *gin.Engine, buildFS embed.FS, indexHTML []byte) {
	engine.Use(gin.Recovery())
	engine.Use(middleware.RequestID())
	engine.Use(middleware.Logger())
	engine.Use(middleware.CORS())

	api := engine.Group("/api/v1")
	{
		api.GET("/health", controller.Health)
		api.GET("/version", controller.Version)
	}

	registerSPA(engine, buildFS, indexHTML)
}

```go
func registerSPA(engine *gin.Engine, buildFS embed.FS, indexHTML []byte) {
	// 子文件系统：直接服务 dist/ 下的相对路径
	sub, err := fs.Sub(buildFS, "web/default/dist")
	if err != nil {
		panic("embed sub fs failed: " + err.Error())
	}

	fileServer := http.FileServer(http.FS(sub))

	engine.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path

		// /api/* 不参与 SPA 兜底
		if strings.HasPrefix(path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}

		// 命中真实静态文件 → 通过 file server 返回
		if path != "/" {
			trimmed := strings.TrimPrefix(path, "/")
			if _, err := fs.Stat(sub, trimmed); err == nil {
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
		}

		// 否则返回 index.html（前端路由接管）
		c.Data(http.StatusOK, "text/html; charset=utf-8", indexHTML)
	})
}
```

- [ ] **Step 2：验证编译**

```bash
# router/ 依赖编译期 embed，此时 web/default/dist 还不存在，
# 会编译失败是正常的——main.go 中才有 //go:embed 指令。
# router/ 包本身不含 embed 指令，应能独立编译。
go build ./router/...
```

预期：无输出。

- [ ] **Step 3：commit**

```bash
git add router/
git commit -m "feat(router): wire middleware/api/SPA fallback"
```

---

## Task 11：实现 main.go（入口 + embed + graceful shutdown）

**Files:**
- Create: `main.go`
- Create: `web/default/dist/.gitkeep`
- Create: `web/default/dist/index.html`（stub，供 embed 编译期使用）

- [ ] **Step 1：写 web/default/dist 占位文件（解决 embed 鸡生蛋）**

```bash
mkdir -p web/default/dist
```

Create `web/default/dist/.gitkeep`：

```
```

（空文件即可）

Create `web/default/dist/index.html`：

```html
<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="UTF-8" />
    <title>New-API Admin (stub)</title>
  </head>
  <body>
    <p>Frontend not built yet. Run <code>make web-build</code>.</p>
  </body>
</html>
```

- [ ] **Step 2：写 main.go**

Create `main.go`:

```go
package main

import (
	"context"
	"embed"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cnb.cool/lingmiaoai/PRO/new-api-admin/common"
	"cnb.cool/lingmiaoai/PRO/new-api-admin/model"
	"cnb.cool/lingmiaoai/PRO/new-api-admin/router"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

//go:embed all:web/default/dist
var buildFS embed.FS

//go:embed web/default/dist/index.html
var indexHTML []byte

func main() {
	if err := initResources(); err != nil {
		common.FatalLog("init failed: " + err.Error())
		return
	}
	defer func() {
		if err := model.CloseDB(); err != nil {
			common.SysError("close DB: " + err.Error())
		}
		common.CloseRedis()
	}()

	if !common.DebugEnabled {
		gin.SetMode(gin.ReleaseMode)
	}

	engine := gin.New()
	router.SetRouter(engine, buildFS, indexHTML)

	port := common.GetEnvOrDefault("PORT", "3003")
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// 优雅关闭
	go func() {
		common.SysLog("New-API Admin " + common.Version + " listening on :" + port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			common.FatalLog("serve: " + err.Error())
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	common.SysLog("shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		common.SysError("shutdown: " + err.Error())
	}
	common.SysLog("bye")
}

func initResources() error {
	// .env.local > .env（后加载者不覆盖已有 env）
	_ = godotenv.Load(".env.local")
	_ = godotenv.Load(".env")

	common.DebugEnabled = common.GetEnvBool("DEBUG", false)

	if tz := common.GetEnv("TZ"); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			time.Local = loc
		}
	}

	common.SysLog("New-API Admin " + common.Version + " starting")

	if err := model.InitDB(); err != nil {
		return err
	}
	if err := common.InitRedisClient(); err != nil {
		return err
	}
	return nil
}
```

- [ ] **Step 3：tidy + 编译整个项目**

```bash
go mod tidy
go build ./...
```

预期：无报错（dist 已有 stub `index.html`，embed 通过）。

- [ ] **Step 4：commit**

```bash
git add main.go web/default/dist/.gitkeep web/default/dist/index.html
git commit -m "feat: add main.go with embed dist and graceful shutdown"
```

---

## Task 12：先验证后端可独立跑（不依赖前端真实 build）

**Files:** 无新增

- [ ] **Step 1：构建二进制**

```bash
mkdir -p bin
go build -o bin/new-api-admin.exe .
```

预期：`bin/new-api-admin.exe` 生成。

- [ ] **Step 2：本地启动**

```bash
./bin/new-api-admin.exe
```

预期日志：
```
[INFO]  New-API Admin 0.1.0 starting
[INFO]  PostgreSQL connected, migrations applied
[INFO]  REDIS_CONN_STRING not set, skipping Redis init   # 或 Redis connected
[INFO]  New-API Admin 0.1.0 listening on :3003
```

> 如果报 `SQL_DSN is required` 或连接失败，检查 .env.local 与 PG 容器是否在跑。

- [ ] **Step 3：另起终端 curl health**

```bash
curl http://localhost:3003/api/v1/health
```

预期 JSON：
```json
{
  "status": "ok",
  "version": "0.1.0",
  "checks": { "database": { "ok": true, "latency_ms": <小数字> } }
}
```

- [ ] **Step 4：curl version**

```bash
curl http://localhost:3003/api/v1/version
```

预期 JSON：
```json
{
  "version": "0.1.0",
  "started_at": "2026-05-18T..."
}
```

- [ ] **Step 5：curl 静态兜底（应返回 stub HTML）**

```bash
curl -s http://localhost:3003/ | head -3
```

预期：包含 `<title>New-API Admin (stub)</title>`。

- [ ] **Step 6：Ctrl+C 关闭**

预期日志：
```
[INFO]  shutting down...
[INFO]  bye
```

- [ ] **Step 7：本步无 commit（仅手工验证）**

如有问题修复，修复完单独 commit `fix: <description>`。

---

## Task 13：复制前端配置文件（不含业务代码）

**Source:** `d:/Workspace/Project/GoProjects/ydy/new-api/new-api/web/default/`
**Target:** `d:/Workspace/Project/GoProjects/ydy/new-api-admin/web/default/`

**Files (cp 原样复制):**
- `package.json`、`bun.lock`
- `tsconfig.json`、`tailwind.config.ts`、`postcss.config.cjs`
- `eslint.config.js`、`.prettierrc`、`.prettierignore`
- `scripts/sync-i18n.mjs`
- `public/`（整个目录）

**Files (复制后修改):**
- `index.html`（标题改为 New-API Admin）
- `rsbuild.config.ts`（端口 3000，proxy 改向 3003）

- [ ] **Step 1：cp 原样可复制的配置**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
SRC=d:/Workspace/Project/GoProjects/ydy/new-api/new-api/web/default
mkdir -p web/default/scripts
cp "$SRC/package.json"        web/default/
cp "$SRC/bun.lock"            web/default/
cp "$SRC/tsconfig.json"       web/default/
cp "$SRC/tailwind.config.ts"  web/default/  2>/dev/null || true
cp "$SRC/postcss.config.cjs"  web/default/  2>/dev/null || true
cp "$SRC/eslint.config.js"    web/default/  2>/dev/null || true
cp "$SRC/.prettierrc"         web/default/  2>/dev/null || true
cp "$SRC/.prettierignore"     web/default/  2>/dev/null || true
cp "$SRC/scripts/sync-i18n.mjs" web/default/scripts/ 2>/dev/null || true
cp -r "$SRC/public" web/default/ 2>/dev/null || true
```

> 提示：上面对部分可选文件用 `|| true` 兜底，避免源端缺失中断脚本。复制完后用 `ls web/default` 核对清单。

- [ ] **Step 2：写 web/default/index.html**

Create `web/default/index.html`:

```html
<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <meta name="description" content="New-API Admin — 运管系统" />
    <title>New-API Admin</title>
    <link rel="icon" type="image/svg+xml" href="/favicon.svg" />
  </head>
  <body>
    <div id="root"></div>
    <script type="module" src="/src/main.tsx"></script>
  </body>
</html>
```

- [ ] **Step 3：写 web/default/rsbuild.config.ts（端口 3000，proxy 3003）**

Create `web/default/rsbuild.config.ts`:

```ts
import path from 'path'
import { fileURLToPath } from 'url'
import { defineConfig } from '@rsbuild/core'
import { pluginReact } from '@rsbuild/plugin-react'
import { tanstackRouter } from '@tanstack/router-plugin/rspack'

const __dirname = path.dirname(fileURLToPath(import.meta.url))

export default defineConfig(({ envMode }) => {
  const isProd = envMode === 'production'
  const backend = process.env.VITE_API_TARGET || 'http://localhost:3003'

  return {
    plugins: [pluginReact()],
    source: { entry: { index: './src/main.tsx' } },
    resolve: { alias: { '@': path.resolve(__dirname, './src') } },
    html: { template: './index.html' },
    server: {
      host: '0.0.0.0',
      port: 3000,
      proxy: {
        '/api': { target: backend, changeOrigin: true },
      },
    },
    output: {
      minify: isProd,
      target: 'web',
      distPath: { root: 'dist' },
    },
    tools: {
      rspack: {
        plugins: [
          tanstackRouter({
            target: 'react',
            autoCodeSplitting: isProd,
          }),
        ],
      },
    },
  }
})
```

- [ ] **Step 4：清理 package.json 中与脚手架无关的脚本/字段**

Edit `web/default/package.json`：

将顶部 name/version/scripts 段改为：

```json
{
  "name": "new-api-admin-web",
  "private": true,
  "version": "0.1.0",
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
    "i18n:sync": "node scripts/sync-i18n.mjs"
  },
```

`dependencies` / `devDependencies` 段保持复制过来的版本不变（与 new-api 锁定一致）。

- [ ] **Step 5：commit**

```bash
git add web/default/
git commit -m "chore(web): copy frontend config from new-api/web/default"
```

---

## Task 14：写最小前端源码（清空业务页面，仅 Dashboard 外壳）

**Files (Create):**
- `web/default/src/main.tsx`
- `web/default/src/App.tsx`
- `web/default/src/styles/index.css`
- `web/default/src/i18n/config.ts`
- `web/default/src/i18n/locales/en.json`
- `web/default/src/i18n/locales/zh.json`
- `web/default/src/lib/api.ts`
- `web/default/src/lib/utils.ts`
- `web/default/src/layouts/DashboardShell.tsx`
- `web/default/src/pages/home/index.tsx`
- `web/default/src/routes/__root.tsx`
- `web/default/src/routes/index.tsx`

注：TanStack Router 用文件路由，`routeTree.gen.ts` 由插件自动生成（已在 .gitignore），开发者无需手写。

- [ ] **Step 1：写 src/styles/index.css（最小 Tailwind 入口）**

Create `web/default/src/styles/index.css`:

```css
@import 'tailwindcss';

:root {
  font-family: 'Public Sans Variable', system-ui, sans-serif;
}

html, body, #root {
  height: 100%;
}

body {
  margin: 0;
  background: #f7f7f8;
  color: #111;
}
```

- [ ] **Step 2：写 src/lib/utils.ts**

Create `web/default/src/lib/utils.ts`:

```ts
import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}
```

- [ ] **Step 3：写 src/lib/api.ts**

Create `web/default/src/lib/api.ts`:

```ts
import axios from 'axios'

const baseURL = import.meta.env.PUBLIC_API_BASE_URL || ''

export const api = axios.create({
  baseURL,
  timeout: 15000,
  headers: { 'Content-Type': 'application/json' },
})

export interface HealthCheck {
  ok: boolean
  latency_ms: number
  error?: string
}

export interface HealthResponse {
  status: 'ok' | 'degraded'
  version: string
  checks: Record<string, HealthCheck>
}

export async function getHealth() {
  const { data } = await api.get<HealthResponse>('/api/v1/health')
  return data
}

export interface VersionResponse {
  version: string
  build_time?: string
  git_commit?: string
  started_at: string
}

export async function getVersion() {
  const { data } = await api.get<VersionResponse>('/api/v1/version')
  return data
}
```

- [ ] **Step 4：写 src/i18n/locales/en.json**

Create `web/default/src/i18n/locales/en.json`:

```json
{
  "app.name": "New-API Admin",
  "nav.home": "Home",
  "common.loading": "Loading...",
  "common.error": "Error",
  "common.retry": "Retry",
  "common.save": "Save",
  "common.cancel": "Cancel",
  "common.confirm": "Confirm",
  "home.welcome": "Welcome to New-API Admin",
  "home.health.ok": "All systems operational",
  "home.health.degraded": "Some services degraded"
}
```

- [ ] **Step 5：写 src/i18n/locales/zh.json**

Create `web/default/src/i18n/locales/zh.json`:

```json
{
  "app.name": "New-API 运管系统",
  "nav.home": "首页",
  "common.loading": "加载中...",
  "common.error": "错误",
  "common.retry": "重试",
  "common.save": "保存",
  "common.cancel": "取消",
  "common.confirm": "确认",
  "home.welcome": "欢迎使用 New-API 运管系统",
  "home.health.ok": "所有服务运行正常",
  "home.health.degraded": "部分服务异常"
}
```

- [ ] **Step 6：写 src/i18n/config.ts**

Create `web/default/src/i18n/config.ts`:

```ts
import i18n from 'i18next'
import LanguageDetector from 'i18next-browser-languagedetector'
import { initReactI18next } from 'react-i18next'
import en from './locales/en.json'
import zh from './locales/zh.json'

void i18n
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    resources: {
      en: { translation: en },
      zh: { translation: zh },
    },
    fallbackLng: 'zh',
    interpolation: { escapeValue: false },
    detection: {
      order: ['localStorage', 'navigator'],
      caches: ['localStorage'],
    },
  })

export default i18n
```

- [ ] **Step 7：写 src/layouts/DashboardShell.tsx**

Create `web/default/src/layouts/DashboardShell.tsx`:

```tsx
import { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from '@tanstack/react-router'
import { cn } from '@/lib/utils'

interface Props {
  children: ReactNode
}

export function DashboardShell({ children }: Props) {
  const { t, i18n } = useTranslation()
  const toggleLang = () => {
    const next = i18n.language?.startsWith('zh') ? 'en' : 'zh'
    void i18n.changeLanguage(next)
  }

  return (
    <div className="flex h-full">
      <aside className="w-56 border-r bg-white">
        <div className="px-4 py-3 text-lg font-semibold">{t('app.name')}</div>
        <nav className="px-2">
          <Link
            to="/"
            className={cn(
              'block rounded px-3 py-2 text-sm',
              'hover:bg-gray-100 [&.active]:bg-gray-200',
            )}
            activeOptions={{ exact: true }}
          >
            {t('nav.home')}
          </Link>
        </nav>
      </aside>
      <div className="flex flex-1 flex-col">
        <header className="flex h-12 items-center justify-end gap-2 border-b bg-white px-4">
          <button
            onClick={toggleLang}
            className="rounded border px-2 py-1 text-xs"
          >
            {i18n.language?.startsWith('zh') ? 'EN' : '中'}
          </button>
        </header>
        <main className="flex-1 overflow-auto p-6">{children}</main>
      </div>
    </div>
  )
}
```

- [ ] **Step 8：写 src/pages/home/index.tsx**

Create `web/default/src/pages/home/index.tsx`:

```tsx
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { getHealth, getVersion } from '@/lib/api'

export function HomePage() {
  const { t } = useTranslation()
  const health = useQuery({ queryKey: ['health'], queryFn: getHealth })
  const version = useQuery({ queryKey: ['version'], queryFn: getVersion })

  return (
    <div className="space-y-6">
      <div className="rounded-lg border bg-white p-6 shadow-sm">
        <h1 className="text-2xl font-semibold">{t('home.welcome')}</h1>
        <p className="mt-2 text-sm text-gray-600">
          {version.data ? `v${version.data.version}` : '...'}
        </p>
      </div>

      <div className="rounded-lg border bg-white p-6 shadow-sm">
        <h2 className="mb-3 text-lg font-medium">Health</h2>
        {health.isLoading && <div>{t('common.loading')}</div>}
        {health.isError && (
          <div className="text-red-600">{t('common.error')}</div>
        )}
        {health.data && (
          <>
            <div
              className={
                health.data.status === 'ok'
                  ? 'text-green-600'
                  : 'text-yellow-600'
              }
            >
              {health.data.status === 'ok'
                ? t('home.health.ok')
                : t('home.health.degraded')}
            </div>
            <ul className="mt-3 space-y-1 text-sm">
              {Object.entries(health.data.checks).map(([k, v]) => (
                <li key={k} className="flex gap-2">
                  <span className="w-24 font-mono">{k}</span>
                  <span className={v.ok ? 'text-green-600' : 'text-red-600'}>
                    {v.ok ? 'OK' : 'FAIL'}
                  </span>
                  <span className="text-gray-500">{v.latency_ms} ms</span>
                  {v.error && <span className="text-red-500">{v.error}</span>}
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
    </div>
  )
}
```

- [ ] **Step 9：写 src/routes/__root.tsx（TanStack Router 文件路由根）**

Create `web/default/src/routes/__root.tsx`:

```tsx
import { Outlet, createRootRoute } from '@tanstack/react-router'
import { DashboardShell } from '@/layouts/DashboardShell'

export const Route = createRootRoute({
  component: () => (
    <DashboardShell>
      <Outlet />
    </DashboardShell>
  ),
})
```

- [ ] **Step 10：写 src/routes/index.tsx**

Create `web/default/src/routes/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'
import { HomePage } from '@/pages/home'

export const Route = createFileRoute('/')({
  component: HomePage,
})
```

- [ ] **Step 11：写 src/App.tsx**

Create `web/default/src/App.tsx`:

```tsx
import { RouterProvider, createRouter } from '@tanstack/react-router'
import { routeTree } from './routeTree.gen'

const router = createRouter({ routeTree, defaultPreload: 'intent' })

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

export function App() {
  return <RouterProvider router={router} />
}
```

> 注：`routeTree.gen.ts` 由 rsbuild 启动时通过 tanstack router 插件自动生成，首次 dev/build 后即出现。该文件已 .gitignore。

- [ ] **Step 12：写 src/main.tsx**

Create `web/default/src/main.tsx`:

```tsx
import { StrictMode } from 'react'
import ReactDOM from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import './i18n/config'
import './styles/index.css'
import { App } from './App'

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: 1,
      refetchOnWindowFocus: false,
      staleTime: 10_000,
    },
  },
})

const rootElement = document.getElementById('root')!
if (!rootElement.innerHTML) {
  ReactDOM.createRoot(rootElement).render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <App />
      </QueryClientProvider>
    </StrictMode>,
  )
}
```

- [ ] **Step 13：commit**

```bash
git add web/default/src/ web/default/index.html web/default/rsbuild.config.ts web/default/package.json
git commit -m "feat(web): add minimal Dashboard shell with i18n + health page"
```

---

## Task 15：前端独立 dev 验证（Gate 2 预演）

**前置：** 后端 Task 12 仍能跑（dev proxy 需要后端 :3003 在线）。

- [ ] **Step 1：bun install**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin/web/default
bun install --frozen-lockfile
```

预期：解析依赖成功，生成 `node_modules/`；如果 `bun.lock` 与 `package.json` 不一致（因为我们删了脚本字段），改用 `bun install` 不带 `--frozen-lockfile` 重新生成 `bun.lock`，并把新的 `bun.lock` commit。

- [ ] **Step 2：另起一个终端，启动后端**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
./bin/new-api-admin.exe
```

- [ ] **Step 3：启动前端 dev**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin/web/default
bun run dev
```

预期日志：
```
  > Local:    http://localhost:3000/
  > Network:  http://<lan-ip>:3000/
```

- [ ] **Step 4：浏览器打开 http://localhost:3000**

预期：
- 看到左侧 "New-API 运管系统" 侧边栏 + 顶部 "中/EN" 切换按钮
- 主区显示 "欢迎使用 New-API 运管系统"
- Health 卡片显示 `database  OK  <ms>` 绿色

> 切换 EN，文本应跟随变化。

- [ ] **Step 5：commit（如有 bun.lock 变更）**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
git add web/default/bun.lock 2>/dev/null || true
git diff --cached --quiet || git commit -m "chore(web): refresh bun.lock"
```

---

## Task 16：写 Makefile

**Files:**
- Create: `Makefile`

- [ ] **Step 1：写 Makefile**

Create `Makefile`:

```makefile
.PHONY: help fmt vet web-install web-dev web-build web-lint web-typecheck build run docker clean

GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME := $(shell date -u '+%Y-%m-%dT%H:%M:%SZ')
LDFLAGS := -X cnb.cool/lingmiaoai/PRO/new-api-admin/common.GitCommit=$(GIT_COMMIT) \
           -X cnb.cool/lingmiaoai/PRO/new-api-admin/common.BuildTime=$(BUILD_TIME)

help:
	@echo "make web-install  - bun install frontend deps"
	@echo "make web-dev      - run frontend dev server (:3000)"
	@echo "make web-build    - build frontend dist"
	@echo "make build        - build frontend then backend (dist embedded)"
	@echo "make run          - run binary (depends on .env.local)"
	@echo "make docker       - build docker image new-api-admin:$(VERSION)"
	@echo "make fmt          - go fmt"
	@echo "make vet          - go vet"
	@echo "make clean        - remove bin/ and web/default/dist/ (preserve stub)"

fmt:
	go fmt ./...

vet:
	go vet ./...

web-install:
	cd web/default && bun install --frozen-lockfile

web-dev:
	cd web/default && bun run dev

web-build:
	cd web/default && bun install --frozen-lockfile && bun run build

web-lint:
	cd web/default && bun run lint

web-typecheck:
	cd web/default && bun run typecheck

build: web-build
	mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/new-api-admin .

run:
	./bin/new-api-admin

docker:
	docker build -t new-api-admin:0.1.0 .

clean:
	rm -rf bin
	find web/default/dist -mindepth 1 ! -name '.gitkeep' ! -name 'index.html' -exec rm -rf {} + 2>/dev/null || true
```

- [ ] **Step 2：commit**

```bash
git add Makefile
git commit -m "build: add Makefile with web/build/docker targets"
```

---

## Task 17：写 Dockerfile

**Files:**
- Create: `Dockerfile`
- Create: `.dockerignore`

- [ ] **Step 1：写 .dockerignore**

Create `.dockerignore`:

```
.git
.gitignore
bin/
*.log
.env
.env.local
.env.*.local
.idea/
.vscode/
docs/
web/default/node_modules
web/default/dist
web/default/.rsbuild
web/default/.cache
web/default/src/routeTree.gen.ts
```

> 注意：`web/default/dist` 在 docker 构建时由 web-builder 阶段重新生成；本地 stub 不会进入镜像。

- [ ] **Step 2：写 Dockerfile**

Create `Dockerfile`:

```dockerfile
# syntax=docker/dockerfile:1.7

# ========================
# 阶段 1：前端构建
# ========================
FROM oven/bun:1 AS web-builder
WORKDIR /app/web/default
COPY web/default/package.json web/default/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/default ./
RUN bun run build

# ========================
# 阶段 2：后端构建
# ========================
FROM golang:1.25-alpine AS go-builder
RUN apk add --no-cache git ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 注入构建期 stub，再覆盖为真实 dist
RUN mkdir -p web/default/dist
COPY --from=web-builder /app/web/default/dist ./web/default/dist

ARG GIT_COMMIT=unknown
ARG BUILD_TIME=unknown
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags "-s -w \
      -X cnb.cool/lingmiaoai/PRO/new-api-admin/common.GitCommit=${GIT_COMMIT} \
      -X cnb.cool/lingmiaoai/PRO/new-api-admin/common.BuildTime=${BUILD_TIME}" \
    -o /out/new-api-admin .

# ========================
# 阶段 3：运行
# ========================
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && \
    cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime && \
    echo "Asia/Shanghai" > /etc/timezone

WORKDIR /app
COPY --from=go-builder /out/new-api-admin /app/new-api-admin

EXPOSE 3003
ENV PORT=3003 \
    GIN_MODE=release \
    TZ=Asia/Shanghai

ENTRYPOINT ["/app/new-api-admin"]
```

- [ ] **Step 3：commit**

```bash
git add Dockerfile .dockerignore
git commit -m "build: add multi-stage Dockerfile"
```

---

## Task 18：Gate 1 — 后端独立可跑

> 此 Gate 在 Task 12 已经预演过；这里作为正式 Gate 重新执行一次完整流程，确保从干净状态可重现。

**前置：** new-api 的 PG 容器（postgresql://root:123456@localhost:5432/new-api）正在运行。

- [ ] **Step 1：清理后重新 build**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
make clean
make build       # 此步会先跑 web-build，再 go build
```

> 如果只想验证后端、不想跑前端构建，可改为：
> ```bash
> mkdir -p bin
> go build -o bin/new-api-admin.exe .
> ```

- [ ] **Step 2：启动**

```bash
./bin/new-api-admin.exe
```

预期：见 Task 12 的预期日志。

- [ ] **Step 3：验证 health**

```bash
curl -sS http://localhost:3003/api/v1/health | jq .
```

期望 `status == "ok"` 且 `checks.database.ok == true`。

- [ ] **Step 4：Ctrl+C 关闭，确认 graceful shutdown 日志**

- [ ] **Step 5：Gate 1 通过**

无 commit。如有修复另行 commit。

---

## Task 19：Gate 2 — 前端独立可跑

> 已在 Task 15 预演；正式 Gate 重新走一遍。

- [ ] **Step 1：后端 :3003 在线**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin && ./bin/new-api-admin.exe &
```

- [ ] **Step 2：前端 dev**

```bash
cd web/default
bun run dev
```

- [ ] **Step 3：浏览器 http://localhost:3000**

期望：
- 侧边栏 + 顶部 + 主体三段式布局
- Health 卡片显示 `database OK`
- 切换 EN/中 文本响应

- [ ] **Step 4：在 Network 面板确认 `/api/v1/health` 走 proxy 到 :3003**

- [ ] **Step 5：Gate 2 通过**

---

## Task 20：Gate 3 — 一体化构建（embed 真实 dist）

- [ ] **Step 1：完整构建**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
make clean
make build
```

预期：
- `web/default/dist/` 中有 `index.html`、`static/` 等真实产物
- `bin/new-api-admin.exe` 体积明显大于纯后端 build（embed 了静态资源）

- [ ] **Step 2：单二进制启动**

```bash
./bin/new-api-admin.exe
```

- [ ] **Step 3：浏览器打开 http://localhost:3003**

期望：
- 直接看到 Dashboard（无需前端 dev server）
- Health 卡片同源调用 `/api/v1/health` 成功

- [ ] **Step 4：刷新 SPA 子路由（验证 fallback）**

```bash
# 当前仅 / 一条路由；构造一个不存在的路径验证 SPA fallback：
curl -sS http://localhost:3003/some/spa/path | head -3
```

预期：返回 dist 的 `index.html`（含 React 入口 script），而非 stub HTML。

- [ ] **Step 5：Gate 3 通过**

---

## Task 21：Gate 4 — Docker 构建必跑通

- [ ] **Step 1：构建镜像**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
docker build \
  --build-arg GIT_COMMIT=$(git rev-parse --short HEAD) \
  --build-arg BUILD_TIME=$(date -u '+%Y-%m-%dT%H:%M:%SZ') \
  -t new-api-admin:0.1.0 .
```

预期：3 阶段全部成功；最终输出 `=> => writing image sha256:...`，`=> => naming to docker.io/library/new-api-admin:0.1.0`。

- [ ] **Step 2：检查镜像大小**

```bash
docker images new-api-admin:0.1.0
```

预期：runtime 阶段基于 alpine，单镜像应在 30~80 MB 区间（具体取决于二进制大小 + dist 大小）。

- [ ] **Step 3：运行容器**

> 容器内访问宿主机的 PG 用 `host.docker.internal`（Windows Docker Desktop 默认支持）。

```bash
docker run --rm -p 3003:3003 \
  -e SQL_DSN='postgresql://root:123456@host.docker.internal:5432/new-api' \
  -e GIN_MODE=release \
  -e TZ=Asia/Shanghai \
  --name new-api-admin-test \
  new-api-admin:0.1.0
```

预期：日志显示 `New-API Admin 0.1.0 listening on :3003` 与 `PostgreSQL connected`。

- [ ] **Step 4：另起终端验证 health（容器内）**

```bash
curl -sS http://localhost:3003/api/v1/health | jq .
```

预期：`status == "ok"`、`database.ok == true`。

- [ ] **Step 5：访问首页**

浏览器 http://localhost:3003，期望看到 Dashboard。

- [ ] **Step 6：停止容器**

Ctrl+C 即可（`--rm` 自动清理）。

- [ ] **Step 7：Gate 4 通过**

> 如果 host.docker.internal 不可用（少数 Linux 环境），改用 `--network=host` 并把 `localhost` 写回 SQL_DSN；Windows 默认无需此调整。

---

## Task 22：Gate 5 — Lint / Format / Typecheck

- [ ] **Step 1：Go 端**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
go fmt ./...
go vet ./...
```

预期：均无输出。如果 `go vet` 报问题，逐项修复并 commit `fix: <vet warning>`。

- [ ] **Step 2：前端 lint**

```bash
cd web/default
bun run lint
```

预期：无 error。warning 可接受（脚手架阶段）。如果 lint 因复制过来的 eslint 配置中有未安装的 plugin 而失败，按错误提示在 `package.json` 中删除对应 plugin 行（或安装），再 commit `chore(web): align eslint config with scaffold deps`。

- [ ] **Step 3：前端 typecheck**

```bash
bun run typecheck
```

预期：`tsc -b` 全部通过。如有 type error，逐项修复并 commit。

> 常见问题：`routeTree.gen.ts` 不存在导致 `App.tsx` 导入失败。先 `bun run dev` 一次让插件生成它，再运行 typecheck。

- [ ] **Step 4：commit（如有修复）**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
git add -A
git diff --cached --quiet || git commit -m "fix: resolve lint/typecheck issues"
```

- [ ] **Step 5：Gate 5 通过**

---

## Task 23：补 README / CHANGELOG，Gate 6 — 仓库就绪

**Files:**
- Create: `README.md`
- Create: `CHANGELOG.md`

- [ ] **Step 1：写 README.md**

Create `README.md`:

```markdown
# New-API Admin

> New-API（AI API 网关）的运管/管理后台。独立项目、独立部署。

## 项目定位

- 读 new-api 同一 PostgreSQL 实例的数据用于运营展示
- 维护自身的 `admin_*` 业务表（审计、配置等）
- 不参与 AI 转发流量

## 技术栈

| 层 | 技术 |
|---|---|
| 后端 | Go 1.25.1、Gin、GORM v2（PostgreSQL only） |
| 前端 | React 19、Rsbuild、Base UI、Tailwind 4、TanStack Router/Query、i18next |
| 包管理 | Bun（前端）、Go modules（后端） |
| 容器 | 多阶段 Docker，单二进制运行 |

## 目录结构

```
router/      controller/   service/   model/
middleware/  common/       dto/       constant/
web/default/ docs/         Makefile   Dockerfile
```

README.md 续：

```markdown
## 快速开始

### 1. 准备依赖

- new-api 的 PostgreSQL 容器在 `localhost:5432`，账号 `root/123456`，库名 `new-api`
- 已安装 Go 1.25+ 与 Bun

### 2. 克隆并配置

```bash
git clone <仓库地址> new-api-admin
cd new-api-admin
cp .env.example .env.local
# 按需修改 .env.local 中的 SQL_DSN
```

### 3. 一体化构建

```bash
make web-install   # 首次安装前端依赖
make build         # 先打前端 dist，再 embed 进 Go 二进制
make run
# 浏览器打开 http://localhost:3003
```

### 4. 开发模式（前后端分离）

```bash
# 终端 1：后端
make build && make run

# 终端 2：前端 dev（端口 3000，proxy 到 :3003）
make web-dev
# 浏览器打开 http://localhost:3000
```

### 5. Docker

```bash
make docker
docker run --rm -p 3003:3003 \
  -e SQL_DSN='postgresql://root:123456@host.docker.internal:5432/new-api' \
  new-api-admin:0.1.0
```

## 重要约定

请阅读 [CLAUDE.md](./CLAUDE.md)：

- **R-Admin-1**：new-api 表只读
- **R-Admin-2**：新表必须 `admin_` 前缀
- **Rule 1**：JSON 必须走 `common/json.go`
- **Rule 2**：仅 PostgreSQL，保留扩展开关

## 当前状态

脚手架阶段（v0.1.0）：仅 `/api/v1/health` 与 `/api/v1/version`，前端只有一个 Home 页。
鉴权未实现，**禁止在生产环境暴露**。

## 上游

本项目是 [new-api](https://github.com/QuantumNous/new-api) 的下游运管面板，
所有上游品牌与署名（new-api、QuantumNous）受保护，不得移除。
```

- [ ] **Step 2：写 CHANGELOG.md**

Create `CHANGELOG.md`:

```markdown
# Changelog

## [0.1.0] - 2026-05-18

### Added

- 项目脚手架初始化（Go 1.25 + Gin + GORM + React 19 + Rsbuild）
- 七层目录骨架：router / controller / service / model / middleware / common / dto / constant
- 前端 Dashboard 外壳：侧边栏 + 顶部 + 主体三段式，i18n（en/zh）
- 后端 API：`GET /api/v1/health`、`GET /api/v1/version`
- PostgreSQL 连接（gorm postgres driver），共享 new-api 数据库
- Redis 可选连接
- Multi-stage Dockerfile（bun 前端构建 + go 后端构建 + alpine 运行）
- Makefile（build / web-build / docker / clean）
- go:embed 单二进制嵌入 dist
- CLAUDE.md 项目规则（含 R-Admin-1/R-Admin-2）

### Not Implemented

- 鉴权（占位 `middleware/auth.go`）
- new-api 只读镜像 struct
- 任何 admin_* 业务表
- 业务页面、报表、审计
```

- [ ] **Step 3：commit README + CHANGELOG**

```bash
cd d:/Workspace/Project/GoProjects/ydy/new-api-admin
git add README.md CHANGELOG.md
git commit -m "docs: add README and CHANGELOG for v0.1.0 scaffold"
```

- [ ] **Step 4：拷贝设计 spec 到本项目 docs（保留可追溯性）**

```bash
mkdir -p docs/superpowers/specs
cp d:/Workspace/Project/GoProjects/ydy/new-api/new-api/docs/superpowers/specs/2026-05-18-new-api-admin-scaffold-design.md \
   docs/superpowers/specs/

# 顺便把当前实施计划也带过来
mkdir -p docs/superpowers/plans
cp d:/Workspace/Project/GoProjects/ydy/new-api/new-api/docs/superpowers/plans/2026-05-18-new-api-admin-scaffold.md \
   docs/superpowers/plans/

git add docs/
git commit -m "docs: import scaffold design spec and implementation plan"
```

- [ ] **Step 5：配置 git remote（不 push）**

```bash
git remote add origin https://cnb.cool/lingmiaoai/PRO/new-api-admin.git
git remote -v
```

预期输出：
```
origin  https://cnb.cool/lingmiaoai/PRO/new-api-admin.git (fetch)
origin  https://cnb.cool/lingmiaoai/PRO/new-api-admin.git (push)
```

- [ ] **Step 6：核对最终 commit 历史**

```bash
git log --oneline
```

期望大致顺序（从底到顶）：
```
chore: init repo with .gitignore
chore: init go module and base deps
docs: add project CLAUDE.md with inherited rules
chore: add .env.example with required config keys
feat(common): add constants/env/json/logger/redis utilities
feat: add constant and dto packages
feat(model): add DB init with PostgreSQL driver and conventions
feat(middleware): add RequestID/Logger/CORS and auth placeholder
feat(controller): add health and version endpoints
feat(router): wire middleware/api/SPA fallback
feat: add main.go with embed dist and graceful shutdown
chore(web): copy frontend config from new-api/web/default
feat(web): add minimal Dashboard shell with i18n + health page
[chore(web): refresh bun.lock]   # 可选
build: add Makefile with web/build/docker targets
build: add multi-stage Dockerfile
[fix: ...]                       # 可选
docs: add README and CHANGELOG for v0.1.0 scaffold
docs: import scaffold design spec and implementation plan
```

- [ ] **Step 7：核对工作区干净**

```bash
git status
```

预期：`nothing to commit, working tree clean`。

- [ ] **Step 8：明确不 push（按用户要求由人工确认后再 push）**

> **Stop here.** 不要执行 `git push`。后续 push 由用户在确认 commit 历史与远端仓库准备就绪后手动执行：
> ```bash
> # 仅在用户确认后执行：
> git push -u origin main
> ```

- [ ] **Step 9：Gate 6 通过**

---

## 收尾自检（执行者完成全部 23 个 Task 后）

跑一遍：

- [ ] 6 个 Gate 全部勾选
- [ ] `git log --oneline` 至少 18 条 commit（含可选条目）
- [ ] `git remote -v` 指向 `https://cnb.cool/lingmiaoai/PRO/new-api-admin.git`
- [ ] `git status` 干净
- [ ] **未执行** `git push`

报告格式：

```
✅ Gate 1 后端独立可跑
✅ Gate 2 前端独立可跑
✅ Gate 3 一体化构建
✅ Gate 4 Docker 构建
✅ Gate 5 Lint/Format/Typecheck
✅ Gate 6 仓库就绪（remote 已配置，未 push）

最终位置：d:/Workspace/Project/GoProjects/ydy/new-api-admin
共 N 条 commit，工作区干净，等待用户手动 git push -u origin main。
```

---

## 附录 A：常见故障排查

| 现象 | 原因 | 处理 |
|---|---|---|
| `go build` 报 `pattern web/default/dist: no matching files found` | dist stub 缺失 | 重做 Task 11 Step 1 |
| `routeTree.gen.ts` 不存在 | 未跑过 dev/build 让插件生成 | `cd web/default && bun run dev` 一次 |
| `bun install --frozen-lockfile` 失败 | 修改 package.json 后 lockfile 不一致 | 改用 `bun install` 后 commit 新 lock |
| Health 返回 503 | DB 未启动或 DSN 错 | 检查 PG 容器与 `.env.local` |
| Docker `host.docker.internal` 无法解析 | 非 Windows/Mac Docker Desktop | 改 `--network=host` 并把 SQL_DSN 中 host 改回 `localhost` |
| 前端访问 /api 返回 404 | 前端 dev proxy 未生效 / 后端未启动 | 确认 :3003 在线、rsbuild.config.ts proxy 段正确 |

---

## 附录 B：与 new-api 的关键差异速查

- **目录精简**：去除 `relay/`、`oauth/`、`pkg/`、后端 `i18n/`、`web/classic/`
- **DB 收窄**：仅 PostgreSQL，不支持 SQLite/MySQL
- **依赖精简**：不引入 webauthn / jwt / shopspring-decimal / aws-sdk 等业务专用库
- **端口**：3003（vs new-api 默认 3000）
- **dev 端口**：前端 dev 3000（vs new-api dev 3001）

---

文档结束。

