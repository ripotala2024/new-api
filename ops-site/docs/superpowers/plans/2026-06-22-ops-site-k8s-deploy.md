# ops-site 容器化 + k8s 部署 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 ops-site 打成容器镜像并推到阿里云北京 registry，配齐 k8s 裸 manifest 单副本部署。

**Architecture:** 沿用现有自洽 Dockerfile（纯 Go embed，无前端构建链），仅参数化构建架构。k8s 用独立 namespace `ops-site`、单副本 Deployment（Recreate）+ PVC 持久化 SQLite/portal.yaml、原生 Secret/ConfigMap 注入配置、Ingress 走 TLS+IP 白名单。镜像构建与部署各一个脚本，复用根 `.env`。

**Tech Stack:** Go（已有二进制）、Docker 多阶段构建、Kubernetes（裸 YAML manifest）、bash 脚本、阿里云容器镜像服务。

## Global Constraints

- 所有交付物置于 `ops-site/` 内部，独立部署管理，与主站 `new-api` 非强关联。
- namespace 固定 `ops-site`；与主站 `new-api` 隔离。
- 工作负载必须 `replicas: 1` + `strategy.type: Recreate`（SQLite 单写，禁止两 Pod 并存）。
- 镜像目标：`registry.cn-beijing.aliyuncs.com/tjydy/ops-site:<IMAGE_TAG_3001>`；registry 地址/namespace/tag 复用根 `.env` 的 `REGISTRY_URL`/`REGISTRY_NAMESPACE`/`IMAGE_TAG_3001`。
- 容器监听端口 `OPS_SITE_PORT` 默认 `3002`。
- 探针用 `GET /login`（免鉴权稳定返 200）。
- 敏感真值（admin 口令、`OPS_SESSION_KEY`、各 station SK、`OPS_BENCH_SK`、`OPS_DINGTALK_SECRET`）只进 Secret，不进 git；仓库只放 `secret.example.yaml` 占位。
- `stations.yaml` 只读挂载（代码不写它）；`portal.yaml` 经 `OPS_PORTAL_CONFIG=/app/data/portal.yaml` 落 PVC（文件缺失自动降级空列表，首次写回自建，无需 seed）。
- 品牌标识（new-api / QuantumNous）按根 CLAUDE.md Rule 5 原样保留。
- 代码检索先用 acemcp `search_context`，定义/引用导航用 LSP。

## 任务概览

- Task 1：Dockerfile 构建架构参数化 + 本地镜像冒烟
- Task 2：deploy/k8s 基础资源（namespace + configmap + secret.example + pvc）
- Task 3：deploy/k8s 工作负载（deployment + service）
- Task 4：deploy/k8s 入口（ingress，TLS + IP 白名单）
- Task 5：scripts/image.sh（build + push，复用根 .env）
- Task 6：scripts/deploy.sh（kubectl apply 编排）+ 集群冒烟

---

### Task 1: Dockerfile 构建架构参数化

现有 Dockerfile 已自洽（纯 Go embed，无前端构建链）。唯一改动：把硬编码 `GOARCH=amd64` 改为构建参数，支持多架构，默认仍 amd64。不动多阶段结构与 embed 逻辑。

**Files:**
- Modify: `ops-site/Dockerfile`（builder 阶段 ENV 块）

**Interfaces:**
- Consumes: 无
- Produces: 镜像可经 `docker build --build-arg TARGETARCH=amd64 -t ops-site:test .` 构建；ENTRYPOINT 仍 `/app/ops-site`，CMD 仍 `serve --stations /app/stations.yaml`，监听 3002。

- [ ] **Step 1: 改 Dockerfile builder 阶段，GOARCH 参数化**

把现有：

```dockerfile
FROM golang:alpine AS builder

ENV GOPROXY=https://goproxy.cn,direct \
    GO111MODULE=on \
    CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=amd64
```

改为：

```dockerfile
FROM golang:alpine AS builder

ARG TARGETARCH=amd64

ENV GOPROXY=https://goproxy.cn,direct \
    GO111MODULE=on \
    CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=${TARGETARCH}
```

- [ ] **Step 2: 本地构建镜像，验证成功**

Run:
```bash
cd ops-site && docker build -t ops-site:test .
```
Expected: 构建成功，最终 stage 输出 `debian:bookworm-slim` 镜像，无报错。

- [ ] **Step 3: 起容器冒烟，验证 /login 返 200 且 embed 资源完整**

Run:
```bash
docker run -d --name ops-smoke -p 13002:3002 \
  -e OPS_SITE_MODE=dev -e OPS_ADMIN_USER=ops -e OPS_ADMIN_PASSWORD=test \
  -e OPS_SESSION_KEY=0123456789abcdef0123456789abcdef \
  ops-site:test
sleep 2
curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:13002/login
curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:13002/static/shell.css
docker rm -f ops-smoke
```
Expected: 两条 curl 均输出 `200`（`/login` 登录页 + embed 的 shell.css 都在镜像里，证明不依赖 web_dist）。

- [ ] **Step 4: Commit**

```bash
git add ops-site/Dockerfile
git commit -m "build(ops-site): Dockerfile 构建架构参数化(ARG TARGETARCH)"
```

---

### Task 2: k8s 基础资源（namespace + configmap + secret 样例 + pvc）

四个无依赖的基础资源。ConfigMap 拆两个：`ops-site-config`（envFrom 注入开关）与 `ops-site-stations`（挂 stations.yaml 文件）。Secret 只放占位样例。

**Files:**
- Create: `ops-site/deploy/k8s/namespace.yaml`
- Create: `ops-site/deploy/k8s/configmap.yaml`
- Create: `ops-site/deploy/k8s/secret.example.yaml`
- Create: `ops-site/deploy/k8s/pvc.yaml`

**Interfaces:**
- Consumes: 无
- Produces: namespace `ops-site`；ConfigMap `ops-site-config`（envFrom 源）、`ops-site-stations`（含 key `stations.yaml`）；Secret `ops-site-secrets`（envFrom 源，样例）；PVC `ops-site-data`（Deployment 挂 `/app/data`）。

- [ ] **Step 1: 创建 namespace.yaml**

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: ops-site
```

- [ ] **Step 2: 创建 configmap.yaml（两个 ConfigMap）**

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: ops-site-config
  namespace: ops-site
data:
  OPS_SITE_MODE: "prod"
  OPS_SITE_PORT: "3002"
  OPS_ADMIN_USER: "ops"
  OPS_FEATURES: "channel,report,sqltpl,maintenance,modeltest,portal,balance,logdegrade,alert,dashboard"
  OPS_SITE_PROD_ALLOWED_CIDRS: "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
  OPS_DINGTALK_WEBHOOK: ""
  OPS_PORTAL_CONFIG: "/app/data/portal.yaml"
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: ops-site-stations
  namespace: ops-site
data:
  stations.yaml: |
    # 主站注册表：SK 只放 env 引用名(sk_env)，真值在 Secret。
    # 按实际部署填写，下面为占位结构。
    stations:
      - id: cn
        base_url: http://new-api.new-api.svc.cluster.local:3000
        sk_env: OPS_SK_CN
        uid: 1
```

- [ ] **Step 3: 创建 secret.example.yaml（占位，不进真值）**

```yaml
# 样例：真实 Secret 由运维 kubectl apply 或 create secret 注入，勿提交真值。
# kubectl -n ops-site create secret generic ops-site-secrets \
#   --from-literal=OPS_ADMIN_PASSWORD=... --from-literal=OPS_SESSION_KEY=...
apiVersion: v1
kind: Secret
metadata:
  name: ops-site-secrets
  namespace: ops-site
type: Opaque
stringData:
  OPS_ADMIN_PASSWORD: "change-me"
  OPS_SESSION_KEY: "0123456789abcdef0123456789abcdef"
  OPS_SK_CN: "sk-cn-replace-me"
  OPS_SK_US: "sk-us-replace-me"
  OPS_SK_LOCAL: "sk-local-replace-me"
  OPS_BENCH_SK: ""
  OPS_DINGTALK_SECRET: ""
```

- [ ] **Step 4: 创建 pvc.yaml**

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: ops-site-data
  namespace: ops-site
spec:
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 1Gi
```

- [ ] **Step 5: 客户端校验四个清单语法**

Run:
```bash
cd ops-site && for f in namespace configmap secret.example pvc; do
  kubectl apply --dry-run=client -f deploy/k8s/$f.yaml; done
```
Expected: 每个文件输出 `... created (dry run)`，无 YAML/schema 报错。

- [ ] **Step 6: Commit**

```bash
git add ops-site/deploy/k8s/namespace.yaml ops-site/deploy/k8s/configmap.yaml ops-site/deploy/k8s/secret.example.yaml ops-site/deploy/k8s/pvc.yaml
git commit -m "feat(ops-site): k8s 基础资源(ns/configmap/secret样例/pvc)"
```

---

### Task 3: k8s 工作负载（deployment + service）

单副本 Deployment，Recreate 策略，envFrom 注入 Secret+ConfigMap，stations.yaml 只读挂载，PVC 挂 /app/data，探针用 /login。Service 暴露 3002。

**Files:**
- Create: `ops-site/deploy/k8s/deployment.yaml`
- Create: `ops-site/deploy/k8s/service.yaml`

**Interfaces:**
- Consumes: Secret `ops-site-secrets`、ConfigMap `ops-site-config`/`ops-site-stations`、PVC `ops-site-data`（均 Task 2）；镜像 `registry.cn-beijing.aliyuncs.com/tjydy/ops-site:latest`（Task 5 推送）。
- Produces: Deployment `ops-site`（label `app: ops-site`）；Service `ops-site`（ClusterIP，port 3002 → targetPort 3002）。

- [ ] **Step 1: 创建 deployment.yaml**

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: ops-site
  namespace: ops-site
  labels:
    app: ops-site
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app: ops-site
  template:
    metadata:
      labels:
        app: ops-site
    spec:
      containers:
        - name: ops-site
          image: registry.cn-beijing.aliyuncs.com/tjydy/ops-site:latest
          imagePullPolicy: IfNotPresent
          ports:
            - containerPort: 3002
          envFrom:
            - configMapRef:
                name: ops-site-config
            - secretRef:
                name: ops-site-secrets
          volumeMounts:
            - name: data
              mountPath: /app/data
            - name: stations
              mountPath: /app/stations.yaml
              subPath: stations.yaml
              readOnly: true
          readinessProbe:
            httpGet:
              path: /login
              port: 3002
            initialDelaySeconds: 5
            periodSeconds: 10
          livenessProbe:
            httpGet:
              path: /login
              port: 3002
            initialDelaySeconds: 20
            periodSeconds: 20
      volumes:
        - name: data
          persistentVolumeClaim:
            claimName: ops-site-data
        - name: stations
          configMap:
            name: ops-site-stations
```

- [ ] **Step 2: 创建 service.yaml**

```yaml
apiVersion: v1
kind: Service
metadata:
  name: ops-site
  namespace: ops-site
spec:
  type: ClusterIP
  selector:
    app: ops-site
  ports:
    - name: http
      port: 3002
      targetPort: 3002
```

- [ ] **Step 3: 客户端校验**

Run:
```bash
cd ops-site && kubectl apply --dry-run=client -f deploy/k8s/deployment.yaml -f deploy/k8s/service.yaml
```
Expected: `deployment.apps/ops-site created (dry run)` 与 `service/ops-site created (dry run)`，无报错。

- [ ] **Step 4: Commit**

```bash
git add ops-site/deploy/k8s/deployment.yaml ops-site/deploy/k8s/service.yaml
git commit -m "feat(ops-site): k8s 工作负载(单副本Recreate Deployment + Service)"
```

---

### Task 4: k8s 入口（ingress，TLS + IP 白名单）

ops-site 是运维后台（admin 口令 + 各站 SK），Ingress 必须 TLS + IP 白名单，绝不裸暴露公网。用 nginx ingress 的 whitelist annotation；TLS 引用一个需运维预置的 Secret。

**Files:**
- Create: `ops-site/deploy/k8s/ingress.yaml`

**Interfaces:**
- Consumes: Service `ops-site:3002`（Task 3）；TLS Secret `ops-site-tls`（运维预置，不在本计划范围）。
- Produces: Ingress `ops-site`，host 占位 `ops-site.example.com`（部署时按实际域名改）。

- [ ] **Step 1: 创建 ingress.yaml**

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: ops-site
  namespace: ops-site
  annotations:
    # 仅放行内网/办公网段，按实际改；运维后台禁止公网裸暴露。
    nginx.ingress.kubernetes.io/whitelist-source-range: "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
    nginx.ingress.kubernetes.io/ssl-redirect: "true"
spec:
  ingressClassName: nginx
  tls:
    - hosts:
        - ops-site.example.com
      secretName: ops-site-tls
  rules:
    - host: ops-site.example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: ops-site
                port:
                  number: 3002
```

- [ ] **Step 2: 客户端校验**

Run:
```bash
cd ops-site && kubectl apply --dry-run=client -f deploy/k8s/ingress.yaml
```
Expected: `ingress.networking.k8s.io/ops-site created (dry run)`，无报错。

- [ ] **Step 3: Commit**

```bash
git add ops-site/deploy/k8s/ingress.yaml
git commit -m "feat(ops-site): k8s Ingress(TLS + IP白名单)"
```

---

### Task 5: scripts/image.sh（build + push）

构建并推送镜像，复用根 `.env` 的 registry 配置。脚本在 `ops-site/` 内，但读上级仓库根 `.env`。tag 优先用 `IMAGE_TAG_3001`，缺省回退 `latest`。

**Files:**
- Create: `ops-site/scripts/image.sh`

**Interfaces:**
- Consumes: 根 `.env` 的 `REGISTRY_URL`、`REGISTRY_NAMESPACE`、`IMAGE_TAG_3001`；Dockerfile（Task 1）。
- Produces: 推送 `${REGISTRY_URL}/${REGISTRY_NAMESPACE}/ops-site:${TAG}` 到远端 registry。`deploy.sh`（Task 6）按相同规则拼镜像引用。

- [ ] **Step 1: 创建 scripts/image.sh**

行为锁定：脚本须从仓库根 `.env` 读取 registry 三元组；tag 为空时回退 `latest`；构建用 Task 1 的 Dockerfile；登录态缺失时 push 失败要可见报错（set -e）。

```bash
#!/usr/bin/env bash
# 构建并推送 ops-site 镜像。复用仓库根 .env 的 registry 配置。
set -euo pipefail

cd "$(dirname "$0")/.."          # 进入 ops-site/
ROOT_ENV="../.env"               # 仓库根 .env

if [[ -f "$ROOT_ENV" ]]; then
  set -a; source "$ROOT_ENV"; set +a
fi

REGISTRY_URL="${REGISTRY_URL:?REGISTRY_URL 未配置(根 .env)}"
REGISTRY_NAMESPACE="${REGISTRY_NAMESPACE:?REGISTRY_NAMESPACE 未配置(根 .env)}"
TAG="${IMAGE_TAG_3001:-latest}"
IMAGE="${REGISTRY_URL}/${REGISTRY_NAMESPACE}/ops-site:${TAG}"

echo "==> 构建镜像: ${IMAGE}"
docker build -t "${IMAGE}" .

echo "==> 推送镜像: ${IMAGE}"
docker push "${IMAGE}"

echo "==> 完成: ${IMAGE}"
```

- [ ] **Step 2: 赋可执行权限**

Run:
```bash
chmod +x ops-site/scripts/image.sh
```

- [ ] **Step 3: 验证脚本能正确拼出镜像引用（不实际 push）**

Run（dry：临时改 docker 为 echo 验证变量拼接）：
```bash
cd ops-site && bash -c '
  ROOT_ENV="../.env"; [[ -f "$ROOT_ENV" ]] && { set -a; source "$ROOT_ENV"; set +a; }
  TAG="${IMAGE_TAG_3001:-latest}"
  echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/ops-site:${TAG}"
'
```
Expected: 输出形如 `registry.cn-beijing.aliyuncs.com/tjydy/ops-site:latest`（或 .env 里设了 IMAGE_TAG_3001 则用该 tag）。

- [ ] **Step 4: Commit**

```bash
git add ops-site/scripts/image.sh
git commit -m "feat(ops-site): image.sh 构建推送脚本(复用根.env registry)"
```

---

### Task 6: scripts/deploy.sh（apply 编排）+ 集群冒烟

按依赖顺序 apply 全套 manifest，并把 Deployment 的镜像替换为 image.sh 同规则拼出的引用。最后做集群冒烟验证（spec §7 第 5 条）。

**Files:**
- Create: `ops-site/scripts/deploy.sh`

**Interfaces:**
- Consumes: `deploy/k8s/*.yaml`（Task 2-4）；根 `.env` registry 三元组（Task 5 同规则）。
- Produces: 无（终态部署动作）。

- [ ] **Step 1: 创建 scripts/deploy.sh**

行为锁定：先 apply 基础资源（ns→configmap→pvc）再 apply 工作负载与入口；Deployment 镜像 tag 用根 `.env` 的 `IMAGE_TAG_3001`（缺省 latest）经 `kubectl set image` 覆盖，避免清单里写死 tag 漂移；secret.example 不自动 apply（提示运维手动注入真值）。

```bash
#!/usr/bin/env bash
# 部署 ops-site 到 k8s。基础资源→工作负载→入口，按序 apply。
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT_ENV="../.env"
[[ -f "$ROOT_ENV" ]] && { set -a; source "$ROOT_ENV"; set +a; }

NS="ops-site"
TAG="${IMAGE_TAG_3001:-latest}"
IMAGE="${REGISTRY_URL:?}/${REGISTRY_NAMESPACE:?}/ops-site:${TAG}"

echo "==> apply 基础资源"
kubectl apply -f deploy/k8s/namespace.yaml
kubectl apply -f deploy/k8s/configmap.yaml
kubectl apply -f deploy/k8s/pvc.yaml

if ! kubectl -n "$NS" get secret ops-site-secrets >/dev/null 2>&1; then
  echo "!! 未发现 Secret ops-site-secrets，请先注入真值(勿用 secret.example.yaml 占位)。"
  echo "   参考: kubectl -n $NS create secret generic ops-site-secrets --from-literal=..."
  exit 1
fi

echo "==> apply 工作负载与入口"
kubectl apply -f deploy/k8s/deployment.yaml
kubectl apply -f deploy/k8s/service.yaml
kubectl apply -f deploy/k8s/ingress.yaml

echo "==> 设置镜像: ${IMAGE}"
kubectl -n "$NS" set image deployment/ops-site ops-site="${IMAGE}"

echo "==> 等待 rollout"
kubectl -n "$NS" rollout status deployment/ops-site --timeout=120s
echo "==> 完成"
```

- [ ] **Step 2: 赋可执行权限**

Run:
```bash
chmod +x ops-site/scripts/deploy.sh
```

- [ ] **Step 3: 集群冒烟（需可用集群 + 已注入真实 Secret）**

Run:
```bash
cd ops-site
bash scripts/image.sh
bash scripts/deploy.sh
kubectl -n ops-site get pods -l app=ops-site
kubectl -n ops-site port-forward deploy/ops-site 13002:3002 &
sleep 3
curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:13002/login
kill %1 2>/dev/null || true
```
Expected: Pod 状态 `Running` 且 `READY 1/1`；curl `/login` 返 `200`。

- [ ] **Step 4: 验证 prod 白名单 fail-fast（spec §7 第 4 条）**

Run（临时把 CIDR 配错，确认 Pod 进 CrashLoop 即 fail-fast 生效；验证后还原）：
```bash
kubectl -n ops-site set env deployment/ops-site OPS_SITE_PROD_ALLOWED_CIDRS=1.2.3.4/32
kubectl -n ops-site rollout status deployment/ops-site --timeout=40s || true
kubectl -n ops-site get pods -l app=ops-site
# 还原：
kubectl -n ops-site set env deployment/ops-site --from=configmap/ops-site-config
```
Expected: 配错后新 Pod 因出站目标不在白名单启动失败（CrashLoopBackOff 或 not Ready）；还原后恢复 Running。
> 注：若当前代码尚未实现该 fail-fast，记录实际行为即可，不阻塞——探针 initialDelay 已为启动校验留足。

- [ ] **Step 5: Commit**

```bash
git add ops-site/scripts/deploy.sh
git commit -m "feat(ops-site): deploy.sh apply编排 + 镜像注入 + secret守卫"
```

## Self-Review 结论

- **Spec 覆盖**：§2 配置注入→Task 2/3；§3 探针/fail-fast→Task 3/6；§4 portal.yaml 落 PVC→Task 2(OPS_PORTAL_CONFIG)+Task 3(挂载)；§6 交付物清单→Task 1-6 全覆盖；§7 六条验证→Task 1(2/3)、Task 6(4/5/6)分布命中。seed 逻辑经代码核实为非必须（缺失降级、首写自建），已从交付物移除并在 Global Constraints 说明。
- **Placeholder**：无 TBD/TODO；每步含可执行命令与预期输出。
- **类型/命名一致**：资源名 `ops-site-config`/`ops-site-stations`/`ops-site-secrets`/`ops-site-data` 跨 Task 2/3 一致；镜像引用拼接规则在 Task 5/6 一致（`${REGISTRY_URL}/${REGISTRY_NAMESPACE}/ops-site:${TAG}`，TAG 回退 latest）。
- **锁行为非实现**：脚本代码块为部署契约（命令/顺序/守卫），探针与白名单以行为描述锁定。






