# ============================================================
# Stage 1: 构建前端（React 19 + Ant Design 5 + Vite 6）
# 产物落到 internal/web/dist/，供下一阶段 embed。
#
# 固定在构建机原生架构（BUILDPLATFORM）：前端产物与架构无关，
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
# 前端产物经 go:embed 打进二进制，运行时单进程单端口。
#
# 跑在原生架构上靠 GOARCH 交叉编译：CGO 已关闭（sqlite 用纯 Go 实现），
# 交叉编译零成本，比在 QEMU 里跑 arm64 编译器快一个数量级。
# ============================================================
FROM --platform=$BUILDPLATFORM golang:alpine AS builder

ARG TARGETARCH=amd64
ARG GOPROXY

ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=${TARGETARCH}

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

# 换入真实前端产物，覆盖 .gitkeep 占位目录
COPY --from=web /internal/web/dist/ ./internal/web/dist/

RUN go build -ldflags "-s -w" -o cctest-probe ./cmd/cctest-probe

# 可独立运行的容器测试阶段：docker build --target test .
FROM builder AS test
RUN go test ./...

# ============================================================
# Stage 3: 运行时镜像
# ============================================================
FROM alpine:latest

RUN apk --no-cache add ca-certificates tzdata

WORKDIR /app

COPY --from=builder /build/cctest-probe /app/cctest-probe
# probe.yaml 随镜像走，但可用挂载覆盖。密钥一律走环境变量，不进镜像。
COPY probe.yaml /app/probe.yaml

ENV TZ=Asia/Shanghai \
    CCP_PORT=3100 \
    CCP_CONFIG=/app/probe.yaml \
    CCP_DB_PATH=/app/data/probe.db

# SQLite 文件所在目录。必须挂卷，否则容器重建丢掉全部检测历史——
# 而历史趋势正是这个服务的核心价值。
VOLUME ["/app/data"]

EXPOSE 3100

ENTRYPOINT ["/app/cctest-probe"]
