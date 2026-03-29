# Docker Compose → K3S 无感迁移实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 将 new-api 应用层从 Docker Compose 无感迁移到 K3S，数据层（PG/Redis）保留在 Compose 中，通过 Nginx upstream 实现零停机流量切换。

**Architecture:** K3S 只管应用层（new-api、panel、docs、kuboard），PG/Redis 留在 Docker Compose 中作为外部数据库。K3S Pod 通过宿主机 IP + 暴露端口连接数据层。Nginx upstream 权重切换实现灰度迁移，SSE 长连接自然结束后再停旧服务。

**Tech Stack:** K3S, Docker Compose, Nginx, PostgreSQL 15, Redis, Kustomize

---

## 前置条件

- Linux 服务器已安装 K3S（`./manage.sh k3s setup`）
- 镜像已推送到阿里云仓库（`./manage.sh registry publish`）
- 当前 Docker Compose 正常运行 new-api + PG + Redis
- Nginx 已配置域名反代到 localhost:3000

---

## Task 1: 暴露 Docker Compose 数据层端口

**目的:** 让 K3S Pod 能通过宿主机 IP 访问 PG 和 Redis。

**Files:**
- Modify: `docker-compose.yml:69-82` (postgres 服务添加端口映射)
- Modify: `docker-compose.yml:60-67` (redis 服务添加端口映射)

**Step 1: 修改 docker-compose.yml，暴露 PG 和 Redis 端口**

```yaml
  redis:
    image: redis:latest
    container_name: redis
    restart: always
    ports:
      - "6379:6379"
    volumes:
      - ./data/redis:/data
    networks:
      - new-api-network

  postgres:
    image: postgres:15
    container_name: postgres
    restart: always
    environment:
      POSTGRES_USER: root
      POSTGRES_PASSWORD: 123456
      POSTGRES_DB: new-api
    ports:
      - "5432:5432"
    volumes:
      - ./data/postgres:/var/lib/postgresql/data
    networks:
      - new-api-network
```

**Step 2: 应用变更（会短暂重启 PG/Redis 容器，约 3-5 秒）**

> **安全说明:** 端口暴露到 `0.0.0.0`（默认），K3S Pod 通过宿主机内网 IP 连接。
> 请确保服务器防火墙/安全组已限制 5432 和 6379 端口的外部访问，仅允许本机和内网。
> 如果是云服务器，安全组默认不开放这些端口，无需额外操作。

```bash
# 建议在低峰期执行
docker compose up -d redis postgres
```

**Step 3: 验证端口暴露成功**

```bash
# 验证 PG
psql -h 127.0.0.1 -U root -d new-api -c "SELECT 1;"
# 或者
ss -tlnp | grep 5432

# 验证 Redis
redis-cli -h 127.0.0.1 ping
# 或者
ss -tlnp | grep 6379
```

Expected: PG 返回查询结果，Redis 返回 `PONG`。

**Step 4: 验证 Docker Compose 的 new-api 仍正常工作**

```bash
curl -s http://localhost:3000/api/status | grep success
```

Expected: 返回 `"success":true`

**Step 5: 提交变更**

```bash
git add docker-compose.yml
git commit -m "chore(compose): 暴露 PG/Redis 宿主机端口，供 K3S Pod 连接"
```

---

## Task 2: 创建 K3S 外部数据库配置

**目的:** 新建一套 K3S 配置，不部署 PG/Redis StatefulSet，而是通过 ExternalName Service 或直接 IP 连接 Compose 的数据层。

**Files:**
- Create: `deploy/k3s-external-db/kustomization.yaml`
- Create: `deploy/k3s-external-db/configmap-patch.yaml`
- Create: `deploy/k3s-external-db/secret-patch.yaml`
- Create: `deploy/k3s-external-db/service-external-pg.yaml`
- Create: `deploy/k3s-external-db/service-external-redis.yaml`

**Step 1: 创建 kustomization.yaml — 基于 k3s base，移除内部 PG/Redis，添加外部服务**

```yaml
# deploy/k3s-external-db/kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - ../k3s/namespace.yaml
  - ../k3s/configmap.yaml
  - ../k3s/secret.yaml
  - ../k3s/deployment.yaml
  - ../k3s/service.yaml
  - ../k3s/panel.yaml
  - ../k3s/docs.yaml
  - ../k3s/kuboard.yaml
  - ../k3s/ingress.yaml
  - ../k3s/hpa.yaml
  # 外部数据库 Service（替代内部 StatefulSet）
  - service-external-pg.yaml
  - service-external-redis.yaml

patches:
  - path: configmap-patch.yaml
  - path: secret-patch.yaml
```

**Step 2: 创建外部 PG Service — 通过 Endpoints 指向宿主机 IP**

```yaml
# deploy/k3s-external-db/service-external-pg.yaml
# 保持 Service 名为 "postgres"，这样 K3S 内部 DNS 解析不变
apiVersion: v1
kind: Service
metadata:
  name: postgres
  namespace: new-api
spec:
  ports:
    - port: 5432
      targetPort: 5432
---
apiVersion: v1
kind: Endpoints
metadata:
  name: postgres
  namespace: new-api
subsets:
  - addresses:
      - ip: HOST_IP_PLACEHOLDER  # 替换为宿主机实际 IP
    ports:
      - port: 5432
```

**Step 3: 创建外部 Redis Service — 同理**

```yaml
# deploy/k3s-external-db/service-external-redis.yaml
apiVersion: v1
kind: Service
metadata:
  name: redis
  namespace: new-api
spec:
  ports:
    - port: 6379
      targetPort: 6379
---
apiVersion: v1
kind: Endpoints
metadata:
  name: redis
  namespace: new-api
subsets:
  - addresses:
      - ip: HOST_IP_PLACEHOLDER  # 替换为宿主机实际 IP
    ports:
      - port: 6379
```

**Step 4: 创建 configmap patch — REDIS_CONN_STRING 保持不变（因为 Service 名不变）**

```yaml
# deploy/k3s-external-db/configmap-patch.yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: new-api-config
  namespace: new-api
data:
  REDIS_CONN_STRING: "redis://redis:6379"
  TZ: "Asia/Shanghai"
  ERROR_LOG_ENABLED: "true"
  BATCH_UPDATE_ENABLED: "true"
```

**Step 5: 创建 secret patch — SQL_DSN 也保持不变（Service 名 postgres 不变）**

```yaml
# deploy/k3s-external-db/secret-patch.yaml
apiVersion: v1
kind: Secret
metadata:
  name: new-api-secret
  namespace: new-api
type: Opaque
data:
  postgres-password: MTIzNDU2
  postgres-user: cm9vdA==
  sql-dsn: cG9zdGdyZXNxbDovL3Jvb3Q6MTIzNDU2QHBvc3RncmVzOjU0MzIvbmV3LWFwaQ==
  jwt-secret: Y2hhbmdlLW1lLWluLXByb2R1Y3Rpb24=
```

> **说明:** 因为外部 Service 名保持 `postgres` 和 `redis`，K3S 内部 DNS 解析 `postgres:5432` 和 `redis:6379` 会自动路由到 Endpoints 指定的宿主机 IP。所以 configmap 和 secret 里的连接串不需要改，只需要把 Endpoints 的 IP 替换为实际宿主机 IP。

**Step 6: 验证 kustomize 渲染正确**

```bash
kubectl kustomize deploy/k3s-external-db/
```

Expected: 输出中不包含 postgres StatefulSet 和 redis StatefulSet，但包含 postgres/redis 的 Service + Endpoints。

**Step 7: 提交变更**

```bash
git add deploy/k3s-external-db/
git commit -m "feat(k3s): 添加外部数据库配置 — K3S 连接 Compose 的 PG/Redis"
```

---

## Task 3: 部署 K3S 应用层

**目的:** 在 K3S 中部署 new-api、panel、docs、kuboard，连接 Compose 的 PG/Redis。

**Files:**
- Modify: `deploy/k3s-external-db/service-external-pg.yaml` (替换 HOST_IP_PLACEHOLDER)
- Modify: `deploy/k3s-external-db/service-external-redis.yaml` (替换 HOST_IP_PLACEHOLDER)

**Step 1: 获取宿主机 IP**

```bash
# 获取宿主机的内网 IP（非 127.0.0.1）
ip -4 addr show | grep -oP '(?<=inet\s)\d+(\.\d+){3}' | grep -v 127.0.0.1 | head -1
```

记录输出的 IP，例如 `192.168.1.100`。

**Step 2: 替换 Endpoints 中的 HOST_IP_PLACEHOLDER**

```bash
# 替换为实际 IP（以 192.168.1.100 为例）
sed -i 's/HOST_IP_PLACEHOLDER/192.168.1.100/g' deploy/k3s-external-db/service-external-pg.yaml
sed -i 's/HOST_IP_PLACEHOLDER/192.168.1.100/g' deploy/k3s-external-db/service-external-redis.yaml
```

**Step 3: 确保镜像仓库 Secret 已配置（拉取私有镜像）**

```bash
# 如果 K3S 节点还没配置过镜像仓库认证
kubectl create secret docker-registry regcred \
  --docker-server=registry.cn-beijing.aliyuncs.com \
  --docker-username=<用户名> \
  --docker-password=<密码> \
  -n new-api 2>/dev/null || true

kubectl create secret docker-registry regcred \
  --docker-server=registry.cn-beijing.aliyuncs.com \
  --docker-username=<用户名> \
  --docker-password=<密码> \
  -n new-api-tools 2>/dev/null || true
```

**Step 4: 部署到 K3S**

```bash
kubectl apply -k deploy/k3s-external-db/
```

**Step 5: 等待所有 Pod 就绪**

```bash
kubectl -n new-api get pods -w
kubectl -n new-api-tools get pods -w
```

Expected: 所有 Pod 状态为 `Running`，READY 为 `1/1`。

**Step 6: 验证 new-api 能正常连接 PG/Redis**

```bash
# 通过 NodePort 或 port-forward 测试
kubectl -n new-api port-forward svc/new-api 13000:3000 &
curl -s http://localhost:13000/api/status | grep success
kill %1
```

Expected: 返回 `"success":true`

**Step 7: 验证 panel 和 docs**

```bash
kubectl -n new-api-tools port-forward svc/panel 19090:9090 &
curl -s http://localhost:19090/api/health
kill %1

kubectl -n new-api-tools port-forward svc/docs 18080:80 &
curl -s http://localhost:18080/ | head -5
kill %1
```

Expected: panel 返回健康状态，docs 返回 HTML 内容。

---

## Task 4: 配置 K3S NodePort 暴露 new-api

**目的:** 让 Nginx 能通过宿主机端口访问 K3S 的 new-api。

**Files:**
- Create: `deploy/k3s-external-db/service-nodeport-patch.yaml`
- Modify: `deploy/k3s-external-db/kustomization.yaml`

**Step 1: 创建 NodePort patch**

```yaml
# deploy/k3s-external-db/service-nodeport-patch.yaml
apiVersion: v1
kind: Service
metadata:
  name: new-api
  namespace: new-api
spec:
  type: NodePort
  ports:
    - port: 3000
      targetPort: 3000
      nodePort: 30000
```

**Step 2: 在 kustomization.yaml 中添加 patch**

在 `patches:` 下添加:

```yaml
  - path: service-nodeport-patch.yaml
```

**Step 3: 应用变更**

```bash
kubectl apply -k deploy/k3s-external-db/
```

**Step 4: 验证 NodePort 可访问**

```bash
curl -s http://localhost:30000/api/status | grep success
```

Expected: 返回 `"success":true`

**Step 5: 提交变更**

```bash
git add deploy/k3s-external-db/
git commit -m "feat(k3s): 添加 NodePort 暴露 new-api :30000"
```

---

## Task 5: Nginx upstream 灰度切换

**目的:** 通过 Nginx upstream 将流量从 Docker Compose 的 new-api 切换到 K3S 的 new-api，零停机。

**Files:**
- Modify: Nginx 配置文件（通常在 `/etc/nginx/conf.d/` 或 `/etc/nginx/sites-available/`）

**Step 1: 备份当前 Nginx 配置**

```bash
sudo cp /etc/nginx/conf.d/new-api.conf /etc/nginx/conf.d/new-api.conf.bak
```

**Step 2: 修改 Nginx 配置 — 添加 upstream，两个后端同时存在**

将原来的:

```nginx
location / {
    proxy_pass http://localhost:3000;
}
```

改为:

```nginx
upstream new-api {
    server 127.0.0.1:3000;   # Docker Compose (旧)
    server 127.0.0.1:30000;  # K3S NodePort   (新)
}

server {
    # ... 原有 server 配置 ...

    location / {
        proxy_pass http://new-api;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        # SSE 支持
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 300s;
    }
}
```

**Step 3: 测试 Nginx 配置语法**

```bash
sudo nginx -t
```

Expected: `syntax is ok`, `test is successful`

**Step 4: 第一次 reload — 两个后端轮询，验证 K3S 正常**

```bash
sudo nginx -s reload
```

此时流量会在两个后端之间轮询。观察几分钟，确认无报错。

```bash
# 检查 Nginx 错误日志
sudo tail -f /var/log/nginx/error.log
```

**Step 5: 修改 upstream 权重 — 旧→0，新→1**

```nginx
upstream new-api {
    server 127.0.0.1:3000 down;    # Docker Compose (停止接新请求)
    server 127.0.0.1:30000;        # K3S NodePort   (接管所有流量)
}
```

**Step 6: 第二次 reload — 新请求全部走 K3S，旧连接自然结束**

```bash
sudo nginx -s reload
```

> **关键:** reload 后旧 worker 进程会继续处理已有连接（包括 SSE 流），直到自然结束。新请求全部走 K3S。

**Step 7: 等待存量连接结束（3-5 分钟）**

```bash
# 观察旧 worker 进程是否还在
ps aux | grep "nginx: worker" | grep -v grep

# 或者检查 Docker Compose new-api 的活跃连接
docker exec new-api ss -tnp | grep :3000 | wc -l
```

当旧 new-api 的活跃连接数为 0 时，可以安全停止。

---

## Task 6: 停止 Docker Compose 的 new-api

**目的:** 旧的 new-api 容器已无流量，安全停止。

**Step 1: 确认无活跃连接**

```bash
docker exec new-api ss -tnp | grep :3000 | wc -l
```

Expected: `0`（或只有健康检查连接）

**Step 2: 停止 Docker Compose 的 new-api 容器**

```bash
docker compose stop new-api
```

**Step 3: 验证 K3S 的 new-api 正常服务**

```bash
curl -s https://你的域名/api/status | grep success
```

Expected: 返回 `"success":true`

**Step 4: 清理 Nginx upstream 中的旧后端**

```nginx
upstream new-api {
    server 127.0.0.1:30000;  # K3S NodePort (唯一后端)
}
```

```bash
sudo nginx -t && sudo nginx -s reload
```

---

## Task 7: 精简 Docker Compose — 仅保留数据层

**目的:** 移除 docker-compose.yml 中的 new-api 和 docs 服务，只保留 PG 和 Redis。

**Files:**
- Modify: `docker-compose.yml`

**Step 1: 修改 docker-compose.yml，移除 new-api 和 docs 服务**

最终 docker-compose.yml 应为:

```yaml
version: '3.4'

services:
  redis:
    image: redis:latest
    container_name: redis
    restart: always
    ports:
      - "6379:6379"
    volumes:
      - ./data/redis:/data
    networks:
      - new-api-network

  postgres:
    image: postgres:15
    container_name: postgres
    restart: always
    environment:
      POSTGRES_USER: root
      POSTGRES_PASSWORD: 123456
      POSTGRES_DB: new-api
    ports:
      - "5432:5432"
    volumes:
      - ./data/postgres:/var/lib/postgresql/data
    networks:
      - new-api-network

networks:
  new-api-network:
    driver: bridge
```

**Step 2: 移除旧的 new-api 和 docs 容器**

```bash
docker compose rm -f new-api docs
```

**Step 3: 验证 PG 和 Redis 仍正常运行**

```bash
docker compose ps
```

Expected: 只有 `redis` 和 `postgres` 两个容器在运行。

**Step 4: 验证 K3S 的 new-api 仍能正常连接**

```bash
curl -s https://你的域名/api/status | grep success
```

Expected: 返回 `"success":true`

**Step 5: 提交变更**

```bash
git add docker-compose.yml
git commit -m "refactor(compose): 精简为纯数据层 — 仅保留 PG 和 Redis"
```

---

## Task 8: 迁移后验证清单

**目的:** 全面验证迁移后系统正常。

**Step 1: 功能验证**

```bash
# API 状态
curl -s https://你的域名/api/status

# 创建一个测试对话（验证 SSE 流）
curl -N -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4","messages":[{"role":"user","content":"hi"}],"stream":true}' \
  https://你的域名/v1/chat/completions
```

**Step 2: 基础设施验证**

```bash
# K3S Pod 状态
kubectl -n new-api get pods
kubectl -n new-api-tools get pods

# PG 连接
kubectl -n new-api exec deploy/new-api -- wget -qO- http://localhost:3000/api/status

# Docker Compose 数据层
docker compose ps
```

**Step 3: 确认最终架构**

```
客户端 → Nginx → K3S new-api(:30000) → Compose PG(:5432) + Redis(:6379)
                  K3S panel(:30090)
                  K3S docs(:30080)
                  K3S kuboard
```

**Step 4: 记录回滚方案**

如果出现问题，回滚步骤:

```bash
# 1. 重启 Docker Compose 的 new-api
docker compose up -d new-api

# 2. Nginx 切回旧后端
# upstream 改回 server 127.0.0.1:3000;
sudo nginx -s reload

# 3. 停止 K3S 的 new-api（可选）
kubectl -n new-api scale deploy/new-api --replicas=0
```

---

## 操作时间线总结

```
[低峰期开始]
  │
  ├─ Task 1: 暴露 PG/Redis 端口 (docker compose up -d, ~5秒停顿)
  │
  ├─ Task 2: 创建 K3S 外部数据库配置 (纯文件操作, 0 停机)
  │
  ├─ Task 3: 部署 K3S 应用层 (kubectl apply, 0 停机)
  │
  ├─ Task 4: 配置 NodePort (kubectl apply, 0 停机)
  │
  ├─ Task 5: Nginx 灰度切换 (reload × 2, 0 停机)
  │     ├─ 5.4: 两后端轮询，观察几分钟
  │     ├─ 5.6: 旧→down，新→唯一
  │     └─ 5.7: 等待存量 SSE 结束 (~3-5 分钟)
  │
  ├─ Task 6: 停止旧 new-api (docker compose stop, 0 停机)
  │
  ├─ Task 7: 精简 docker-compose.yml (0 停机)
  │
  └─ Task 8: 全面验证
[完成]

总停机时间: ~5 秒 (仅 PG/Redis 端口暴露时的容器重建)
```
