# CLAUDE.md — token-viewer 项目约定

## 项目概述

用户令牌自助查询站点 — 让业务站用户通过自己的 API 令牌登录，查看余额、使用日志和统计信息。

## 技术栈

- **后端**: Go 1.22+, net/http (stdlib only), SQLite
- **前端**: 原生 HTML/CSS/JS（零构建链，内嵌 HTML）
- **依赖**: 复用 ops-site 的 shell 接口和数据源存储

## 架构原则

### 1. 复用 ops-site 基础设施

- **数据源**: 直接读取 ops-site 的 `data/datasource.db`（站点注册表）
- **上游接口**: 使用 `ops-site/internal/shell/upstream` 调用主站 API
- **加密**: 复用 `OPS_SECRET_KEY` 解密站点 SK
- **禁止**: 不创建独立的站点配置，不重复实现 upstream client

### 2. 无权限系统

- 令牌即身份：用户用自己的业务站令牌登录
- 无 authz 表：不需要角色、权限、审计
- Session 走 sessionStorage（浏览器关闭即清空）
- 单一视图：用户只能看到自己令牌的数据

### 3. 纯 REST API 交互

- **优先使用** `upstream.Upstream` 的 REST 方法：
  - `TokenSearch` — 验证令牌有效性
  - `TokenList` — 查询令牌详情
  - `LogList` — 查询令牌日志
  - `CurrencyConfig` — 获取币种换算配置
- **禁止直连数据库** — 所有主站数据访问必须经 upstream
- **SQLQuery 作为补充** — 仅在 REST 无法满足时使用（需主站开启权限）

### 4. 零构建链前端

- 所有 HTML/CSS/JS 内嵌在 Go 常量字符串中
- 禁止引入 React/Vue/Webpack/Vite
- 使用原生 fetch API，不依赖 axios/jQuery
- UI 保持简洁，Bootstrap 级别的原生样式

## 目录结构

```
token-viewer/
├── cmd/token-viewer/main.go         # 入口：加载配置、注册 feature、启动 HTTP
├── internal/
│   ├── shell/router.go              # 路由抽象（复用 ops-site 的 Router 接口）
│   └── feature/viewer/              # 唯一功能模块
│       ├── handler.go               # 登录、令牌信息、日志查询
│       ├── stations.go              # 站点列表接口
│       └── dashboard.go             # Dashboard HTML
├── go.mod                           # 依赖 ops-site（replace 本地）
├── Dockerfile
├── .env.example
└── README.md
```

## 开发规则

### Rule 1: 复用 ops-site 接口，禁止重复实现

所有与主站交互的代码必须通过 `ops-site/internal/shell/upstream.Upstream` 接口：

```go
// ✅ 正确
up := f.upstream(stationID)
tokens, _, err := up.TokenSearch(ctx, upstream.TokenFilter{Token: req.Token}, 1, 1)

// ❌ 错误：直接构造 HTTP 请求
resp, err := http.Get(baseURL + "/api/token/...")
```

### Rule 2: 数据源只读，禁止写入

- 只能读 `datasource.db` 的站点注册表
- 禁止写任何表（无 Migrations，无 Jobs）
- 禁止创建独立的用户/会话/配置表

### Rule 3: 前端保持零依赖

- HTML 内嵌在 Go 常量中（`const loginHTML = ...`）
- CSS 使用 inline style 或嵌入 `<style>` 标签
- JS 使用原生 fetch/DOM API
- 禁止引入 npm 包、构建工具、前端框架

### Rule 4: 错误处理要友好

- HTTP 错误返回清晰的英文错误信息（前端可翻译）
- 日志记录使用 `slog`，包含 station_id、token_id 上下文
- 主站 API 失败时区分：网络错误、权限错误、数据不存在

### Rule 5: 环境变量复用 ops-site

```env
OPS_SECRET_KEY=<必需，与 ops-site 共享>
OPS_SITE_PORT=3003               # 可选，默认 3003
OPS_DATA_DIR=./data              # 可选，默认 ./data（与 ops-site 共享）
OPS_DINGTALK_WEBHOOK=<可选>      # 钉钉通知（暂未使用）
```

## API 接口规范

| 路径 | 方法 | 参数 | 返回 | 说明 |
|------|------|------|------|------|
| `/` | GET | - | HTML | 登录页 |
| `/api/stations` | GET | - | `{stations: [{id, name}]}` | 站点列表 |
| `/api/login` | POST | `{station_id, token}` | `{success, token_id, token_name, station_id}` | 令牌登录 |
| `/api/token/info` | GET | `station_id, token_id` | `{id, name, status, remain_quota, used_quota, ...}` | 令牌信息 |
| `/api/token/logs` | GET | `station_id, token_id, page, page_size` | `{logs: [...], total, page}` | 令牌日志 |
| `/dashboard.html` | GET | - | HTML | Dashboard 页面 |

## 部署说明

### 与 ops-site 共享数据目录

```bash
# ops-site 和 token-viewer 使用同一个 data/ 目录
project/
├── ops-site/
│   ├── data/ -> ../data          # 软链接或共享挂载
│   └── .env
├── token-viewer/
│   ├── data/ -> ../data          # 软链接或共享挂载
│   └── .env
└── data/
    └── datasource.db             # 共享的站点注册表
```

### Docker Compose 示例

```yaml
services:
  ops-site:
    build: ./ops-site
    volumes:
      - ./data:/app/data
    environment:
      - OPS_SECRET_KEY=${OPS_SECRET_KEY}
    ports:
      - "3002:3002"

  token-viewer:
    build: ./token-viewer
    volumes:
      - ./data:/app/data          # 共享同一个 data 目录
    environment:
      - OPS_SECRET_KEY=${OPS_SECRET_KEY}
    ports:
      - "3003:3003"
```

## 安全建议

1. **内网部署** — 建议仅在内网开放，或通过 VPN 访问
2. **HTTPS** — 生产环境必须配置反向代理（Nginx/Caddy）+ HTTPS
3. **令牌验证** — 每次 API 调用都校验 session 中的 token_id
4. **速率限制** — 建议在反向代理层加限流（防止暴力破解令牌）
5. **主站 SK** — 确保 ops-site 的 SK 权限最小化（只读日志 + 令牌查询）

## 与 ops-site 的对比

| 维度 | ops-site | token-viewer |
|------|----------|--------------|
| **定位** | 运维管理后台 | 用户自助查询 |
| **登录** | 超管账号 + 密码 | 业务站令牌 |
| **权限** | authz 角色权限 | 无权限（令牌即身份） |
| **功能** | 全站多令牌管理 | 单令牌自助查询 |
| **数据源** | 管理站点注册表 | 只读站点注册表 |
| **UI** | 完整后台界面 | 极简登录 + Dashboard |
| **部署** | 内网运维 | 可对外开放 |

## License

MIT
