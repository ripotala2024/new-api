# token-viewer

用户令牌自助查询站点 — 让用户通过令牌登录，自助查看余额、日志和使用统计。

## 架构

**benchmark 式主站工具集** — 复用 ops-site 的数据源配置和 upstream 接口：
- 轻量 Go host（独立 module、`net/http.ServeMux`、vanilla 内嵌 UI、零前端构建链）
- 无权限系统（匿名登录，令牌即身份）
- 复用 ops-site 的 `datasource.db`（站点注册表）
- 通过 upstream API 查询主站令牌数据

## 功能

- 🔐 令牌登录（用业务站的用户令牌 `sk-xxxxx`）
- 💰 查看余额（剩余/已用额度，自动换算币种）
- 📊 使用日志（分页查询，按时间倒序）
- 📈 统计信息（状态、创建时间、最后使用时间）

## 快速开始

### 前置要求

1. ops-site 已运行，且 `data/datasource.db` 已配置站点
2. 主站已开启 `/api/token/` 相关接口
3. `.env` 中已配置 `OPS_SECRET_KEY`（与 ops-site 共享）

### 运行

```bash
cd token-viewer
go mod tidy
go run cmd/token-viewer/main.go
```

默认访问：http://localhost:3003

### 环境变量

复用 ops-site 的 `.env` 配置：

```env
OPS_SECRET_KEY=<32+ byte 密钥，与 ops-site 共享>
OPS_SITE_PORT=3003                    # token-viewer 端口（可选，默认 3003）
```

数据源路径：`data/datasource.db`（与 ops-site 共享，自动读取）

## 使用流程

1. 打开登录页 http://localhost:3003
2. 选择站点（下拉列表从 `datasource.db` 加载）
3. 输入令牌（业务站的 `sk-xxxxx`）
4. 登录后自动跳转到 Dashboard
5. 查看余额、日志、统计信息

## 技术栈

- **后端**：Go 1.22+, net/http, ops-site/shell 接口
- **前端**：原生 HTML/CSS/JS（零构建链）
- **数据源**：复用 ops-site 的 SQLite `datasource.db`
- **主站交互**：通过 `upstream.Upstream` 接口调用官方 REST API

## 目录结构

```
token-viewer/
├── cmd/token-viewer/main.go         # 入口
├── internal/
│   ├── shell/router.go              # 路由接口
│   └── feature/viewer/              # 令牌查看功能
│       ├── handler.go               # 登录、查询逻辑
│       ├── stations.go              # 站点列表接口
│       └── dashboard.go             # Dashboard HTML
├── go.mod                           # 依赖 ops-site
└── README.md
```

## API 接口

| 路径 | 方法 | 说明 |
|------|------|------|
| `/` | GET | 登录页 |
| `/api/stations` | GET | 站点列表 |
| `/api/login` | POST | 令牌登录 |
| `/api/token/info` | GET | 令牌信息（余额、状态） |
| `/api/token/logs` | GET | 令牌日志（分页） |
| `/dashboard.html` | GET | Dashboard 页面 |

## 安全说明

- 令牌验证通过主站 API（`TokenSearch`）
- 无本地存储（Session 存 sessionStorage，关闭浏览器即清空）
- 复用 ops-site 的站点 SK 加密机制
- 建议内网部署，或通过反向代理加 HTTPS

## 与 ops-site 的区别

| 维度 | ops-site | token-viewer |
|------|----------|--------------|
| 定位 | 运维管理后台 | 用户自助查询 |
| 登录 | 超管账号 + authz | 令牌匿名登录 |
| 权限 | 角色权限系统 | 无权限（令牌即身份） |
| 功能 | 全站管理 | 单令牌视图 |
| 数据源 | 管理站点注册表 | 只读站点注册表 |
| 部署 | 内网运维 | 可对外开放 |

## 开发说明

### 添加新功能

1. 在 `internal/feature/viewer/` 下新增 handler
2. 在 `Mount()` 中注册路由
3. 使用 `f.upstream(stationID)` 调用主站 API

### 数据查询原则

1. 优先使用 `upstream.Upstream` 的 REST 方法（`TokenList`、`LogList` 等）
2. 仅在 REST 无法覆盖时使用 `SQLQuery`（需主站开启 SQL 执行权限）
3. 所有主站访问必须经 `upstream` 接口，禁止直连数据库

## License

MIT
