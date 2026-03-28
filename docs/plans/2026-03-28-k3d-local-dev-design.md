# k3d 本地开发环境设计方案

**日期:** 2026-03-28
**状态:** 已批准
**目标:** 在 macOS (Apple Silicon + Podman) 开发机上使用 k3d 创建本地 K3s 集群，复用生产 manifests 进行开发调试

---

## 背景

项目已完成从 Docker Swarm 到 K3s 的迁移，生产环境使用原生 K3s 部署。现需要在开发机上建立一致的 K8s 开发环境，用于：

1. 本地开发和调试 panel 控制面板（依赖 K8s API）
2. 验证 K3s manifests 变更
3. 保持开发/生产环境一致性

## 环境约束

- macOS Apple Silicon (arm64)
- Podman 5.7.1（`docker` alias 到 `podman`）
- Podman machine: 需调整至 6-8GB 内存
- k3d、kubectl 需安装

## 架构设计

### 双环境策略

```
开发环境 (macOS)                    生产环境 (Linux VPS)
┌─────────────────────┐            ┌─────────────────────┐
│  Podman Machine VM  │            │   原生 K3s Server    │
│  ┌───────────────┐  │            │                     │
│  │  k3d cluster  │  │            │  可通过 k3s agent    │
│  │  (K3s in      │  │            │  添加更多节点        │
│  │   containers) │  │            │                     │
│  └───────────────┘  │            └─────────────────────┘
└─────────────────────┘
     ↕ 共享同一套                        ↕ 同一套
   deploy/k3s/ manifests              deploy/k3s/ manifests
```

### 文件结构

```
deploy/
├── k3s/                    # 现有 — K8s manifests（开发/生产共用，不修改）
│   ├── namespace.yaml
│   ├── configmap.yaml
│   ├── secret.yaml
│   ├── postgres.yaml
│   ├── redis.yaml
│   ├── deployment.yaml
│   ├── service.yaml
│   ├── ingress.yaml
│   ├── hpa.yaml
│   └── panel.yaml
├── k3d/                    # 新增 — 本地开发集群配置
│   ├── k3d-config.yaml     # k3d 集群创建配置
│   └── kustomization.yaml  # Kustomize overlay（覆盖镜像 tag、资源限制等）
docker-compose.yml          # 保留 — 不需要 K8s 时的轻量开发备选
```

## k3d 集群配置

### k3d-config.yaml

```yaml
apiVersion: k3d.io/v1alpha5
kind: Simple
metadata:
  name: new-api-dev
servers: 1
agents: 0
image: rancher/k3s:v1.31.4-k3s1
ports:
  - port: 8080:80
    nodeFilters: [loadbalancer]
  - port: 8443:443
    nodeFilters: [loadbalancer]
  - port: 30000:30000
    nodeFilters: [loadbalancer]
  - port: 30090:30090
    nodeFilters: [loadbalancer]
options:
  k3s:
    extraArgs:
      - arg: --disable=traefik
        nodeFilters: [server:*]
```

端口映射说明：

| 服务 | 集群内端口 | NodePort | 本地访问 |
|------|-----------|----------|---------|
| new-api | 3000 | 30000 | localhost:30000 |
| panel | 9090 | 30090 | localhost:30090 |
| Ingress HTTP | 80 | — | localhost:8080 |
| Ingress HTTPS | 443 | — | localhost:8443 |

### Kustomize Overlay

`deploy/k3d/kustomization.yaml` 引用 `../k3s/` 作为 base，覆盖：

- 镜像 tag：`calciumion/new-api:latest` → `new-api:local`，`new-api-panel:latest` → `new-api-panel:local`
- 资源限制：降低 CPU/Memory limits 适配开发机
- Service 类型：添加 NodePort 以便本地直连
- HPA：开发环境禁用（副本固定为 1）

## 镜像管理

使用 `k3d image import` 直接导入本地镜像到集群节点，无需 registry：

```bash
podman build -t new-api:local .
podman build -t new-api-panel:local panel/
k3d image import new-api:local new-api-panel:local -c new-api-dev
```

## manage.sh 命令设计

新增 `k3d` 子命令组：

| 命令 | 功能 |
|------|------|
| `manage.sh k3d setup` | 一键初始化：检测环境 → 安装 k3d/kubectl → 调整 Podman machine → 创建集群 |
| `manage.sh k3d build` | 构建 new-api 和 panel 镜像（tag: local） |
| `manage.sh k3d deploy` | 导入镜像 + kubectl apply -k deploy/k3d/ |
| `manage.sh k3d status` | 显示集群状态、Pod 状态、服务端口 |
| `manage.sh k3d logs [pod]` | 查看指定 Pod 日志 |
| `manage.sh k3d stop` | 暂停集群（保留数据） |
| `manage.sh k3d start` | 恢复集群 |
| `manage.sh k3d destroy` | 销毁集群 |

## Podman 兼容性处理

k3d 通过 Docker socket 通信。脚本需要：

1. 检测 Podman machine 是否运行
2. 确保 `DOCKER_HOST` 指向 Podman socket
3. 检测 Podman machine 内存是否 >= 6GB，不足时提示调整
4. 兼容性问题时给出明确错误信息和解决建议

## 开发工作流

```
# 首次设置
manage.sh k3d setup

# 日常开发
manage.sh k3d build      # 构建镜像
manage.sh k3d deploy     # 部署到集群
manage.sh k3d status     # 查看状态
manage.sh k3d logs       # 查看日志

# 调试 panel（本地运行连集群 K8s API）
export KUBECONFIG=$(k3d kubeconfig get new-api-dev)
cd panel && go run main.go

# 集群生命周期
manage.sh k3d stop       # 暂停
manage.sh k3d start      # 恢复
manage.sh k3d destroy    # 销毁重建
```

## 与现有部署的关系

- `docker-compose.yml`：保留，用于不需要 K8s 的轻量开发场景
- `deploy/k3s/`：不修改，开发和生产共用
- `deploy/k3d/`：新增，仅包含 k3d 配置和 Kustomize overlay
- 生产环境：继续使用原生 K3s，支持通过 `k3s agent` 添加节点扩展算力
