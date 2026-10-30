# token-portal

**令牌服务中心** —— 用户用自己的 API 令牌登录，在统一门户中查看额度/调用日志，并可按配置挂载 iframe 扩展服务。

前身是 `token-viewer`（单页令牌查询）。本版本改为 App Shell + 功能页拆分：内置「令牌查询」，侧栏可挂扩展服务；品牌与本地脚本/环境变量统一为 `token-portal` / `TP_*` / `tp-dev`。

## 特点

- 后端 Go 零第三方依赖（无 `go.sum`），前端 React 19 + Ant Design 5 + Vite + `react-router-dom`
- 构建产物 `go:embed` 进二进制；无数据库、无卷、无状态，单容器单进程
- 取数走 new-api 官方 REST（`/api/token/all/search`、`/api/log/`、`/api/log/stat`、`/api/status`），不直连库、不写自定义 SQL
- 门户壳：顶栏 + 侧栏；扩展服务仅暴露菜单元数据，iframe **不传令牌**

## 快速开始

```bash
cd token-portal
cp .env.example .env        # 填入站点与管理员 SK
docker compose up -d --build
```

访问 http://localhost:3003

## 配置

### `TP_STATIONS`（必填）

声明可查询的业务站，格式 `id|展示名|base_url|管理员SK|管理员uid`：

```env
TP_STATIONS=zy|智源业务站|https://zyapi.example.com|sk-xxx|1
```

多站点用换行或分号分隔，`#` 开头的行忽略：

```env
TP_STATIONS="zy|智源业务站|https://zyapi.example.com|sk-aaa|1
hk|香港站|https://hkapi.example.com|sk-bbb|1"
```

`uid` 可省略，缺省 1。对应主站 `New-Api-User` 请求头，与 SK 一起构成管理员鉴权。

### `TP_PORT`（可选）

HTTP 监听端口，默认 `3003`。

### `TP_SERVICES`（可选）

门户侧栏扩展服务注册表，格式 `id|title|url[|icon]`：

```env
TP_SERVICES="image-mcp|生图服务|https://image.example.com|palette
web-mcp|联网服务|https://web.example.com|global"
```

- 未设置或全空/注释时无扩展菜单（合法）
- `url` 必须 `http://` 或 `https://`
- 令牌**不会**通过 URL 或 query 传给 iframe

### `TP_BRAND_*`（可选，按业务站覆盖品牌）

| 变量 | 用途 | 默认 |
|---|---|---|
| `TP_BRAND_COMPANY` | 服务商全称（登录顶栏、版权回落） | 灵妙大模型服务平台 |
| `TP_BRAND_SHORT` | 壳顶栏短名、logo alt | 灵妙 |
| `TP_BRAND_PRODUCT` | 产品名（壳顶栏、登录右侧标题、document.title） | 令牌服务中心 |
| `TP_BRAND_TAGLINE` | 登录右侧副文案 | 用令牌登录，进入配套服务 |
| `TP_BRAND_HERO_TITLE` | 登录左侧主标题（字面量 `\n` 换行） | 令牌配套服务\n一站到达 |
| `TP_BRAND_HERO_SUBTITLE` | 登录左侧副文案 | （默认门户说明） |
| `TP_BRAND_COPYRIGHT` | 页脚 © 后主体 | 与 COMPANY 相同 |

前端启动时请求 `GET /api/brand` 注入；未配置或接口失败时用上表默认。

## 登录与多站点查找

用户只输入令牌，不选站点。服务端按 `TP_STATIONS` 声明顺序依次反查，命中即停。

登录成功后前端记住命中站点，后续请求直接带上。某站故障不影响其他站；若所有站都故障，返回「站点暂时不可用」而非「令牌不存在」。

会话写在 `sessionStorage`，key 为 `tp`（从旧 `tv` 迁出，旧会话会失效，需重新粘贴令牌）。

## 鉴权与安全

服务端用管理员 SK 走 `/api/token/all/search` 反查用户令牌；之后按 `token_name` + `username` 过滤日志与统计。

- 管理员 SK 只在服务端，不下发浏览器
- 用户令牌不落服务端存储、不进日志；浏览器侧 `sessionStorage`，关标签即清空
- 需要令牌的接口统一 POST body，令牌不进 URL
- 主站 `token` 搜索为**精确全匹配**；命中多条直接拒绝；日志再按 `token_id` 过滤

## 功能

**门户壳**

- 登录页品牌「令牌服务中心」
- 登录后默认进入「平台公告」，公告菜单固定在侧栏最上方；「帮助与支持」仅保留常见问题。
- 内置服务包含「令牌查询」「令牌详情」「模型质量」；`TP_SERVICES` 有配置时显示扩展菜单。
  「模型质量」通过 iframe 嵌入 `https://cctest.lingmiaoai.com/embed`，不传递令牌。
- 路由：`/login`、`/app/notice`（首页）、`/app/token`、`/app/token-detail`、`/app/model-quality`、`/app/services/:id`

**令牌查询（内置）**

- 概览：剩余/已用额度、请求次数、平均耗时
- 令牌详情：状态、令牌名、站点、分组、RPM、备注、时间与成功失败等
- 调用日志：分页、类型筛选、模型与 token/额度/耗时
- 额度换算沿用主站 `/api/status`（USD / CNY / TOKENS / CUSTOM）

**扩展服务**

- 侧栏点选后 iframe 打开注册 URL
- 仅用注册表 `url` 作为 `src`，不拼接 token / station / session

## API

| 路径 | 方法 | 说明 |
|---|---|---|
| `/api/login` | POST | 定位令牌，回令牌名与命中站点 |
| `/api/overview` | POST | 余额、状态、聚合统计（成功响应进程内缓存 60s） |
| `/api/logs` | POST | 日志分页（成功响应进程内缓存 60s） |
| `/api/services` | GET | 扩展服务列表（id/title/url/icon） |
| `/api/brand` | GET | 品牌文案（company/short/product/…） |
| 其余 GET | GET | SPA（`react-router` 前端路由） |

## 目录结构

```
token-portal/
├── cmd/token-portal/main.go          入口：加载配置、起 HTTP
├── internal/
│   ├── config/                       TP_STATIONS / TP_SERVICES / TP_PORT / TP_BRAND_*
│   ├── upstream/                     主站 REST 客户端
│   │   ├── client.go                 鉴权头、信封剥离、错误归一
│   │   ├── api.go                    TokenSearch / LogList / LogStat / CurrencyConfig
│   │   └── types.go                  数据结构与额度换算
│   └── feature/
│       ├── shell/                    顶层路由 + SPA embed + /api/services + /api/brand
│       │   ├── shell.go
│       │   ├── services.go
│       │   ├── embed.go
│       │   └── static/               前端产物（构建生成，不入库）
│       └── viewer/                   令牌查询业务 API
│           ├── viewer.go             路由、多站点定位
│           └── api.go
├── web/                              前端源码
│   ├── src/
│   │   ├── shell/                    AppLayout / RequireAuth
│   │   ├── features/
│   │   │   ├── token-query/          令牌查询功能页
│   │   │   └── iframe-service/       扩展服务 iframe 页
│   │   ├── lib/                      types / api / format / brand / session
│   │   ├── pages/Login.tsx
│   │   └── App.tsx                   react-router 路由表
│   └── vite.config.ts                outDir → internal/feature/shell/static
├── tp-dev.sh / tp-dev.py             本地开发启停
├── Dockerfile                        三阶段：前端 → Go → 运行时
└── docker-compose.yml
```

## 开发

推荐用管理脚本（对齐 ops-site 的 `ops-dev.sh`）：

```bash
cp .env.example .env                # 填 TP_STATIONS（管理员 SK = 主站 users.access_token）
./tp-dev.sh up                      # 只起后端 :3003
./tp-dev.sh up all                  # 后端 + 前端热更新 :5174（/api 代理到 3003）
./tp-dev.sh status
./tp-dev.sh logs token-portal
./tp-dev.sh build                   # 仅构建前端 embed 产物
./tp-dev.sh down
```

Windows 直接 `python tp-dev.py <命令>`。运行期 PID/日志在 `.tp-dev/`。

手工路径（不推荐）：

```bash
# 后端（需先 export TP_STATIONS）
go run ./cmd/token-portal
go test ./... && go vet ./...

# 前端（热更新，API 代理到 3003）
cd web && bun install && bun run dev

# 前端构建（产物落到 internal/feature/shell/static/）
cd web && bun run typecheck && bun run build
```

前端产物不入版本库。Docker 构建时会在镜像内重新执行前端构建。

新增主站取数时优先用官方 REST，在 `internal/upstream/api.go` 加方法。注意：管理员鉴权要同时带 `Authorization: Bearer <sk>` 与 `New-Api-User: <uid>`；`client.do` 已剥离 `{success, message, data}` 信封，返回的是 `data` 本体。

## 部署建议

对外开放时套反向代理加 HTTPS，并在代理层限流 —— 令牌是唯一凭据，需防暴力枚举。

管理员 SK 权限尽量收窄，只需要令牌查询与日志读取。

CI 镜像标签：`token-portal-vX.Y.Z`（见仓库根 `.cnb.yml`），镜像名 `…/token-portal`。

## 从 token-viewer 迁移

1. 镜像改为 `…/token-portal`（旧：`…/token-viewer`）
2. CI 标签改为 `token-portal-vX.Y.Z`（旧：`token-viewer-vX.Y.Z`）
3. 环境变量：`TV_STATIONS`→`TP_STATIONS`，`TV_PORT`→`TP_PORT`
4. 可选：`TP_SERVICES=id|标题|url|icon`（扩展侧栏；不配则保留平台公告、内置服务与帮助入口）
5. 本地脚本：`./tp-dev.sh`（原 `tv-dev.sh`）；运行目录 `.tp-dev/`（原 `.tv-dev/`）
6. 浏览器会话 key 改为 `tp`，旧 `tv` 会话失效，用户需重新粘贴令牌登录
7. 部署目录/compose 服务名由 `token-viewer` 改为 `token-portal`；构建 context 指向 `token-portal/`
