# ============================================================
# Stage 1: 构建前端（React 19 + Ant Design + Vite）
# 产物落到 internal/feature/viewer/static/，供下一阶段 embed。
# ============================================================
FROM oven/bun:1-alpine AS web

WORKDIR /web

# 先装依赖，利用 layer 缓存：源码改动不触发重新安装
COPY web/package.json web/bun.lock* ./
RUN bun install --frozen-lockfile 2>/dev/null || bun install

COPY web/ ./
RUN bun run build

# ============================================================
# Stage 2: 编译 Go 二进制
# Go 侧零第三方依赖（无 go.sum），静态资源经 embed 打进二进制。
# ============================================================
FROM golang:alpine AS builder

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

RUN go build -ldflags "-s -w" -o token-viewer ./cmd/token-viewer

# ============================================================
# Stage 3: 运行时镜像
# ============================================================
FROM alpine:latest

RUN apk --no-cache add ca-certificates tzdata

WORKDIR /app

COPY --from=builder /build/token-viewer /app/token-viewer

# 无状态：站点配置全部来自环境变量 TV_STATIONS，不落盘
ENV TZ=Asia/Shanghai \
    TV_PORT=3003

EXPOSE 3003

ENTRYPOINT ["/app/token-viewer"]
