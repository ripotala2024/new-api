# 开发环境混合模式设计

> 日期: 2026-04-18
> 状态: 设计完成

## 目标

统一使用 docker-compose 管理生产和开发环境，开发时正在改的服务跑本机源码（热重载），其余服务用容器。

## 现状

- `docker-compose.yml` — 全套生产配置（PG + Redis + new-api + panel + docs-site）
- `Dockerfile.local` — 跳过前端构建的轻量镜像（仍需 Go 编译）
- `manage.sh` dev 模式 — 只支持 new-api 单服务的本机启停
- panel 是独立 Go 项目（`panel/go.mod`），有自己的前端（`panel/web/`）
- docs-site 是 VitePress 静态站（`docs-site/package.json`）

## 设计

### 文件结构

```
docker-compose.yml       — 生产环境（不变）
docker-compose.dev.yml   — 开发环境：只有 PG + Redis
```

### docker-compose.dev.yml

```yaml
services:
  redis:
    image: redis:latest
    container_name: redis
    ports:
      - "6379:6379"
    volumes:
      - ./data/redis:/data

  postgres:
    image: postgres:15
    container_name: postgres
    environment:
      POSTGRES_USER: root
      POSTGRES_PASSWORD: 123456
      POSTGRES_DB: new-api
    ports:
      - "5432:5432"
    volumes:
      - ./data/postgres:/var/lib/postgresql/data
```

不需要自定义 network，本机服务通过 localhost 直连容器暴露的端口。

### manage.sh dev 模式扩展

#### 命令设计

| 命令 | 行为 |
|---|---|
| `manage.sh start` | 拉起 dev compose（PG/Redis）+ 启动 new-api |
| `manage.sh start panel` | 启动 panel（Go 编译 + 运行） |
| `manage.sh start docs` | 启动 docs-site（bun run dev） |
| `manage.sh start all` | 拉起 dev compose + 三个服务全部启动 |
| `manage.sh stop` | 停止 new-api + 关闭 dev compose |
| `manage.sh stop panel` | 停止 panel |
| `manage.sh stop docs` | 停止 docs-site |
| `manage.sh stop all` | 停止所有服务 + 关闭 dev compose |
| `manage.sh restart [target]` | 对应重启 |
| `manage.sh status` | 显示 dev compose 状态 + 各服务 PID 状态 |

#### 三个服务启动细节

**new-api**（已有，微调）：
- 先 `docker compose -f docker-compose.dev.yml up -d` 确保基础设施就绪
- 编译 Go → `./new-api --port 3000 --log-dir ./logs`
- 前端热重载：`cd web && bun run dev`（Vite HMR，端口 5173）
- 连接：`.env` 中 `SQL_DSN` 和 `REDIS_CONN_STRING` 指向 localhost

**panel**（新增）：
- 编译 Go → `cd panel && go build -o panel .` → `./panel/panel`（端口 9090）
- 前端热重载：`cd panel/web && bun run dev`（端口 5174）
- 连接：`NEWAPI_DB_DSN` 指向同一个 PG（localhost:5432）
- 环境变量：`MONITOR_SQLITE_PATH=./data/panel/monitor.db`

**docs-site**（新增）：
- `cd docs-site && bun install && bun run dev`（VitePress，端口 5175）
- 纯静态站，无后端/数据库依赖

#### PID 文件管理

| 服务 | PID 文件 | 说明 |
|---|---|---|
| new-api 后端 | `new-api.pid` | 已有 |
| new-api 前端 | `frontend-dev.pid` | 已有 |
| panel 后端 | `panel.pid` | 新增 |
| panel 前端 | `panel-frontend-dev.pid` | 新增 |
| docs-site | `docs-dev.pid` | 新增 |

### scripts/service.sh 改动

1. **新增函数**：
   - `dev_ensure_infra()` — 拉起 `docker-compose.dev.yml`
   - `dev_stop_infra()` — 关闭 `docker-compose.dev.yml`
   - `panel_dev_start()` — 编译并启动 panel Go 后端
   - `panel_dev_stop()` — 停止 panel
   - `panel_dev_start_frontend()` — 启动 panel 前端 dev server
   - `docs_dev_start()` — 启动 docs-site dev server
   - `docs_dev_stop()` — 停止 docs-site

2. **修改函数**：
   - `dev_start()` — 开头调用 `dev_ensure_infra()`
   - `dev_stop()` — 末尾调用 `dev_stop_infra()`（当没有其他服务运行时）
   - `dev_status()` — 增加 panel/docs 的 PID 状态显示 + dev compose 状态

3. **路由扩展**（`do_start` / `do_stop` / `do_restart`）：
   - dev 模式下支持 target 参数：`new-api` | `panel` | `docs` | `all`
   - 无参数默认为 `new-api`（向后兼容）

### scripts/common.sh 改动

新增 PID 文件常量：
```bash
PANEL_PID_FILE="./panel.pid"
PANEL_FRONTEND_PID_FILE="./panel-frontend-dev.pid"
DOCS_PID_FILE="./docs-dev.pid"
DEV_COMPOSE_FILE="./docker-compose.dev.yml"
```

### .env 无需改动

现有 `SQL_DSN=postgresql://root:123456@localhost:5432/new-api` 已指向 localhost，开发时直接可用。

## 端口分配

| 服务 | 后端端口 | 前端 dev 端口 |
|---|---|---|
| new-api | 3000 | 5173 |
| panel | 9090 | 5174 |
| docs-site | — | 5175 |
| PostgreSQL | 5432 | — |
| Redis | 6379 | — |

## 不涉及的改动

- `docker-compose.yml`（生产配置）不变
- `Dockerfile` / `Dockerfile.local` 不变
- k3s / k3d 相关逻辑不变
- registry 相关逻辑不变
