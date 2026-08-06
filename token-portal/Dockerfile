# ============================================================
# Stage 1: 构建前端（React 19 + Ant Design + Vite）
# 产物落到 internal/feature/viewer/static/，供下一阶段 embed。
#
# 固定在构建机原生架构（BUILDPLATFORM）：前端产物是与架构无关的静态文件，
# 若跟随 TARGETPLATFORM，多架构构建会为每个平台各跑一遍 bun install +
# vite build，arm64 还要经 QEMU 模拟，耗时翻倍且易超时。
# ============================================================
FROM --platform=$BUILDPLATFORM oven/bun:1-alpine AS web

WORKDIR /web

# 先装依赖，利用 layer 缓存：源码改动不触发重新安装
COPY web/package.json web/bun.lock* ./
RUN bun install --frozen-lockfile 2>/dev/null || bun install

COPY web/ ./
RUN bun run build

# ============================================================
# Stage 2: 编译 Go 二进制
# Go 侧零第三方依赖（无 go.sum），静态资源经 embed 打进二进制。
#
# 同样跑在原生架构上，靠 GOARCH 交叉编译出目标平台二进制 —— CGO 已关闭，
# 纯 Go 交叉编译零成本，比在 QEMU 里跑 arm64 编译器快一个数量级。
# ============================================================
FROM --platform=$BUILDPLATFORM golang:alpine AS builder

# 由 buildx 自动注入，形如 amd64 / arm64
ARG TARGETARCH=amd64

ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=${TARGETARCH}

WORKDIR /build

COPY go.mod ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/

# 覆盖占位目录，换入真实前端产物
COPY --from=web /internal/feature/viewer/static/ ./internal/feature/viewer/static/

RUN go build -ldflags "-s -w" -o token-portal ./cmd/token-portal

# ============================================================
# Stage 3: 运行时镜像
# ============================================================
FROM alpine:latest

RUN apk --no-cache add ca-certificates tzdata

WORKDIR /app

COPY --from=builder /build/token-portal /app/token-portal

# 无状态：站点配置全部来自环境变量 TP_STATIONS，不落盘
ENV TZ=Asia/Shanghai \
    TP_PORT=3003

EXPOSE 3003

ENTRYPOINT ["/app/token-portal"]
