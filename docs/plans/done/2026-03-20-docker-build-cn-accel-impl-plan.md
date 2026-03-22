# Docker 本地构建中国加速 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 改造 Dockerfile 硬编码中国加速源 + BuildKit cache mount，增强 manage.sh 构建命令，实现本地快速构建 `new-api:local` 镜像。

**Architecture:** 三阶段 Dockerfile（bun→golang→debian）保持不变，每阶段注入对应的中国镜像源，并添加 BuildKit cache mount。manage.sh 的 `build_docker_image()` 改用 `docker buildx build --load`。docker-compose.yml 移除 `build:` 段。

**Tech Stack:** Docker BuildKit, docker buildx, bun, Go, Debian apt

---

### Task 1: 改造 Dockerfile — 前端构建阶段

**Files:**
- Modify: `Dockerfile:1-12`

**Step 1: 替换前端构建阶段**

将 Dockerfile 第 1-12 行替换为：

```dockerfile
FROM docker.m.daocloud.io/oven/bun:latest AS builder

WORKDIR /build
COPY web/package.json web/bun.lock* ./
RUN bun config set registry https://registry.npmmirror.com/ \
    && bun install
COPY ./web .
COPY ./VERSION .
RUN --mount=type=cache,target=/root/.bun/install/cache \
    DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat VERSION) bun run build
```

变更点：
- FROM 改为 `docker.m.daocloud.io/oven/bun:latest`
- 移除 `HTTP_PROXY`/`HTTPS_PROXY` ARG/ENV
- 添加 `bun config set registry` 使用 npmmirror
- 额外 COPY `bun.lock*`（如存在则利用锁文件）
- bun run build 添加 `--mount=type=cache`

**Step 2: 验证语法**

Run: `docker buildx build --check -f Dockerfile .` 或目视检查 Dockerfile 语法无误。

**Step 3: Commit**

```bash
git add Dockerfile
git commit -m "build(docker): 前端阶段添加中国加速源和 BuildKit 缓存"
```

---

### Task 2: 改造 Dockerfile — 后端构建阶段

**Files:**
- Modify: `Dockerfile:14-33`

**Step 1: 替换后端构建阶段**

将原第 14-33 行替换为：

```dockerfile
FROM docker.m.daocloud.io/library/golang:alpine AS builder2
ENV GO111MODULE=on CGO_ENABLED=0 \
    GOPROXY=https://goproxy.cn,direct

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc

WORKDIR /build

ADD go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .
COPY --from=builder /build/dist ./web/dist
RUN --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$(cat VERSION)'" -o new-api
```

变更点：
- FROM 改为 `docker.m.daocloud.io/library/golang:alpine`
- 移除 `HTTP_PROXY`/`HTTPS_PROXY` ARG/ENV
- 添加 `GOPROXY=https://goproxy.cn,direct`
- `go mod download` 添加 `--mount=type=cache,target=/go/pkg/mod`
- `go build` 添加 `--mount=type=cache,target=/root/.cache/go-build`

**Step 2: Commit**

```bash
git add Dockerfile
git commit -m "build(docker): 后端阶段添加 GOPROXY 加速和 BuildKit 缓存"
```

---

### Task 3: 改造 Dockerfile — 运行时阶段

**Files:**
- Modify: `Dockerfile:35-45`

**Step 1: 替换运行时阶段**

将原第 35-45 行替换为：

```dockerfile
FROM docker.m.daocloud.io/library/debian:bookworm-slim

RUN sed -i 's|deb.debian.org|mirrors.tuna.tsinghua.edu.cn|g' /etc/apt/sources.list.d/debian.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libasan8 wget \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates

COPY --from=builder2 /build/new-api /
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/new-api"]
```

变更点：
- FROM 改为 `docker.m.daocloud.io/library/debian:bookworm-slim`
- apt 源替换为清华镜像（注意 bookworm-slim 用 `/etc/apt/sources.list.d/debian.sources` 而非 `/etc/apt/sources.list`）

**Step 2: Commit**

```bash
git add Dockerfile
git commit -m "build(docker): 运行时阶段添加清华 apt 镜像源"
```

---

### Task 4: 增强 manage.sh — build_docker_image()

**Files:**
- Modify: `manage.sh:494-505`

**Step 1: 替换 build_docker_image 函数**

将 manage.sh 第 494-505 行的 `build_docker_image()` 替换为：

```bash
build_docker_image() {
    if ! check_cmd docker; then
        print_error "docker 未安装"
        return 1
    fi
    local version
    version=$(get_version)
    local image_tag="${APP_NAME}:local"
    print_step "构建 Docker 镜像: ${image_tag} (v${version})..."
    DOCKER_BUILDKIT=1 docker buildx build \
        --load \
        -t "$image_tag" \
        .
    ok "Docker 镜像构建完成: ${image_tag}"
    print_info "运行 'docker compose up -d' 即可生效"
}
```

变更点：
- 固定标签为 `${APP_NAME}:local`（即 `new-api:local`），与 docker-compose.yml 一致
- 去掉 version tag 和 latest tag（本地开发不需要）
- 强制 `DOCKER_BUILDKIT=1` 以支持 cache mount
- 使用 `docker buildx build --load`
- 构建完成后提示 `docker compose up -d`

**Step 2: Commit**

```bash
git add manage.sh
git commit -m "build(manage): 增强 build_docker_image 使用 buildx 和固定 local 标签"
```

---

### Task 5: 调整 docker-compose.yml — 移除 build 段

**Files:**
- Modify: `docker-compose.yml:18-22`

**Step 1: 移除 build 配置**

将 docker-compose.yml 中 new-api 服务的：

```yaml
  new-api:
    build:
      context: .
      dockerfile: Dockerfile
    image: new-api:local
```

替换为：

```yaml
  new-api:
    image: new-api:local
```

这样 `docker compose up -d` 不会意外触发构建，只使用已构建好的本地镜像。

**Step 2: 更新文件头注释**

将 Quick Start 注释更新为：

```yaml
# Quick Start:
#   1. ./manage.sh build docker  (构建本地镜像)
#   2. docker-compose up -d
#   3. Access at http://localhost:3000
```

**Step 3: Commit**

```bash
git add docker-compose.yml
git commit -m "build(compose): 移除 build 段，使用预构建的 local 镜像"
```

---

### Task 6: 端到端验证

**Step 1: 构建镜像**

```bash
./manage.sh build docker
```

预期：镜像构建成功，输出 `[OK] Docker 镜像构建完成: new-api:local`

**Step 2: 验证镜像存在**

```bash
docker images new-api:local
```

预期：显示 `new-api` 镜像，tag 为 `local`

**Step 3: 启动服务**

```bash
docker compose up -d
```

预期：所有服务正常启动

**Step 4: 健康检查**

```bash
curl -s http://localhost:3000/api/status | grep success
```

预期：返回包含 `"success":true` 的 JSON

**Step 5: 二次构建验证缓存**

```bash
./manage.sh build docker
```

预期：二次构建明显快于首次（bun install / go mod download 命中缓存）

**Step 6: 最终 Commit**

如果前面的 task 是分步 commit 的，这里做一个 squash 或直接确认所有 commit 已就绪。
