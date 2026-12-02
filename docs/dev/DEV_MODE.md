# 开发模式使用指南

## 概述

开发模式（dev mode）是为本地开发优化的混合模式：
- ✅ **基础设施容器化**：PostgreSQL + Redis 运行在 Docker 中
- ✅ **后端本地编译**：Go 代码直接编译运行，支持快速重启和调试
- ✅ **前端热重载**：Bun + Rsbuild 开发服务器，修改即生效

## 快速开始

### 1. 设置开发模式

```bash
./manage.sh --mode=dev
```

模式会持久化到 `.manage-mode` 文件，后续无需重复指定。

开发入口会在首次启动时生成 `.env.local`；也可先运行 `./dev.sh init-env`。
手动启动基础设施时使用 `docker compose --env-file .env.local -f docker-compose.infra.yml up -d`。
完整容器化开发环境可用 `make dev`，或把上述命令的编排文件换成 `docker-compose.dev.yml`。

### 2. 启动服务

```bash
# 启动 new-api（会自动启动 PG + Redis）
./manage.sh start

# 或启动全部服务（new-api + panel + docs）
./manage.sh start all
```

**启动流程：**
1. 自动启动 Docker 基础设施（PG + Redis）
2. 安装 Go 和前端依赖
3. 编译后端代码
4. 启动 new-api 服务

### 3. 访问服务

- **new-api 后端**: http://localhost:3000
- **new-api 前端**: http://localhost:5173（如果启动了前端开发服务器）
- **panel 运维面板**: http://localhost:9090（如果启动了 panel）
- **docs 文档站**: http://localhost:5175（如果启动了 docs）

## 服务管理

### 查看状态

```bash
./manage.sh status
```

输出示例：
```
开发基础设施：
NAME                 IMAGE                 STATUS    PORTS
new-api-dev-pg       postgres:15-alpine    Up        127.0.0.1:5432->5432/tcp
new-api-dev-redis    redis:7-alpine        Up        127.0.0.1:6379->6379/tcp

new-api 运行中 (PID: 12345)
```

### 停止服务

```bash
# 停止 new-api（会自动停止基础设施）
./manage.sh stop

# 停止全部服务
./manage.sh stop all
```

### 重启服务

```bash
# 重启 new-api
./manage.sh restart

# 重启全部服务
./manage.sh restart all
```

## 开发工作流

### 修改后端代码

```bash
# 方式 1：通过 manage.sh 重启（会重新编译）
./manage.sh restart

# 方式 2：手动编译运行
go build -o new-api
./new-api --log-dir ./logs
```

### 修改前端代码

前端开发服务器支持热重载，修改代码后自动刷新浏览器。

### 调试后端

**使用 IDE 调试（推荐）：**

1. 在 VS Code / GoLand 中配置运行配置
2. 设置环境变量文件为 `.env.local`
3. 直接 F5 启动调试，支持断点

**手动调试：**

```bash
# 加载环境变量
set -a; source ./.env.local; set +a

# 使用 delve 调试
dlv debug main.go -- --log-dir ./logs
```

## 环境配置

### 基础设施端口

- **PostgreSQL**: `localhost:5432`
- **Redis**: `localhost:6379`

### 环境变量

`./dev.sh init-env` 在 Git 忽略的 `.env.local` 中生成独立的 PostgreSQL、Redis 口令和会话密钥。它不会打印或覆盖现有凭据。不要提交或分享该文件。

如果沿用已有的本地 PostgreSQL 数据目录或卷，只改 `POSTGRES_PASSWORD` 不会修改数据库中的角色密码。先备份数据，在原开发容器内用 `psql` 的 `\password root` 交互式修改角色口令，使其与新文件的 `DEV_POSTGRES_PASSWORD` 一致；不要删除数据卷。Redis 口令在用新配置重建开发 Redis 容器后生效。更换 `SESSION_SECRET` 后，使用旧密钥的登录会话会失效。

### 数据库连接

**使用 psql 连接：**

```bash
docker exec -it new-api-dev-pg psql -U root -d new-api
```

**使用 Redis CLI：**

```bash
docker exec -it new-api-dev-redis redis-cli --askpass
```

## 构建命令

### 编译后端

```bash
./manage.sh build backend
```

### 构建前端

```bash
./manage.sh build frontend
```

### 联合构建

```bash
./manage.sh build all
```

## 运维操作

### 备份数据库

```bash
./manage.sh backup
```

备份文件保存在 `./backups/` 目录。

### 恢复数据库

```bash
./manage.sh restore
```

### 健康检查

```bash
./manage.sh health
```

### 清理日志

```bash
# 清理 7 天前的日志
./manage.sh clean-logs 7
```

### 查看磁盘使用

```bash
./manage.sh disk
```

## 常见问题

### Q: 端口被占用怎么办？

**PostgreSQL (5432) 被占用：**

修改 `docker-compose.infra.yml` 中的端口映射：
```yaml
ports:
  - "127.0.0.1:5433:5432"  # 改为 5433
```

同时修改 `.env.local` 中的连接串：
```bash
SQL_DSN=postgresql://root:${DEV_POSTGRES_PASSWORD}@127.0.0.1:5433/new-api
```

**Redis (6379) 被占用：**

修改 `docker-compose.infra.yml` 中的端口映射：
```yaml
ports:
  - "127.0.0.1:6381:6379"  # 改为 6381
```

同时修改 `.env.local` 中的连接串：
```bash
REDIS_CONN_STRING=redis://:${DEV_REDIS_PASSWORD}@127.0.0.1:6381/0
```

### Q: 如何重置数据？

```bash
# 停止服务并删除数据卷
docker compose --env-file .env.local -f docker-compose.infra.yml down -v

# 重新启动
./manage.sh start
```

### Q: Go 依赖下载慢怎么办？

开发模式会自动配置国内镜像：
```bash
export GOPROXY=https://goproxy.cn,direct
```

### Q: 如何查看日志？

```bash
# new-api 日志
tail -f logs/stdout.log

# PostgreSQL 日志
docker logs -f new-api-dev-pg

# Redis 日志
docker logs -f new-api-dev-redis
```

### Q: 如何切换到其他模式？

```bash
# 切换到 Docker Compose 模式
./manage.sh --mode=docker

# 切换到 K3s 模式
./manage.sh --mode=k3s

# 切换到 k3d 模式
./manage.sh --mode=k3d
```

## 性能优化

### PostgreSQL 参数调优

开发环境的 PostgreSQL 参数可通过环境变量调整，在 `.env` 或 `.env.local` 中添加：

```bash
# 内存配置（开发环境推荐值）
PG_SHARED_BUFFERS=256MB
PG_EFFECTIVE_CACHE_SIZE=1GB
PG_WORK_MEM=16MB
PG_MAINTENANCE_WORK_MEM=128MB

# 日志配置
PG_LOG_MIN_DURATION_STATEMENT=500  # 记录慢查询（>500ms）
```

完整参数列表见 `docker-compose.infra.yml`。

## 与其他模式对比

| 特性 | dev 模式 | docker 模式 | k3s/k3d 模式 |
|------|----------|-------------|--------------|
| 启动速度 | ⚡ 快（直接编译） | 慢（需构建镜像） | 慢（K8s 调度） |
| 热重载 | ✅ 支持 | ❌ 需重新构建 | ❌ 需重新构建 |
| 调试体验 | ✅ 优秀（IDE 断点） | ⚠️ 一般（需 attach） | ⚠️ 一般（需 port-forward） |
| 环境隔离 | ⚠️ 部分（基础设施隔离） | ✅ 完全隔离 | ✅ 完全隔离 |
| 适用场景 | 日常开发调试 | 接近生产环境测试 | 集群功能测试 |

## 相关文件

- `docker-compose.infra.yml` - 基础设施配置（PG + Redis）
- `.env.local` - 开发环境变量
- `scripts/service.sh` - 服务管理脚本
- `scripts/common.sh` - 公共函数库
- `manage.sh` - 统一管理入口
