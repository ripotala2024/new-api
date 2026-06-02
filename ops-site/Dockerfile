# ============================================================
# Stage 1: 编译前端 (oven/bun)
# ============================================================
FROM oven/bun:latest AS frontend-builder

WORKDIR /build

# 拷贝前端源码
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile

COPY web/ ./
RUN bun run build

# ============================================================
# Stage 2: 编译 Go 二进制 (golang:alpine + 中国镜像)
# ============================================================
FROM golang:alpine AS backend-builder

# 配置中国镜像加速
ENV GOPROXY=https://goproxy.cn,direct \
    GO111MODULE=on \
    CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=amd64

WORKDIR /build

# 拷贝 Go 模块文件并下载依赖
COPY go.mod go.sum ./
RUN go mod download

# 拷贝后端源码
COPY cmd/ ./cmd/
COPY internal/ ./internal/

# 从前端构建阶段拷贝打包产物
COPY --from=frontend-builder /build/dist ./internal/server/web_dist

# 编译二进制（精简体积）
RUN go build -ldflags "-s -w" -o ops-site ./cmd/ops-site

# ============================================================
# Stage 3: 运行时镜像 (debian:bookworm-slim)
# ============================================================
FROM debian:bookworm-slim

# 安装 CA 证书（支持 HTTPS）
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates && \
    rm -rf /var/lib/apt/lists/*

WORKDIR /app

# 拷贝编译好的二进制
COPY --from=backend-builder /build/ops-site /ops-site

# 暴露端口
EXPOSE 3001

# 启动入口
ENTRYPOINT ["/ops-site"]
