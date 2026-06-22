# ops-site 容器化 + k8s 部署设计

> 状态：已批准（brainstorming 设计稿）
> 日期：2026-06-22
> 范围：把 ops-site 打包成容器镜像，部署到 k8s。清单与脚本全部置于 `ops-site/` 内部，独立部署与管理，与主站 `new-api` 非强关联。

## 1. 背景与现状

ops-site 是独立 Go module（`github.com/QuantumNous/new-api/ops-site`）的轻量运维外壳：单二进制 + `//go:embed` 静态资源，无前端构建链，监听 `:3002`。配置走 `.env`（admin 口令、`OPS_SESSION_KEY`、各 station SK、bench SK、钉钉 secret）+ `stations.yaml`/`portal.yaml`；本地状态落命名空间 SQLite（`/app/data` 下 balance/logdegrade/analytics）。prod 模式启动期做出站网段白名单 fail-fast。

已有产物：
- `Dockerfile`：两阶段构建（golang:alpine → debian:bookworm-slim），`COPY internal/` 把 embed 资源带进去，无前端构建阶段。**现状自洽**。
- 尚无任何 k8s 清单。

关键事实（探查确认）：
- 真正 embed 的是 `internal/shell/server/static/*`（3 个已提交的 vanilla JS/CSS）与各 feature 的 `//go:embed ui/*`，均已提交进源码。`internal/server/web_dist/` 是**死目录**，无任何 Go 引用、无 `go:embed`，`.dockerignore` 已将其排除——无需理会。`build.sh` 中的 `bun run build` 是未启用的历史遗留链路，与镜像构建无关。
- 无专用健康端点；`GET /login` 免鉴权、稳定返 200，可作探针。
- `portal.yaml` 运行时被 portal feature 原子 rename 写回（可写）；`stations.yaml` 是只读寻址注册表（代码不写它）。

## 2. 锁定决策

| 维度 | 决策 | 理由 |
|---|---|---|
| 工作负载类型 | Deployment，`replicas: 1`，`strategy: Recreate` | SQLite 不支持多写；RollingUpdate 会让两 Pod 同时持写锁冲突 |
| 持久化 | PVC（RWO，1Gi）挂 `/app/data` | 命名空间 SQLite + portal.yaml 落盘 |
| 敏感配置 | 原生 k8s Secret，`envFrom` 注入 | 无额外依赖，贴合现有 `.env` 不进 git 惯例 |
| 非敏感配置 | ConfigMap，`envFrom` 注入 | 开关/模式/白名单 |
| stations.yaml | ConfigMap volumeMount（只读）到 `/app/stations.yaml` | 纯寻址，代码不写 |
| 镜像仓库 | `registry.cn-beijing.aliyuncs.com/tjydy/ops-site:<IMAGE_TAG_3001>` | 复用根 `.env` 配置；`IMAGE_TAG_3001` 是预留空槽 |
| namespace | 独立 `ops-site` | 与主站 `new-api` 隔离，独立部署管理 |
| 清单组织 | 裸 manifest（方案 A），置于 `ops-site/deploy/k8s/` | 零额外工具依赖，最贴合"独立、轻量、单副本" |

## 3. 整体架构

```
┌─────────────────────────────────────────────┐
│  k8s namespace: ops-site (独立,不与主站共享)   │
│                                               │
│  Ingress(TLS + IP白名单) → Service(ClusterIP)│
│         ↓                                     │
│  Deployment(replicas=1, strategy=Recreate)    │
│    └ Pod: ops-site 容器 :3002                 │
│        ├ env ← Secret(SK/口令/session key)    │
│        ├ env ← ConfigMap(MODE/PORT/FEATURES)  │
│        ├ /app/stations.yaml ← ConfigMap(只读) │
│        └ /app/data + portal.yaml ← PVC(可写)  │
└─────────────────────────────────────────────┘
```

- 入站：外部 → Ingress（TLS 终止 + IP 白名单 annotation）→ Service:3002 → Pod。
- 出站：Pod → 各 station base_url（经 `Deps.Upstream` 的 HTTP SQLExec / admin REST），受 prod 网段白名单约束。
- 周期 job：balance/logdegrade/alert 的 interval job 在进程内由外壳调度。单副本下无重复执行——这是锁死单副本的另一理由。

## 4. 配置注入与持久化

按"敏感/非敏感 × 只读/可写"四象限落地：

| 来源 | k8s 资源 | 挂载方式 | 内容 |
|---|---|---|---|
| 敏感真值 | Secret `ops-site-secrets` | `envFrom` | `OPS_ADMIN_PASSWORD`、`OPS_SESSION_KEY`、`OPS_SK_CN/US/LOCAL`、`OPS_BENCH_SK`、`OPS_DINGTALK_SECRET` |
| 非敏感开关 | ConfigMap `ops-site-config` | `envFrom` | `OPS_SITE_MODE`、`OPS_SITE_PORT`、`OPS_ADMIN_USER`、`OPS_FEATURES`、`OPS_SITE_PROD_ALLOWED_CIDRS`、`OPS_DINGTALK_WEBHOOK`、`OPS_PORTAL_CONFIG` |
| 只读寻址注册表 | ConfigMap `ops-site-stations` | volumeMount → `/app/stations.yaml`（只读） | `stations.yaml` 全文（SK 只放 env 引用名，无真值） |
| 可写运行时状态 | PVC `ops-site-data` | volumeMount → `/app/data` | 命名空间 SQLite + `portal.yaml` |

两个必须处理的细节：

1. **portal.yaml 可写**：portal feature 运行时原子 rename 写回它。设 `OPS_PORTAL_CONFIG=/app/data/portal.yaml`，放进 PVC。首次启动若文件缺失，由入口逻辑（或 initContainer）从镜像内置样例 seed 一份到 PVC。stations.yaml 只读，无此问题。

2. **Secret 不进 git**：仓库只放 `secret.example.yaml`（占位值）；真实 Secret 由 `kubectl create secret` 或运维手动 apply，与 `.env` 不进 git 的惯例一致。

## 5. 健康检查与错误处理

- **探针**：用 `GET /login`（免鉴权、稳定返 200）作 `readinessProbe` + `livenessProbe`。`initialDelaySeconds` 给足，覆盖 Go 启动 + prod 网段白名单校验耗时。
- **启动 fail-fast**：prod 模式下 station base_url 不在白名单会启动失败 → CrashLoopBackOff。这是预期行为。要求 `OPS_SITE_PROD_ALLOWED_CIDRS` 在 ConfigMap 配全，否则探针永不就绪。
- **安全红线**：ops-site 是运维后台（admin 口令 + 各站 SK），Ingress **必须** TLS，**强烈建议** IP 白名单 / 内网 only，绝不裸暴露公网。

## 6. 交付物清单

全部在 `ops-site/` 内部，专属：

```
ops-site/
├── Dockerfile                    # 改:GOARCH 参数化(ARG TARGETARCH),其余不动
├── deploy/k8s/
│   ├── namespace.yaml            # ns: ops-site
│   ├── configmap.yaml            # ops-site-config(开关) + ops-site-stations(stations.yaml)
│   ├── secret.example.yaml       # 占位,不进真值
│   ├── pvc.yaml                  # ops-site-data, RWO, 1Gi
│   ├── deployment.yaml           # replicas=1, Recreate, 探针, envFrom, 挂载
│   ├── service.yaml              # ClusterIP :3002
│   └── ingress.yaml              # TLS + IP 白名单 annotation
└── scripts/
    ├── image.sh                  # build+push,复用根 .env(REGISTRY_URL/NAMESPACE),填 IMAGE_TAG_3001
    └── deploy.sh                 # kubectl apply -f deploy/k8s/(可注入 image tag)
```

Dockerfile 改动最小化：仅 `GOARCH=amd64` 改为 `ARG TARGETARCH` 参数化（默认 amd64），保留多阶段构建与 embed 逻辑；如需 seed portal.yaml，在入口处理。

## 7. 测试与验证（声明完成前必做）

1. `docker build` 本地成功；`docker run` 起容器，探 `/login` 返 200、首页可登录。
2. 验证 embed 资源完整：static JS/CSS + 各 feature UI 都在镜像里，不依赖 web_dist。
3. portal.yaml seed：空 PVC 首启自动 seed；CRUD 写回不丢。
4. prod 白名单 fail-fast：故意配错 CIDR，验证 Pod 进 CrashLoop（确认 fail-fast 生效）。
5. `kubectl apply` 全套清单到测试 namespace，Pod Ready，Ingress 可达。
6. `image.sh` 正确读根 `.env` 拼出 `registry.cn-beijing.aliyuncs.com/tjydy/ops-site:<tag>` 并 push。

## 8. YAGNI（明确不做）

- 不做 HPA（单副本）。
- 不做 kustomize / Helm 分层（裸 manifest 足够）。
- 不做 ServiceMonitor / Prometheus 接入（本次不涉及）。
- 不做多环境 overlay（如后续需 dev/prod 共存再升级为 kustomize）。

## 9. 风险与回滚

- **单副本可用性**：Recreate 滚更时有短暂不可用窗口（秒级）。运维站可接受。
- **PVC 绑定**：RWO 卷绑定单节点；节点故障需调度到能挂载该卷的节点。生产应配合存储类的可迁移性。
- **回滚**：镜像 tag 化，`kubectl rollout undo` 或重 apply 旧 tag 即可回退；PVC 数据保留。
