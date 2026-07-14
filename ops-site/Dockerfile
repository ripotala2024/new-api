# ============================================================
# Stage 1: 编译 Go 二进制 (golang:alpine + 中国镜像)
# 纯 Go 外壳：静态资源走 embed，无前端构建阶段。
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

# 先拷模块文件下载依赖，利用 layer 缓存
COPY go.mod go.sum ./
RUN go mod download

# 拷后端源码（static 经 //go:embed 打进二进制）
COPY cmd/ ./cmd/
COPY internal/ ./internal/

RUN go build -ldflags "-s -w -X 'main.version=${VERSION}'" -o ops-site ./cmd/ops-site

# ============================================================
# Stage 2: 运行时镜像 (debian:bookworm-slim)
# ============================================================
FROM debian:bookworm-slim

RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates && \
    rm -rf /var/lib/apt/lists/*

WORKDIR /app

# 二进制 + 号池入口展示配置（运营站点/令牌已迁入 SQLite，经 OPS_SECRET_KEY 加密，不进镜像）
COPY --from=builder /build/ops-site /app/ops-site
COPY portal.yaml /app/portal.yaml

# 本地 SQLite 分库目录
VOLUME ["/app/data"]

EXPOSE 3002

# 默认启动 serve；--env 缺省读进程环境变量，运营站点从 /app/data 下 SQLite 加载
ENTRYPOINT ["/app/ops-site"]
CMD ["serve"]
