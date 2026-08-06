# token-viewer

用户令牌自助查询站 —— 用户用自己的 API 令牌登录，查看余额、调用次数与日志。

## 特点

后端 Go 零第三方依赖（无 `go.sum`），前端 React 19 + Ant Design 5，构建产物 embed 进二进制。无数据库、无卷、无状态，单容器单进程部署。

取数走 new-api 官方 REST API（`/api/token/all/search`、`/api/log/`、`/api/log/stat`、`/api/status`），不直连数据库、不写自定义 SQL。

## 快速开始

```bash
cd token-viewer
cp .env.example .env        # 填入站点与管理员 SK
docker compose up -d --build
```

访问 http://localhost:3003

## 配置

只有两个环境变量。

`TV_STATIONS`（必填）声明可查询的业务站，格式 `id|展示名|base_url|管理员SK|管理员uid`：

```env
TV_STATIONS=zy|智源业务站|https://zyapi.example.com|sk-xxx|1
```

多站点用换行或分号分隔，`#` 开头的行忽略：

```env
TV_STATIONS="zy|智源业务站|https://zyapi.example.com|sk-aaa|1
hk|香港站|https://hkapi.example.com|sk-bbb|1"
```

`uid` 可省略，缺省 1。它对应主站的 `New-Api-User` 请求头，与 SK 一起构成管理员鉴权 —— 两者缺一不可。

`TV_PORT`（可选）监听端口，默认 3003。

## 登录与多站点查找

用户只输入令牌，不选站点。服务端按 `TV_STATIONS` 的声明顺序在各站点依次反查，命中即停 —— 令牌不属于第一个站就自动去下一个找。想让某站优先被查，把它写在前面。

登录成功后前端记住命中的站点，后续请求直接带上，不再重复遍历。

某个站故障时不影响其他站的查询。但如果所有站都故障，返回的是「站点暂时不可用」而不是「令牌不存在」—— 避免把服务端问题误报成令牌无效。

## 鉴权与安全

服务端用管理员 SK 走 `/api/token/all/search` 反查用户令牌，得到令牌名、余额、状态；之后按 `token_name` + `username` 过滤日志与统计。

管理员 SK 只在服务端使用，不下发浏览器。用户令牌不落任何服务端存储、不进日志，浏览器侧存 `sessionStorage`，关闭标签即清空。需要令牌的接口统一走 POST body，令牌不出现在 URL 里。

主站的 `token` 搜索参数是**精确全匹配**，所以必须填完整令牌，填前几位查不到。返回的 key 是脱敏的（前 4 + `****` + 后 4），无法逐字校验，因此命中多条时直接拒绝而非取第一条。日志层面再按 `token_id` 精确过滤，防同名跨用户串数据。

## 功能

概览卡片：剩余额度、已用额度、请求次数、平均耗时。

令牌详情：状态、令牌名、所属站点、分组、RPM 限制、备注、过期/最后使用/创建时间、成功失败数、P95 耗时、平均首字延迟。

调用日志：分页表格，按类型筛选（消费/错误/充值/全部），列出时间、类型、模型、输入输出 token、额度、耗时、是否流式、详情。支持切换每页条数。

额度换算沿用主站 `/api/status` 的展示配置，支持 USD / CNY / TOKENS / CUSTOM 四种模式，与业务站前端口径一致。

## API

| 路径 | 方法 | 说明 |
|---|---|---|
| `/api/login` | POST | 定位令牌，回令牌名与命中站点 |
| `/api/overview` | POST | 余额、状态、聚合统计 |
| `/api/logs` | POST | 日志分页 |
| 其余 GET | GET | SPA 页面（前端路由） |

## 目录结构

```
token-viewer/
├── cmd/token-viewer/main.go        入口：加载配置、起 HTTP
├── internal/
│   ├── config/                     TV_STATIONS 解析
│   ├── upstream/                   主站 REST 客户端
│   │   ├── client.go               鉴权头、信封剥离、错误归一
│   │   ├── api.go                  TokenSearch / LogList / LogStat / CurrencyConfig
│   │   └── types.go                数据结构与额度换算
│   └── feature/viewer/
│       ├── viewer.go               路由、多站点令牌定位
│       ├── api.go                  各接口实现
│       ├── embed.go                SPA 托管与缓存头
│       └── static/                 前端产物（构建生成，不入库）
├── web/                            前端源码（React + AntD + Vite）
│   ├── src/lib/                    types / api / format
│   ├── src/components/             OverviewPanel / LogTable
│   └── src/pages/                  Login / Dashboard
├── Dockerfile                      三阶段：前端 → Go → 运行时
└── docker-compose.yml
```

## 开发

推荐用管理脚本（对齐 ops-site 的 `ops-dev.sh`）：

```bash
cp .env.example .env                # 填 TV_STATIONS（管理员 SK = 主站 users.access_token）
./tv-dev.sh up                      # 只起后端 :3003
./tv-dev.sh up all                  # 后端 + 前端热更新 :5174（/api 代理到 3003）
./tv-dev.sh status
./tv-dev.sh logs token-viewer
./tv-dev.sh build                   # 仅构建前端 embed 产物
./tv-dev.sh down
```

Windows 直接 `python tv-dev.py <命令>`。运行期 PID/日志在 `.tv-dev/`。

手工路径（不推荐）：

```bash
# 后端（需先 export TV_STATIONS）
go run ./cmd/token-viewer
go test ./... && go vet ./...

# 前端（热更新，API 自动代理到 3003）
cd web && bun install && bun run dev

# 前端构建（产物落到 internal/feature/viewer/static/）
cd web && bun run build
```

前端产物不入版本库。Docker 构建时会在镜像内重新执行前端构建。

新增主站取数时优先用官方 REST 端点，在 `internal/upstream/api.go` 里加方法。两个容易踩的点：管理员鉴权要 `Authorization: Bearer <sk>` 和 `New-Api-User: <uid>` 两个头同时带；`client.do` 已剥离主站的 `{success, message, data}` 信封，返回的是 `data` 本体，不要再套一层解析。

## 部署建议

对外开放时套反向代理加 HTTPS，并在代理层加限流 —— 令牌是唯一凭据，需要防暴力枚举。

管理员 SK 权限尽量收窄，只需要令牌查询与日志读取。
