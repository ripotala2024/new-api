# manage.sh 管理脚本设计文档

## 概述

为 new-api 项目创建一个菜单向导式管理脚本 `manage.sh`，支持三种部署模式下的服务启停、日志查看、构建编译和运维操作。

## 部署模式

| 模式 | 说明 |
|------|------|
| dev | 开发环境：new-api 二进制直接运行，数据库/Redis 通过 Docker 容器管理 |
| docker | 生产环境：Docker Compose 一体化部署（new-api + postgres + redis） |
| k3s | K3s 集群部署：通过 kubectl 管理 |

## 方案

单文件 `manage.sh`，启动时自动检测环境，也支持 `--mode` 手动指定。所有功能通过函数组织。

## 脚本结构

```
manage.sh
├── 配置常量区
├── 颜色/工具函数（print_info, print_error, confirm 等）
├── 依赖检查 check_dependencies()
├── 模式检测 detect_mode()
│   ├── 优先读取 --mode=dev|docker|k3s 参数
│   ├── 自动检测：kubectl 可用 + namespace 有 deployment → k3s
│   ├── 自动检测：docker compose 可用 + new-api 容器存在 → docker
│   └── 兜底 → dev
├── 主菜单 show_main_menu()
│   ├── 1) 服务管理
│   ├── 2) 日志管理
│   ├── 3) 构建与编译
│   ├── 4) 运维工具
│   ├── 5) 切换模式
│   └── 0) 退出
└── 各子菜单及操作函数
```

## 配置常量

```bash
APP_NAME="new-api"
APP_PORT=3000
APP_BINARY="./new-api"
PID_FILE="./new-api.pid"
LOG_DIR="./logs"
COMPOSE_FILE="./docker-compose.yml"
K3S_DEPLOY_DIR="./deploy/k3s"
K3S_NAMESPACE="new-api"
HEALTH_URL="http://localhost:${APP_PORT}/api/status"
BACKUP_DIR="./backups"
VERSION_FILE="./VERSION"
```

## 数据目录约定

所有持久化数据映射到宿主机当前项目目录下，不使用 Docker named volumes：

```
./data/
├── postgres/    # PostgreSQL 数据
├── redis/       # Redis 数据
└── new-api/     # new-api 应用数据
./logs/          # 日志目录
./backups/       # 数据库备份
```

## 功能清单

### 1) 服务管理菜单

| 操作 | dev 模式 | docker 模式 | k3s 模式 |
|------|---------|------------|---------|
| 启动服务 | 启动基础设施容器 + `./new-api --port 3000 --log-dir ./logs &` | `docker compose up -d` | `kubectl apply -f deploy/k3s/` |
| 停止服务 | kill PID + 停止基础设施容器 | `docker compose down` | `kubectl delete -f deploy/k3s/` |
| 重启服务 | stop + start | `docker compose restart` | `kubectl rollout restart` |
| 查看状态 | 检查进程+端口+健康检查 API | `docker compose ps` + healthcheck | `kubectl get pods -n new-api` |
| 启动基础设施 | `docker compose up -d redis postgres` | 包含在启动服务中 | 包含在 apply 中 |
| 进入容器 | N/A | `docker exec -it new-api sh` | `kubectl exec -it pod sh` |

dev 模式使用 PID 文件 (`./new-api.pid`) 管理进程。

### 2) 日志管理菜单

| 操作 | dev/docker 模式 | k3s 模式 |
|------|----------------|---------|
| 查看实时日志 | `tail -f logs/` / `docker compose logs -f` | `kubectl logs -f deployment/new-api` |
| 查看错误日志 | `grep -i error logs/` | `kubectl logs --since` + grep |
| 按关键字搜索 | 交互输入关键字，grep 搜索 | `kubectl logs` + grep |
| 查看最近 N 行 | `tail -n` | `kubectl logs --tail=N` |

### 3) 构建与编译菜单

| 操作 | 说明 |
|------|------|
| 编译后端 | `go build -ldflags "..." -o new-api` |
| 构建前端 | `cd web && bun install && bun run build` |
| 全量构建 | 前端 + 后端 |
| 构建 Docker 镜像 | `docker build -t new-api:latest .` |
| 构建并推送镜像 | build + `docker push`（需配置 registry） |

### 4) 运维工具菜单

| 操作 | 说明 |
|------|------|
| 数据库备份 | `docker exec` 执行 pg_dump/mysqldump，保存到 ./backups/ |
| 数据库恢复 | 从 ./backups/ 选择备份文件恢复 |
| 清理日志 | 清理 N 天前的日志文件 |
| 磁盘空间检查 | `df -h` + 数据目录大小 |
| 健康检查 | 调用 `/api/status` 接口 |
| 查看配置 | 显示当前环境变量/配置摘要 |

## 命令行参数

支持交互菜单和直接传参两种方式：

```bash
./manage.sh                     # 进入交互菜单
./manage.sh --mode=docker       # 指定模式进入菜单
./manage.sh start               # 直接启动（自动检测模式）
./manage.sh stop
./manage.sh restart
./manage.sh status
./manage.sh logs [-f] [-n 100]
./manage.sh build [backend|frontend|all|docker]
./manage.sh backup
./manage.sh health
```

## 依赖检查

脚本启动时检查必要工具，缺少时警告但不阻塞：

- 通用：`docker`, `docker compose`
- dev 模式额外：`go`, `bun`
- k3s 模式额外：`kubectl`

## K3s 资源文件

新建 `deploy/k3s/` 目录，包含：

```
deploy/k3s/
├── namespace.yaml        # new-api namespace
├── configmap.yaml        # 环境变量配置
├── deployment.yaml       # new-api deployment
├── service.yaml          # ClusterIP service
├── ingress.yaml          # Ingress（可选）
├── redis.yaml            # Redis StatefulSet
└── postgres.yaml         # PostgreSQL StatefulSet + hostPath PVC
```

所有 PV 使用 hostPath 映射到项目目录下的 `./data/` 子目录。

## 交互约定

- 数字选择菜单项
- `q` 返回上级菜单
- `0` 退出脚本
- 操作执行完后暂停等待回车，然后回到当前菜单
