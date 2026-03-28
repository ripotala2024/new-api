# new-api 生产部署架构设计：Docker Swarm + Traefik + 控制面板

> 日期：2026-03-27
> 状态：设计阶段

## 1. 背景与问题

当前 new-api 使用单实例 Docker Compose 部署，存在以下问题：

- **单点故障**：升级时必须停机，无法零停机更新
- **无法动态扩缩容**：Docker Compose 原生不支持滚动更新
- **运维依赖 CLI**：所有操作需 SSH 到服务器执行命令，容易误操作
- **无镜像仓库**：缺少标准化的镜像分发流程

## 2. 设计目标

1. 零停机滚动升级
2. 动态扩缩容业务节点
3. 可视化运维管理（控制面板）
4. 无需私有镜像仓库的镜像分发方案（COS）
5. 单机起步，未来可扩展到多机
6. 基础设施（PG/Redis）可无缝替换为云服务

## 3. 方案选型

### 3.1 评估过的方案

| 方案 | 优势 | 劣势 | 结论 |
|------|------|------|------|
| Docker Compose + Traefik + docker-rollout | 改动最小 | 无原生滚动更新，依赖第三方插件；不支持多机 | 不选 |
| Docker Swarm + Traefik | 原生滚动更新、Secrets、零额外开销；一条命令扩展多机 | 学习成本略高于 Compose | **选定** |
| K3D (K3S-in-Docker) | 完整 K8s 生态 | 500MB~1GB 额外开销；三层网络嵌套；定位是开发/测试 | 不选 |
| K3S 原生安装 | 资源开销最小的 K8s 方案 | 全局安装，迁移成本高；对单服务场景过重 | 不选 |

### 3.2 选定方案

**Docker Swarm（单节点起步）+ Traefik + 独立控制面板**

## 4. 整体架构

```
┌──────────────────────────────────────────────────────────┐
│                Docker Swarm 集群（单节点起步）              │
│                                                          │
│  ┌─────────────┐     ┌──────────────────┐                │
│  │  控制面板     │     │     Traefik      │                │
│  │  (Go+React)  │     │   :80 / :443     │ ← 统一入口     │
│  │  :9090       │     │   Dashboard:8080 │                │
│  │              │     └────────┬─────────┘                │
│  │ Docker SDK ──┼──→ Swarm API │ 自动服务发现              │
│  │ Traefik API ─┼──→ :8080/api │                          │
│  │ COS CLI ─────┼──→ 镜像管理   ├──────────────┐           │
│  └─────────────┘     ┌────────┴───┐  ┌────────┴───┐      │
│                      │ new-api-1  │  │ new-api-2  │ ...  │
│                      │   :3000    │  │   :3000    │      │
│                      └─────┬──────┘  └─────┬──────┘      │
│                            └───────┬───────┘              │
│                         ┌─────────┴─────────┐            │
│                         ▼                   ▼            │
│                    ┌────────┐         ┌───────────┐      │
│                    │ Redis  │         │PostgreSQL │      │
│                    └────────┘         └───────────┘      │
└──────────────────────────────────────────────────────────┘
```

### 4.1 未来多机扩展

```
┌──────────┐  docker swarm join   ┌──────────┐
│  主机     │ ◄──────────────────  │  新虚机   │
│ Manager  │                      │ Worker   │
└──────────┘                      └──────────┘
```

新虚机加入集群只需一条命令，Swarm 自动分配 new-api 实例，Traefik 自动发现。

### 4.2 云服务替换路径

PG/Redis 替换为云服务时：
1. 修改连接串（Swarm Secrets/Configs）
2. 删除 Stack 文件中的 PG/Redis service 定义
3. `docker stack deploy` 重新部署

架构无需任何调整。

## 5. 组件设计

### 5.1 Traefik — 反向代理与负载均衡

**职责：**
- 统一入口，监听 80/443
- 自动 HTTPS（Let's Encrypt）
- 自动服务发现（监听 Swarm 事件）
- 负载均衡（多 new-api 实例间轮询）
- 健康检查摘除不健康实例
- Dashboard 提供流量可视化

**部署方式：** Swarm global service，绑定宿主机端口

**关键配置：**
- `--providers.swarm.endpoint=unix:///var/run/docker.sock`
- `--entrypoints.web.address=:80`
- `--entrypoints.websecure.address=:443`
- `--api.dashboard=true`

**服务发现机制：** 通过 Swarm service labels 声明路由规则：
```yaml
labels:
  - "traefik.enable=true"
  - "traefik.http.routers.new-api.rule=Host(`api.example.com`)"
  - "traefik.http.services.new-api.loadbalancer.server.port=3000"
```

### 5.2 new-api — 业务服务

**部署方式：** Swarm replicated service

**关键 Swarm 配置：**
```yaml
deploy:
  replicas: 2
  update_config:
    parallelism: 1
    delay: 10s
    order: start-first        # 先启新再停旧，零停机关键
    failure_action: rollback
  rollback_config:
    parallelism: 1
    order: stop-first
  restart_policy:
    condition: on-failure
    delay: 5s
    max_attempts: 3
```

**健康检查：**
```yaml
healthcheck:
  test: ["CMD-SHELL", "wget -q -O - http://localhost:3000/api/status | grep -o '\"success\":\\s*true' || exit 1"]
  interval: 15s
  timeout: 5s
  retries: 3
  start_period: 30s
```

**敏感配置：** 使用 Swarm Secrets 替代环境变量明文
- `sql_dsn` → Swarm Secret
- `session_secret` → Swarm Secret
- `redis_conn_string` → Swarm Secret

### 5.3 Redis & PostgreSQL — 基础设施

**部署方式：** Swarm service，单副本，`constraint: node.role == manager`

**数据持久化：** bind mount 到宿主机目录
- Redis: `./data/redis:/data`
- PG: `./data/postgres:/var/lib/postgresql/data`

**设计原则：** 作为独立 service 定义，方便未来整体替换为云服务。

### 5.4 控制面板 — 独立运维服务

**技术栈：** Go (Gin + Docker SDK) + React (Semi Design)

**部署方式：** Swarm service，单副本，挂载 Docker Socket

**访问方式：** 通过 Traefik 路由，如 `panel.example.com` 或 `api.example.com/panel/`

## 6. 控制面板功能设计

### 6.0 认证与访问控制

**登录认证：**
- 控制面板所有页面和 API 均需登录后访问（除登录页本身）
- 管理员账号在首次启动时通过环境变量或初始化向导设置
- 密码使用 bcrypt 哈希存储
- 登录后签发 JWT Token，前端存储在 httpOnly cookie 中
- Token 过期时间可配置（默认 24h），支持续期

**安全措施：**
- 登录失败限流：连续 5 次失败后锁定 15 分钟
- 所有 API 请求校验 JWT Token
- Traefik Dashboard iframe 嵌入也在登录保护范围内
- 支持配置 IP 白名单（可选，通过 Traefik middleware 实现）

**账号管理：**
- 首版仅支持单管理员账号（够用，控制面板是运维工具）
- 支持在面板内修改密码
- 密码重置：通过环境变量 `ADMIN_RESET=true` 重启后进入重置流程

### 6.1 服务状态监控

- 各 new-api 实例运行状态、CPU/内存占用
- Redis/PostgreSQL 容器状态
- Swarm 节点信息（为多机预留）
- 健康检查状态汇总
- 数据来源：Docker SDK `ServiceList`, `TaskList`, `ContainerStats`

### 6.2 升级与回滚

- COS 版本列表展示（读取 manifest.json）
- 一键下载镜像 tar 包（coscli download）
- 一键加载镜像（docker load + docker tag）
- 滚动升级触发（docker service update --image）
- 升级进度可视化（轮询 task 状态）
- 一键回滚（docker service rollback）
- 升级历史记录

### 6.3 扩缩容管理

- 当前副本数展示
- 滑块/输入框调整副本数
- `docker service scale` 实时生效
- 各实例分布情况（为多机预留）

### 6.4 日志查看

- 各实例实时日志流（docker service logs --follow --tail）
- 按实例筛选
- 关键字搜索和过滤
- 日志级别高亮

### 6.5 流量监控

- iframe 嵌入 Traefik Dashboard（需配置 `X-Frame-Options`）
- Traefik API 数据二次展示：
  - 路由列表及状态
  - 后端服务健康状态
  - 请求量/错误率概览

### 6.6 基础设施管理

- Redis/PG 容器状态查看
- 容器重启操作
- 数据库备份触发（复用 manage.sh backup 逻辑）
- 磁盘/内存使用概览

### 6.7 配置管理

- 环境变量查看（非敏感项）
- Swarm Secrets 列表（仅显示名称，不显示值）
- Swarm Configs 编辑
- 配置变更后触发服务重启

## 7. 镜像分发设计

### 7.1 流程

```
开发机                          COS                       生产机（控制面板）

manage.sh build docker          bucket: new-api/          [检查更新]
  → docker build                  images/                   ↓
  → docker save                     v1.2.3.tar.gz         [一键下载]
  → gzip                           v1.2.2.tar.gz            ↓
  → coscli upload ──────────→     manifest.json ──────→   [加载镜像]
  → 更新 manifest.json                                       ↓
                                                          [滚动升级]
```

### 7.2 manifest.json 结构

```json
{
  "latest": "v1.2.3",
  "versions": [
    {
      "version": "v1.2.3",
      "commit": "abc1234",
      "build_time": "2026-03-27T10:30:00Z",
      "file": "images/v1.2.3.tar.gz",
      "size_mb": 85,
      "changelog": "feat: 新增 xxx 功能"
    },
    {
      "version": "v1.2.2",
      "commit": "def5678",
      "build_time": "2026-03-25T14:00:00Z",
      "file": "images/v1.2.2.tar.gz",
      "size_mb": 83,
      "changelog": "fix: 修复 xxx 问题"
    }
  ]
}
```

### 7.3 开发机命令

```bash
# 构建 + 上传（集成到 manage.sh）
./manage.sh build docker
./manage.sh publish          # docker save → gzip → coscli upload → 更新 manifest
```

### 7.4 版本保留策略

COS 上保留最近 N 个版本（默认 5），旧版本自动清理（可通过 COS 生命周期规则或 manage.sh 实现）。

## 8. 从现有配置的迁移清单

| 现有 | 变更为 |
|------|--------|
| `docker-compose.yml` | `docker-stack.yml`（格式高度兼容） |
| `docker compose up -d` | `docker stack deploy -c docker-stack.yml new-api` |
| 环境变量明文密码 | Swarm Secrets |
| 单实例 new-api，端口 3000 直接暴露 | 多副本，Traefik 代理，不暴露端口到宿主机 |
| `manage.sh` docker 模式 | 新增 swarm 模式命令 |
| 无镜像分发流程 | manage.sh publish + COS + manifest.json |

## 9. 安全考虑

- Docker Socket 仅挂载给 Traefik 和控制面板，使用只读模式（Traefik）
- 控制面板需要认证（JWT），不允许匿名访问
- Swarm Secrets 加密存储敏感配置
- Traefik Dashboard 通过 BasicAuth 或 IP 白名单保护
- 控制面板的 Docker 操作需要审计日志
- COS 访问使用最小权限的 SecretKey

## 10. 项目结构（控制面板）

```
new-api-panel/                    # 独立仓库
├── main.go                       # 入口
├── Dockerfile
├── docker-stack.yml              # 整合所有服务的 Stack 文件
├── internal/
│   ├── handler/                  # HTTP handlers
│   │   ├── service.go            # 服务状态、扩缩容
│   │   ├── upgrade.go            # 升级、回滚
│   │   ├── log.go                # 日志查看
│   │   ├── infra.go              # 基础设施管理
│   │   ├── config.go             # 配置管理
│   │   └── traffic.go            # 流量监控（Traefik API 代理）
│   ├── docker/                   # Docker SDK 封装
│   │   ├── client.go
│   │   ├── service.go            # Swarm service 操作
│   │   └── image.go              # 镜像管理
│   ├── cos/                      # COS 操作封装
│   │   └── client.go
│   └── auth/                     # 认证
│       ├── jwt.go
│       ├── middleware.go          # 登录校验中间件
│       └── login.go              # 登录/密码管理
├── web/                          # React 前端
│   ├── src/
│   │   ├── pages/
│   │   │   ├── Dashboard.tsx     # 总览
│   │   │   ├── Services.tsx      # 服务管理
│   │   │   ├── Upgrade.tsx       # 升级管理
│   │   │   ├── Logs.tsx          # 日志
│   │   │   ├── Traffic.tsx       # 流量（Traefik iframe）
│   │   │   ├── Infra.tsx         # 基础设施
│   │   │   └── Config.tsx        # 配置
│   │   └── ...
│   └── package.json
└── README.md
```

## 11. 非目标（明确不做）

- 不做多集群管理
- 不做 CI/CD 流水线集成（保持手动触发）
- 不做自动扩缩容（保持手动调整副本数）
- 不做日志持久化/聚合（如 ELK），仅查看容器日志
- 不做 APM/链路追踪
