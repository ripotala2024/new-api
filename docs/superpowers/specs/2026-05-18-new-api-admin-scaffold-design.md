# New-API Admin 脚手架设计

- 日期：2026-05-18
- 项目：new-api-admin（New-API 运管系统）
- 范围：仅搭建可运行框架，不实现业务功能
- 文档作者：与用户协作 brainstorming 产出

---

## 1. 项目身份与位置

| 项 | 值 |
|---|---|
| 项目名 | `new-api-admin` |
| 中文称谓 | New-API 运管系统 |
| 物理路径 | `d:/Workspace/Project/GoProjects/ydy/new-api-admin`（与 `new-api` 兄弟目录） |
| Git 仓库 | `https://cnb.cool/lingmiaoai/PRO/new-api-admin` |
| Go module | `cnb.cool/lingmiaoai/PRO/new-api-admin` |
| 与 new-api 关系 | 独立仓库、独立项目、独立部署；逻辑上是 new-api 的运管面板，物理上不是 submodule、不是 monorepo |
| HTTP 端口 | `:3003` |
| Go 版本 | Go 1.25.1（与 new-api 一致） |
| 初始版本号 | `0.1.0` |
| Git 默认分支 | `main` |

设计动因：
- 用 git 域名作为 Go module 前缀，便于私有仓库 `go get`
- 端口与 new-api 默认 `:3000` 错开，避免本机同时启动冲突

---

## 2. 目录结构与分层

完全对齐 new-api 的七层目录（router/controller/service/model/middleware/common/dto），首版仅填最少内容。

```
new-api-admin/
├── main.go                      # 入口：InitResources + Gin 启动
├── go.mod                       # module cnb.cool/lingmiaoai/PRO/new-api-admin
├── go.sum
├── .env.example                 # 模板：SQL_DSN / REDIS_CONN_STRING / PORT / SESSION_SECRET
├── .env.local                   # 本地（gitignore）
├── .gitignore
├── README.md                    # 中文：项目定位 + 启动步骤
├── CLAUDE.md                    # 继承 new-api 的强制规则
├── CHANGELOG.md                 # 0.1.0 - Initial scaffold
├── Makefile                     # build / run / fmt / test / web-dev / web-build
├── Dockerfile                   # 多阶段：bun build → go build embed dist
│
├── docs/
│   └── superpowers/specs/       # 本设计文档落点
│
├── router/
│   └── main.go                  # SetRouter() 注册 api + web 静态
│
├── controller/
│   ├── health.go                # GET /api/v1/health
│   └── version.go               # GET /api/v1/version
│
├── service/
│   └── README.md                # 占位
│
├── model/
│   ├── main.go                  # InitDB / CloseDB / DB 全局对象 / 跨 DB 兼容变量
│   └── README.md                # 说明 admin_* 自建表 + new-api 表只读镜像约定（首版无表）
│
├── middleware/
│   ├── main.go                  # RequestID / Recover / CORS / Logger
│   └── auth.go                  # 占位 + TODO 注释（首版不挂入路由链）
│
├── common/
│   ├── constants.go             # Version / 启动时间
│   ├── env.go                   # GetEnv / GetEnvOrDefault
│   ├── json.go                  # Marshal / Unmarshal 包装（强制规则 Rule 1）
│   ├── logger.go                # SysLog / SysError / FatalLog
│   └── redis.go                 # InitRedisClient（可选启用）
│
├── dto/
│   └── common.go                # health/version 响应结构
│
├── constant/
│   └── context_keys.go
│
└── web/
    └── default/
        ├── package.json         # 复制 new-api/web/default/package.json（版本锁定）
        ├── bun.lock
        ├── rsbuild.config.ts    # 含 dev proxy: /api -> http://localhost:3003
        ├── tsconfig.json
        ├── tailwind.config.ts
        ├── postcss.config.cjs
        ├── eslint.config.js
        ├── .prettierrc
        ├── index.html           # title: "New-API Admin"
        ├── public/
        ├── scripts/
        │   └── sync-i18n.mjs
        ├── dist/
        │   ├── .gitkeep
        │   └── index.html       # stub，解决 go embed 鸡生蛋
        └── src/
            ├── main.tsx
            ├── App.tsx
            ├── i18n/
            │   ├── index.ts
            │   └── locales/
            │       ├── en.json  # 仅通用键约 10 条
            │       └── zh.json
            ├── lib/
            │   ├── api.ts       # axios 实例
            │   └── utils.ts     # cn() 等工具
            ├── components/
            │   └── ui/          # 完整保留 web/default 的 Base UI 封装层
            ├── layouts/
            │   └── DashboardShell.tsx
            ├── pages/
            │   └── home/index.tsx
            └── routes/          # TanStack Router 路由表（仅 /）
```

### 不建立的目录（明确 YAGNI）

- `pkg/`、`relay/`、`oauth/`、`i18n/`（后端）：首版不需要
- `web/classic/`：运管系统不需要双主题

### 与 new-api 的差异点

- 不要 `relay/`（不做 AI 转发）
- 不要 `pkg/billingexpr/`（不做计费表达式）
- 不要后端 `i18n/`（API 暂时英文）
- 前端只保留 `web/default/`，不保留 `web/classic/`

---

## 3. 数据库与配置

### 3.1 配置加载

启动时按优先级读取，后者覆盖前者：

1. 进程已有环境变量
2. `.env.local`（gitignored，本地开发）
3. `.env`（可入仓默认值，可选）

实现：`github.com/joho/godotenv`，与 new-api 一致。

### 3.2 必需配置项（`.env.example`）

```bash
# 服务端口
PORT=3003

# 数据库（PostgreSQL，Docker 部署）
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
```

环境变量名与 new-api 完全一致——同机调试时心智一致；物理上 `.env.local` 在不同目录互不干扰。

### 3.3 DB 初始化（`model/main.go`）

- **仅支持 PostgreSQL**（运管系统跟着 new-api 实例走，不引入 SQLite/MySQL，YAGNI）
- 使用 `gorm.io/driver/postgres`
- 保留 `common.UsingPostgreSQL = true` 开关位（符合 CLAUDE.md Rule 2 跨 DB 兼容扩展性）
- 启动序列：
  - `db.Exec("SELECT 1")` 验证连通
  - `AutoMigrate(...)` 当前传空 slice
  - 全局 `DB *gorm.DB` 暴露给 model 包

### 3.4 new-api 表的访问约定

- **不直接 import new-api 的 model 包**——保持项目独立性
- 当需要读 new-api 表时，在 `model/` 下建只读镜像 struct（如 `model/newapi_user_readonly.go`），通过 `TableName()` 指向 new-api 的对应表
- 只读镜像 struct **绝不**调用 `Create/Updates/Delete`，仅 `Find/First/Where`
- Code review 检查点：搜索 `newapi_*_readonly` 不应有写操作
- **首版不建任何只读镜像 struct**，仅在 `model/README.md` 写明约定

### 3.5 Redis（可选）

- 未配置 `REDIS_CONN_STRING` → 跳过初始化，不报错
- 已配置但连接失败 → 启动失败（fail-fast）
- 首版仅初始化，无业务调用

### 3.6 配置访问规则

通过 `common.GetEnv("KEY", "default")` 统一访问，**禁止** `os.Getenv` 散落各处。

---

## 4. HTTP 路由与启动流程

### 4.1 路由表（首版仅 3 个端点）

```
GET  /api/v1/health      → controller.Health    # DB ping + Redis ping(若启用) + 耗时
GET  /api/v1/version     → controller.Version   # {version, build_time, git_commit}
GET  /*filepath          → web 静态资源回退（go embed）
```

`/*filepath` 兜底逻辑：
- 命中 `web/default/dist/` 中真实存在的文件 → 返回该文件
- 否则返回 `index.html`（SPA 路由由前端 TanStack Router 接管）
- `/api/*` 不参与兜底（已在前面注册，路由先匹配）

### 4.2 中间件链（按顺序）

```
gin.Recovery()                    # panic 兜底
middleware.RequestID()            # 注入 X-Request-Id（uuid v4）
middleware.Logger()               # 结构化访问日志（method/path/status/latency/req_id）
middleware.CORS()                 # 默认放开；生产可通过 ALLOWED_ORIGINS env 收紧
```

`middleware/auth.go` 留占位文件 + TODO 注释，首版不挂入路由链。

### 4.3 启动流程（`main.go` 的 `InitResources()`）

```
1. godotenv.Load(".env.local", ".env")   # 加载本地 env
2. common.InitLogger()                    # 含时区
3. common.SysLog("New-API Admin <ver> starting")
4. model.InitDB()                         # 连 PG + ping + AutoMigrate(空)
5. common.InitRedisClient()               # 可选
6. router.SetRouter(engine)               # 注册路由 + embed 前端
7. engine.Run(":" + PORT)
```

启动失败策略：
- DB 连接失败 → `FatalLog` 退出码 1
- Redis 已配置但连不上 → 同样 fatal
- 未配置 Redis → 跳过，不视为失败

### 4.4 优雅关闭

- `signal.NotifyContext(SIGINT/SIGTERM)`
- `http.Server.Shutdown(ctx, 10s)` 超时
- 关闭 DB 连接

### 4.5 健康检查响应示例

```json
{
  "status": "ok",
  "version": "0.1.0",
  "checks": {
    "database": { "ok": true, "latency_ms": 3 },
    "redis":    { "ok": true, "latency_ms": 1 }
  }
}
```

任一 check 失败：HTTP 503，`status: "degraded"`，仍返回完整详情。

---

## 5. 前端壳与构建集成

### 5.1 从 new-api/web/default 复制的内容

**配置文件（原样拷贝）：**
- `package.json`、`bun.lock`（保持依赖版本一致，不升级）
- `rsbuild.config.ts`、`tsconfig.json`、`tailwind.config.ts`、`postcss.config.cjs`
- `eslint.config.js`、`.prettierrc`、`.prettierignore`
- `index.html`（标题改为 "New-API Admin"）
- `scripts/sync-i18n.mjs`

**保留并清空业务键的内容：**
- `src/i18n/locales/{en,zh}.json` → 仅保留通用键（`common.save`、`common.cancel`、`nav.home` 等约 10 条）
- `src/components/ui/`（Base UI 封装层）→ **完整保留**，是壳的一部分
- `src/lib/utils.ts`（cn() 等工具）→ 保留

**重写的文件：**
- `src/main.tsx` → React 挂载 + 路由 provider + i18n init
- `src/App.tsx` → 渲染 `<RouterProvider>`
- `src/routes/` → 仅一条根路由 `/` → `<DashboardShell>` + `<HomePage />`
- `src/layouts/DashboardShell.tsx` → 顶部栏（logo + 主题切换） + 侧边栏（折叠，仅"首页"一项） + 内容区 outlet
- `src/pages/home/index.tsx` → "New-API Admin" 欢迎卡片 + 调用 `/api/v1/health` 展示健康状态
- `src/lib/api.ts` → axios 实例，baseURL 取 `import.meta.env.PUBLIC_API_BASE_URL || ''`（空串走同源）

**删除的目录（业务相关）：**
- `pages/playground/`、`pages/channels/`、`pages/logs/`、`pages/relay/`、`pages/tokens/`、`pages/users/`、`pages/redemptions/`、`pages/topup/` 等
- 业务相关的 hooks/stores

### 5.2 包管理器

强制 `bun`，与 CLAUDE.md Rule 3 一致。

### 5.3 开发模式

- `bun run dev` 启动 Rsbuild dev server，监听 `:3000`
- rsbuild proxy 把 `/api` 反代到 `http://localhost:3003`（后端）

### 5.4 生产构建

**Makefile：**

```makefile
web-build:
	cd web/default && bun install --frozen-lockfile && bun run build

build: web-build
	go build -o bin/new-api-admin .
```

**`main.go` 通过 go:embed 嵌入：**

```go
//go:embed web/default/dist
var buildFS embed.FS

//go:embed web/default/dist/index.html
var indexPage []byte
```

embed 路径与 new-api 字字对齐，未来复用其前端构建经验零摩擦。

### 5.5 embed 鸡生蛋问题

go embed 要求 `web/default/dist` 在 `go build` 时必须存在。

解决方案：
- 提交 `web/default/dist/.gitkeep` 与 `web/default/dist/index.html` stub
- `Makefile` 的 `build` 目标强制先跑 `web-build` 再 `go build`
- `.gitignore` 排除 `dist/*` 但**保留** `dist/.gitkeep` 与 `dist/index.html`

### 5.6 Dockerfile（多阶段）

```dockerfile
# 阶段 1：前端构建
FROM oven/bun:1 AS web-builder
WORKDIR /app/web/default
COPY web/default/package.json web/default/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/default ./
RUN bun run build

# 阶段 2：后端构建
FROM golang:1.25-alpine AS go-builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /app/web/default/dist ./web/default/dist
RUN go build -o /bin/new-api-admin .

# 阶段 3：运行
FROM alpine:3.20
COPY --from=go-builder /bin/new-api-admin /bin/new-api-admin
EXPOSE 3003
ENTRYPOINT ["/bin/new-api-admin"]
```

---

## 6. 交付物与验收标准

### 6.1 交付物清单

```
new-api-admin/                    # 全新目录 + 全新 git 仓库
├── .gitignore
├── .env.example
├── .env.local                    # gitignored，含可用 SQL_DSN
├── go.mod / go.sum
├── main.go
├── Makefile
├── Dockerfile
├── README.md                     # 中文，含项目定位/架构/启动步骤
├── CLAUDE.md                     # 继承 new-api 强制规则
├── CHANGELOG.md                  # 0.1.0 - Initial scaffold
├── docs/superpowers/specs/
│   └── 2026-05-18-new-api-admin-scaffold-design.md
├── router/main.go
├── controller/{health.go, version.go}
├── service/README.md
├── model/{main.go, README.md}
├── middleware/{main.go, auth.go}
├── common/{constants.go, env.go, json.go, logger.go, redis.go}
├── dto/common.go
├── constant/context_keys.go
└── web/default/                  # 见第 5 节
```

### 6.2 验收 Gate（按顺序通过）

**Gate 1 — 后端独立可跑**
```bash
cp .env.example .env.local
# 填好 SQL_DSN
make build
./bin/new-api-admin
curl http://localhost:3003/api/v1/health
# 期望：{"status":"ok","checks":{"database":{"ok":true,...}}}
```

**Gate 2 — 前端独立可跑**
```bash
cd web/default
bun install
bun run dev
# 浏览器打开 http://localhost:3000
# 看到 Dashboard 外壳，首页卡片显示后端 health 状态
```

**Gate 3 — 一体化构建**
```bash
make build
./bin/new-api-admin
# 浏览器打开 http://localhost:3003
# 前端通过 embed 提供，health 同源调用通过
```

**Gate 4 — Docker 构建（必跑通）**
```bash
docker build -t new-api-admin:0.1.0 .
docker run --rm -p 3003:3003 \
  -e SQL_DSN='postgresql://root:123456@host.docker.internal:5432/new-api' \
  new-api-admin:0.1.0
curl http://localhost:3003/api/v1/health
```

**Gate 5 — Lint/Format/Type**
```bash
go fmt ./... && go vet ./...
cd web/default && bun run lint && bun run typecheck
# 全部通过
```

**Gate 6 — 仓库就绪（自动 init + remote，不 push）**
```bash
cd new-api-admin
git init
git branch -M main
git remote add origin https://cnb.cool/lingmiaoai/PRO/new-api-admin.git
git add .
git commit -m "feat: initial scaffold of new-api-admin"
# 不自动 push，由用户确认后手动推
```

### 6.3 不在本次交付范围（明确划界）

- ❌ 鉴权
- ❌ 任何 admin_* 业务表
- ❌ 任何 new-api 表的只读镜像 struct
- ❌ 用户列表、计费、审计、报表等业务页面
- ❌ 后端 i18n（仅前端 i18n 框架就位）
- ❌ CI/CD 配置文件
- ❌ 单元测试用例（脚手架阶段不强求；测试规约写进 README）

---

## 7. 强制规则继承

`new-api-admin/CLAUDE.md` 必须包含以下规则（来自 new-api/CLAUDE.md 精简）：

- **Rule 1**：JSON 操作必须走 `common/json.go` 包装
- **Rule 2'**：DB 兼容性收窄为"仅 PG"，但保留扩展位（`common.UsingPostgreSQL` 等开关）
- **Rule 3**：前端使用 bun
- **Rule 5**：保护 nеw-аρi 与 QuаntumΝоuѕ 的项目身份（运管系统作为 new-api 的下游产品，不得移除上游 attribution）
- **Rule 6**：Upstream 请求 DTO 的 zero-value 保留（虽运管系统无 relay 路径，但作为团队规约延续）

CLAUDE.md 还需声明本项目独有规则：
- **R-Admin-1**：new-api 表只读，禁止写操作；通过命名约定 `newapi_*_readonly` 标识
- **R-Admin-2**：新增运管业务表必须以 `admin_` 前缀命名，避免与 new-api 命名空间冲突

---

## 8. 风险与开放点

| 风险 | 应对 |
|---|---|
| go embed 编译时找不到 dist | 提交 stub `dist/index.html` + `Makefile` 强制先跑 `web-build` |
| 前端依赖版本随 new-api 演进时漂移 | 锁定 `bun.lock` 与 new-api 当前版本一致；后续升级单独评估 |
| new-api 表结构变更打破只读镜像 | 首版无镜像，规避；后续业务上来时建立"镜像 struct vs new-api migration"对照表 |
| 同机两服务端口/env 串味 | 端口 3003 vs 3000 显式错开；`.env.local` 物理隔离 |
| 鉴权缺失下的暴露风险 | 脚手架仅本地运行；生产部署前**必须**先补鉴权（在 README 显著位置标注） |

---

## 9. 后续迭代展望（非本次范围）

按可能优先级排列，仅供规划参考：

1. 鉴权（独立 admin_users 表 + JWT，与 new-api 用户体系解耦）
2. new-api 表只读镜像（users / channels / logs）
3. 运营仪表盘（用量、成本、趋势）
4. 操作审计（admin_audit_log）
5. 后台批量操作（用户冻结、额度调整等）—— 此时需评估是否打破"new-api 表只读"约束

---

文档结束。

