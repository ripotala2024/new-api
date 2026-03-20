# Docker 本地构建中国加速设计

> 日期: 2026-03-20
> 状态: 已批准

## 目标

改造 Dockerfile 和 manage.sh，实现本地 Docker 镜像快速构建：
- 硬编码中国加速源，覆盖基础镜像拉取、npm/go/apt 四个环节
- 利用 BuildKit cache mount 加速二次构建
- 构建产物为 `new-api:local`，`docker compose up -d` 即可生效

## 改动范围

### 1. Dockerfile 改造

**基础镜像加速** — FROM 地址加 `docker.m.daocloud.io` 前缀：
- `docker.m.daocloud.io/oven/bun:latest`
- `docker.m.daocloud.io/library/golang:alpine`
- `docker.m.daocloud.io/library/debian:bookworm-slim`

**包管理加速：**
- bun: `bun config set registry https://registry.npmmirror.com/`
- go: `ENV GOPROXY=https://goproxy.cn,direct`
- apt: `sed` 替换 `deb.debian.org` → `mirrors.tuna.tsinghua.edu.cn`

**BuildKit 缓存挂载（3 处）：**
- `--mount=type=cache,target=/root/.bun/install/cache` — bun 依赖缓存
- `--mount=type=cache,target=/go/pkg/mod` — go module 缓存
- `--mount=type=cache,target=/root/.cache/go-build` — go 编译缓存

**清理：**
- 移除 `HTTP_PROXY`/`HTTPS_PROXY` 相关 ARG/ENV（硬编码加速源后不再需要）

### 2. manage.sh 增强

替换 `build_docker_image()` 函数：
- 强制 `DOCKER_BUILDKIT=1`
- 使用 `docker buildx build --load`
- 固定标签 `new-api:local`
- 去掉 version tag（本地开发不需要）

### 3. docker-compose.yml 调整

- 移除 `build:` 段，避免 `docker compose up` 意外触发构建
- `image: new-api:local` 保持不变

## 工作流

```bash
./manage.sh build docker   # 构建 new-api:local（带缓存加速）
docker compose up -d       # 用新镜像重启服务
```

## 加速源汇总

| 环节 | 加速源 |
|------|--------|
| Docker 基础镜像 | docker.m.daocloud.io |
| npm (bun) | registry.npmmirror.com |
| Go modules | goproxy.cn |
| Debian apt | mirrors.tuna.tsinghua.edu.cn |
