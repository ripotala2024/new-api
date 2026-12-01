# ============================================================
# Stage 1: 构建 Web SPA
# Tailwind 产物会在 Go 编译前复制到 embed 静态目录。
# ============================================================
FROM node:24-alpine AS web-builder

WORKDIR /build/web

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web/ ./
# Tailwind 需要扫描 legacy Feature 页面中的工具类。
COPY internal/feature/ /build/internal/feature/
COPY internal/shell/server/ /build/internal/shell/server/
COPY internal/shell/auth/ /build/internal/shell/auth/
# 构建同时产出 SPA（dist/index.html + dist/assets）与旧页面样式层 dist/tailwind.css。
RUN npm run build

# ============================================================
# Stage 2: 编译 Go 二进制
# ============================================================
FROM golang:alpine AS builder

ARG TARGETARCH=amd64
ARG VERSION=dev

ENV GOPROXY=https://goproxy.cn,direct \
    GO111MODULE=on \
    CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=${TARGETARCH}

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

# 前端静态资源进入 Go embed 目录
COPY --from=web-builder /build/web/dist/index.html ./internal/shell/server/static/app/index.html
COPY --from=web-builder /build/web/dist/assets/ ./internal/shell/server/static/app/assets/
COPY --from=web-builder /build/web/dist/tailwind.css ./internal/shell/server/static/tailwind.css

RUN go build -ldflags "-s -w -X 'main.version=${VERSION}'" -o ops-site ./cmd/ops-site

# ============================================================
# Stage 3: 运行时镜像
# ============================================================
FROM debian:bookworm-slim

RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates wget && \
    rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY --from=builder /build/ops-site /app/ops-site

VOLUME ["/app/data"]

EXPOSE 3002

ENTRYPOINT ["/app/ops-site"]
CMD ["serve"]
