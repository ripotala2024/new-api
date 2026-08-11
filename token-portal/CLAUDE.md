# CLAUDE.md — token-portal 项目约定

**令牌服务中心**。用户用自己的 API 令牌登录，在 App Shell 中使用内置「令牌查询」，并可按 `TP_SERVICES` 挂载 iframe 扩展服务。

前身 `token-viewer` 已硬切换：目录/module/镜像/CI/`TP_*`/`tp-dev`。不要回写 `token-viewer`、`TV_*`、`tv-dev`。

## 技术栈

后端 Go 1.22+，仅标准库。前端 React 19 + Ant Design 5 + Vite + `react-router-dom`，构建产物经 `go:embed` 打进二进制，单容器部署。

## 架构铁律

### 1. Go 侧零第三方依赖

`go.mod` 不得出现任何 `require`，项目无 `go.sum`。HTTP 客户端、JSON、embed、slog 全部来自标准库。

这条只约束 Go 侧。前端有 `package.json` 和完整依赖树，不受此限（含 `react-router-dom`）。

引入 Go 依赖需要明确理由并锁定版本。

### 2. 无状态

不连数据库、不挂卷、不写文件。配置为 `TP_STATIONS`（必填）、`TP_PORT` / `TP_SERVICES` / `TP_BRAND_*`（可选），会话在浏览器 `sessionStorage`（key：`tp`）。

这条约束是有意的：token-portal 可以随时重启、水平扩容、直接丢弃。新增功能时不要为了「记住」什么而引入持久化存储。

允许 **进程内** 查询响应短 TTL 缓存（`/api/overview`、`/api/logs` 成功体，默认 60s）：重启即清空，不落盘、不引入 Redis。这是为了少打主站，不是会话/身份存储。

### 3. 与其他项目无耦合

不读 ops-site 的 `datasource.db`，不 import 任何跨项目包。

代码注释里可以引用 ops-site 的实现经验，但不得产生代码或数据依赖。

### 4. 只走官方 REST API

所有主站数据访问必须经 `internal/upstream` 的方法：

- `/api/token/all/search` — 按密钥反查令牌
- `/api/log/` — 日志分页
- `/api/log/stat` — 聚合统计
- `/api/status` — 计费展示配置（公开端点）

禁止直连业务站数据库，禁止走 `/api/sql/exec` 或 `/api/sql/query`。

### 5. 单容器部署

前端构建是 Dockerfile 的一个阶段。产物 embed 进 Go 二进制，运行时一个进程、一个端口。

不要引入 Nginx、不要把前端拆成单独容器。

### 6. iframe 扩展不传令牌

`TP_SERVICES` 只注册菜单元数据。iframe `src` 必须等于注册表里的 `url`，禁止拼接 token / station / session / query。

## 包结构（Go）

```
cmd/token-portal/          main：Load 配置 → shell.New → Listen
internal/config/           TP_STATIONS / TP_SERVICES / TP_PORT / TP_BRAND_*
internal/upstream/         主站 REST 客户端与类型
internal/feature/shell/    顶层 ServeMux、GET /api/services|/api/brand、SPA embed
internal/feature/viewer/   /api/login|/overview|/logs 与多站点 locate
```

- SPA 静态资源：**只**在 `feature/shell/static`，由 `shell/embed.go` 的 `//go:embed` 托管
- `vite.config.ts` 的 `outDir` 必须指向 `../internal/feature/shell/static`
- viewer **不再**托管 SPA，只注册业务 API

## 多站点令牌定位

用户只输入令牌，不选站点。`locate` 按 `TP_STATIONS` 顺序依次查找，命中即停。

前端可记住上次站点 id 作为 preferred；服务端仍校验站点存在且令牌属于它。

单站出错不终止遍历。若所有站都出错且无一命中，返回上游错误而非「令牌不存在」。有测试锁定，不要改。

## 安全约定

### 管理员 SK 绝不下发浏览器

SK 只存在于服务端进程与环境变量。接口响应不得包含 SK 或完整 base_url —— 站点只以 id 和展示名对外。

### 用户令牌不落盘、不进日志

令牌由浏览器每次请求带上，服务端用完即弃。`slog` 不得包含令牌值。

### 令牌传参走 POST body

需要令牌的接口统一 POST + JSON body，不用 URL query。

### 脱敏 key 命中多条必须拒绝

主站 `token` 精确全匹配，且会 `TrimPrefix("sk-")` —— 本项目不再重复剥前缀。

命中多条必须跳过该站。日志再按 `token_id` 过滤。

## 主站交互的两个坑

**管理员鉴权要两个头。** `Authorization: Bearer <sk>` 之外还要 `New-Api-User: <uid>`。uid 从 `TP_STATIONS` 第五段读。

**信封只剥一层。** 主站 `{success, message, data}` 由 `client.do` 剥掉，返回 `data` 本体。不要再套一层。

## 路由注册（Go）

Go 1.22 ServeMux 模式冲突在**注册时 panic**。

已知冲突：`GET /` 与不限方法的 `/api/` 并存会崩。API 兜底 404 必须分别注册 `GET /api/` 与 `POST /api/`。

`shell.TestShellRoutes` 锁定了这一点。改路由后务必跑测试。

组装顺序：`viewer.Register` → `GET /api/services` → `GET /` SPA → API 404。

## 前端约定

### 目录

```
web/src/
├── shell/                 AppLayout（顶栏+侧栏）/ RequireAuth
├── features/
│   ├── token-query/       令牌查询功能页 + 子组件
│   └── iframe-service/    IframePage（不传令牌）
├── lib/                   types / api / format / brand / session-context
├── pages/Login.tsx
├── App.tsx                react-router 路由表
└── main.tsx               BrowserRouter
```

### 使用 react-router-dom

前端**已使用** `react-router-dom`（仅前端依赖，不破坏 Go 零依赖铁律）。

路由约定：

| 路径 | 说明 |
|------|------|
| `/` | 按 session 重定向 `/app/token` 或 `/login` |
| `/login` | 登录 |
| `/app` | 鉴权壳（RequireAuth + AppLayout） |
| `/app/token` | 内置令牌查询 |
| `/app/services/:id` | 扩展服务 iframe |
| `*` | 回 `/` |

不要退回「仅靠 session 两态切换、不引路由库」的旧写法。

### API 层集中在 lib/api.ts

组件不直接 `fetch`（除已封装方法）。`ApiError` 带 `status`，401 表示令牌失效需退回登录。

会话 key：`SESSION_KEY = 'tp'`（从 `tv` 迁出，会强制用户重登，可接受）。

### 品牌

`lib/brand.ts` 提供默认文案；启动时 `GET /api/brand`（来自 `TP_BRAND_*`）覆盖。
登录页、顶栏、页脚、document.title 均读 `BRAND`，勿再写死「灵妙」。

### 时间与额度格式化走 lib/format.ts

主站 `-1` 永不过期、`0` 从未发生。额度 TOKENS 取整，其余金额 4 位小数。规则只在 `format.ts` 实现一次。

### 依赖锁精确版本

`package.json` 不用 `^` 或 `~`。

## 代码风格

沿用仓库根 `AGENTS.md`：早返回、少嵌套、不为单一调用点抽 helper。

注释写「为什么」。错误信息面向用户用中文且具体，面向日志保留上游 code/msg。

## 测试

```bash
# Go
go test ./... && go vet ./...

# 前端
cd web && bun run typecheck && bun run build
# 确认 outDir 为 internal/feature/shell/static/
```

`config`：`TP_STATIONS` / `TP_SERVICES` 解析。

`viewer`：多站点 locate（命中第二站、命中即停、preferred、故障不阻断、全站故障、空令牌）；overview/logs 进程内响应缓存（二次命中不打上游、筛选隔离、错误不缓存、TTL 过期回源）。

`shell`：SPA/API 404 与 `GET /api/services`。

HTTP handler 用假上游，不打真实业务站。本项目用标准库 `testing`（与 Go 零依赖一致）。

## 构建与运行

```bash
cp .env.example .env
./tp-dev.sh up                    # 后端 :3003
./tp-dev.sh up all                # 后端 + 前端热更新 :5174
./tp-dev.sh status | logs token-portal | build | down

docker compose up -d --build
```

`tp-dev.sh` 瘦套壳，逻辑在 `tp-dev.py`。up 时检查 `.env`、缺产物则 `bun run build`、注入 env 后 `go run`。前端 dev 固定 5174。

前端产物不入库（`.gitignore` 忽略 `static/*`，保留 `.gitkeep`）。

## 环境变量

```env
# 必填
TP_STATIONS=zy|智源业务站|https://zyapi.example.com|sk-xxx|1

# 可选扩展服务
# TP_SERVICES=id|title|url[|icon]

# 可选品牌（见 .env.example）
# TP_BRAND_COMPANY / SHORT / PRODUCT / TAGLINE / HERO_TITLE / HERO_SUBTITLE / COPYRIGHT
# TP_BRAND_DOCS_URL / TP_BRAND_PORTAL_URL（用于 GET /prd-index.html 首页渲染）

# 可选，默认 3003
TP_PORT=3003
```

## 从 token-viewer 迁移（实现约束备忘）

- 镜像/目录/module：`token-portal`
- env：`TV_*` → `TP_*`；新增可选 `TP_SERVICES`
- 脚本：`tv-dev` → `tp-dev`，运行目录 `.tp-dev/`
- 会话：`sessionStorage` key `tv` → `tp`
- SPA embed：`feature/viewer/static` → `feature/shell/static`
- 前端功能目录：`features/token-query`（勿再写 `token-viewer` 路径）
