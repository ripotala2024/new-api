# CLAUDE.md — token-portal 项目约定

用户令牌自助查询站。用户用自己的 API 令牌登录，查看余额、调用次数与日志。

## 技术栈

后端 Go 1.22+，仅标准库。前端 React 19 + Ant Design 5 + Vite，构建产物经 `go:embed` 打进二进制，单容器部署。

## 架构铁律

### 1. Go 侧零第三方依赖

`go.mod` 不得出现任何 `require`，项目无 `go.sum`。HTTP 客户端、JSON、embed、slog 全部来自标准库。

这条只约束 Go 侧。前端有 `package.json` 和完整依赖树，不受此限。

引入 Go 依赖需要明确理由并锁定版本。

### 2. 无状态

不连数据库、不挂卷、不写文件。配置只有 `TP_STATIONS` 与 `TP_PORT` 两个环境变量，会话状态在浏览器 `sessionStorage`。

这条约束是有意的：token-portal 可以随时重启、水平扩容、直接丢弃，不需要备份任何东西。新增功能时不要为了「记住」什么而引入存储。

### 3. 与其他项目无耦合

不读 ops-site 的 `datasource.db`，不 import 任何跨项目包（Go 的 internal 规则本身也禁止这一点）。

代码注释里可以引用 ops-site 的实现经验（取数口径、历史 bug），但不得产生代码或数据依赖。

### 4. 只走官方 REST API

所有主站数据访问必须经 `internal/upstream` 的方法，底层是 new-api 官方端点：

- `/api/token/all/search` — 按密钥反查令牌
- `/api/log/` — 日志分页
- `/api/log/stat` — 聚合统计
- `/api/status` — 计费展示配置（公开端点）

禁止直连业务站数据库，禁止走 `/api/sql/exec` 或 `/api/sql/query` 裸 SQL 通道 —— 那是运维工具的权限，自助查询站不该有。

### 5. 单容器部署

前端构建是 Dockerfile 的一个阶段，不拆成独立服务。产物 embed 进 Go 二进制，运行时只有一个进程、一个端口。

不要引入 Nginx、不要把前端拆成单独容器 —— 这个项目只有两个视图，多一个服务不值得。

## 多站点令牌定位

用户只输入令牌，不选站点。`locate` 按 `TP_STATIONS` 的声明顺序在各站点依次查找，命中即停。

前端会记住上次命中的站点 id 并在后续请求带上，`locate` 把它排到查找队首，省去重复遍历。这只是提示：服务端仍会校验站点存在且令牌确实属于它。

单站查询出错不终止遍历 —— 某站挂了不该让其他站的用户查不了。但若所有站都出错且无一命中，必须返回上游错误而非「令牌不存在」，否则会把服务端故障误报成令牌无效，让用户反复核对令牌白折腾。这条有测试锁定，不要改。

## 安全约定

### 管理员 SK 绝不下发浏览器

SK 只存在于服务端进程与环境变量。接口响应不得包含 SK 或完整 base_url —— 站点只以 id 和展示名对外。

### 用户令牌不落盘、不进日志

令牌由浏览器每次请求带上，服务端用完即弃。`slog` 调用不得包含令牌值，记录站点 id 与错误信息即可。

### 令牌传参走 POST body

需要令牌的接口统一用 POST + JSON body，不用 URL query。令牌出现在 URL 里会被反代访问日志、浏览器历史记录下来。

### 脱敏 key 命中多条必须拒绝

主站 `token` 参数是精确全匹配（`SearchAllTokensForAdmin` 里不含 `%` 时不加通配符），且它自己会 `TrimPrefix("sk-")` —— 所以本项目不再重复剥前缀，否则 `sk-sk-xxx` 这类误输入会意外通过。

正常只会命中 1 条。命中多条说明该站数据异常（同一密钥重复入库），必须跳过该站，不能取第一条 —— 主站返回的 key 是脱敏的（前 4 + `****` + 后 4），无法逐字比对，取第一条可能展示错人的数据。

日志查询再按 `token_id` 过滤一次，防同名跨用户串数据。

## 主站交互的两个坑

这两点在 ops-site 上踩过，写新的取数方法时注意。

**管理员鉴权要两个头。** `Authorization: Bearer <sk>` 之外还要 `New-Api-User: <uid>`，缺一个就是 401。uid 是管理员的用户 ID，从 `TP_STATIONS` 第五段读。

**信封只剥一层。** 主站响应统一是 `{success, message, data}`，`client.do` 已经剥掉外层返回 `data` 本体。`/api/log/stat` 的 `data` 就是 `{total, quota, ...}`，如果再套一层 `{data:...}` 解析，会永远解到零值 —— ops-site 曾因此让统计卡片全显示 0。

## 路由注册

Go 1.22 ServeMux 的模式冲突在**注册时 panic**，编译期查不出来。

已知冲突：`GET /` 与不限方法的 `/api/` 并存会崩（前者方法更窄、后者路径更具体，无法排序）。所以 API 兜底 404 必须按方法分别注册 `GET /api/` 和 `POST /api/`。

`shell.TestShellRoutes` 锁定了这一点，改路由后务必跑测试。

## 前端约定

### 目录

```
web/
├── src/
│   ├── lib/          types.ts / api.ts / format.ts
│   ├── components/   OverviewPanel / LogTable
│   ├── pages/        Login / Dashboard
│   ├── App.tsx       两态切换（有会话进 Dashboard）
│   └── main.tsx
├── vite.config.ts    outDir 指向 Go embed 目录
└── package.json
```

### 不引路由库

只有登录与概览两个视图，`App.tsx` 按 session 是否存在切换即可。刷新后从 `sessionStorage` 恢复。

### API 层集中在 lib/api.ts

组件不直接 `fetch`。`ApiError` 带 `status`，401 表示令牌失效需退回登录页 —— `Dashboard` 的 `handleError` 统一处理，不要在各组件里重复判断。

### 时间与额度格式化走 lib/format.ts

主站用 `-1` 表示永不过期、`0` 表示从未发生，两者都不能当时间戳渲染。额度在 TOKENS 模式下是计数（取整），其余模式是金额（4 位小数 + 符号）—— 这套规则只在 `format.ts` 里实现一次。

### 依赖锁精确版本

`package.json` 不用 `^` 或 `~`。antd 的 API 在小版本间有变动（例如 `Card` 的 `variant` 属性是 5.24+ 才有，5.22 只有 `bordered`），浮动版本会让构建在不同时间产出不同结果。

## 代码风格

沿用仓库根 `AGENTS.md` 的通用要求：早返回、少嵌套、不为单一调用点抽 helper。

注释写「为什么」，不写「做什么」。尤其是上面那些坑和安全判断，必须在代码旁边留下理由 —— 否则下一个人会把「多条命中拒绝」优化成「取第一条」。

错误信息面向用户时用中文且具体（「令牌不存在，请检查是否复制完整」），面向日志时保留上游原始 code 与 msg。

## 测试

```bash
# Go
go test ./... && go vet ./...

# 前端类型检查
cd web && bun run typecheck
```

`config` 包覆盖 `TP_STATIONS` 解析（多站点分隔、uid 缺省、末尾斜杠、六种非法输入）。

`viewer` 包用 `httptest` 起假站点覆盖多站点定位：命中第二站、命中即停、preferred 优先、故障站不阻断、全站故障回上游错误、空令牌不发请求。`shell` 包覆盖 SPA/API 404 与 `GET /api/services`。

新增解析、换算、定位逻辑时补测试。HTTP handler 测试用假上游，不要打真实业务站。

按仓库约定新测试应用 `testify`，但这与 Go 侧零依赖铁律冲突，故本项目用标准库 `testing`。若某天测试复杂到需要 testify，把它加进 `go.mod` 并在此记录例外理由。

## 构建与运行

```bash
# 本地开发（推荐，对齐 ops-site 的 ops-dev）
cp .env.example .env              # 填 TP_STATIONS；SK 是 users.access_token
./tp-dev.sh up                    # 后端 :3003
./tp-dev.sh up all                # 后端 + 前端热更新 :5174
./tp-dev.sh status | logs token-portal | build | down

# 一键构建（含前端）并启动（容器）
docker compose up -d --build
```

`tp-dev.sh` 是瘦套壳，逻辑在 `tp-dev.py`（跨平台）。up 时会自动：检查 `.env`、缺前端产物则 `bun run build`、注入 env 后 `go run`、清理端口残留。前端 dev 固定 5174，避开主站 classic 的 5173。

前端产物不入版本库（`.gitignore` 忽略 `static/*`，保留 `.gitkeep` 让未构建时 embed 仍能编译）。

## 环境变量

```env
# 必填。格式 id|展示名|base_url|管理员SK|管理员uid，多站点换行或分号分隔
TP_STATIONS=zy|智源业务站|https://zyapi.example.com|sk-xxx|1

# 可选，默认 3003
TP_PORT=3003
```
