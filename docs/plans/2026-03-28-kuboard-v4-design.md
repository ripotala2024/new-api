# Kuboard v4 集群内部署设计

## 背景

在 k3d/k3s 环境中部署 Kuboard v4 作为 K8s Web 管理工具，用于日常巡检和排障，避免每次 SSH 上去敲 kubectl。需同时支持本地 k3d 开发和生产 k3s 环境。

## 方案选型

对比了 Kuboard v4、Headlamp、Skooner 三个方案，最终选择 Kuboard v4：
- 多集群管理 + 独立用户权限体系，满足生产需求
- 中文 UI，排障效率高
- 内置 etcd 存储元数据，~200-400MB 内存开销可接受

## 部署架构

采用 K8s 集群内部署，与现有 new-api、panel 服务统一管理。

### 资源规划

| 项目 | 值 |
|---|---|
| namespace | `new-api` |
| 镜像 | `eipwork/kuboard:v4` |
| 容器端口 | 80 |
| NodePort (k3d) | 30080 |
| 持久化 | hostPath `/kuboard-data` |
| 资源 requests | 128Mi |
| 资源 limits | 512Mi |

### RBAC

Kuboard 需要集群级别的读写权限。创建 ServiceAccount + ClusterRole + ClusterRoleBinding，权限覆盖所有常用 K8s 资源类型。

### 访问方式

- k3d 本地: `http://localhost:30080`
- 生产: 通过 Ingress 或 ClusterIP 内部访问

## 文件变更清单

| 文件 | 操作 | 说明 |
|---|---|---|
| `deploy/k3s/kuboard.yaml` | 新增 | SA + RBAC + Deployment + Service + PVC |
| `deploy/k3d/kustomization.yaml` | 修改 | 添加 kuboard 资源引用 |
| `deploy/k3d/k3d-config.yaml` | 修改 | 添加 30080 端口映射 |
| `deploy/k3d/patches/service-nodeport.yaml` | 修改 | 添加 kuboard NodePort patch |

## 注意事项

- Kuboard 内置 etcd 需要持久化，hostPath 挂载即可
- k3d 集群需要重建才能生效新的端口映射
- 首次访问需要设置管理员密码
