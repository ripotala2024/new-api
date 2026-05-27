# syntax=docker/dockerfile:1.6
# benchmark — Token 压测小应用
# 多阶段构建：alpine 编译纯静态 Go 二进制，alpine 运行（带 wget 健康检查 + 可 exec 进去调试）

############ build ############
FROM golang:1.22-alpine AS builder

# 国内构建友好（你的项目偏好阿里 / 七牛 镜像；这里用通用代理）
ENV GOPROXY=https://goproxy.cn,direct \
    CGO_ENABLED=0 \
    GO111MODULE=on

WORKDIR /src

# 利用层缓存：先放 go.mod / go.sum，然后再放源码
COPY go.mod go.sum ./
RUN go mod download

# 把 benchmark 子模块整体拷进来（前端 ui/* 通过 //go:embed 进二进制）
COPY benchmark/ ./benchmark/

# -trimpath 让产物可复现；-s -w 去符号表减小体积
RUN go build -trimpath -ldflags="-s -w" \
        -o /out/benchmark \
        ./benchmark/cmd/benchmark

############ runtime ############
FROM alpine:3.20

# tzdata 让日志时间是 Asia/Shanghai；wget 用于 HEALTHCHECK；ca-certificates 走 HTTPS 上游
RUN apk add --no-cache ca-certificates tzdata wget \
    && addgroup -S bench && adduser -S -G bench bench

ENV TZ=Asia/Shanghai \
    BENCHMARK_API_KEY=""

WORKDIR /app

# 二进制
COPY --from=builder /out/benchmark /app/benchmark

# 运行时静态资产（都是镜像内只读基线，可被 volume 覆盖）
COPY benchmark/prompts/ /app/prompts/
COPY benchmark/corpus/  /app/corpus/
COPY benchmark/config.docker.yaml /app/config.yaml

# 可写的 SQLite 数据目录
RUN mkdir -p /app/data && chown -R bench:bench /app

USER bench

EXPOSE 8765

# 健康检查打 /api/health（容器内不依赖外部服务）
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD wget -q -O- http://127.0.0.1:8765/api/health | grep -q '"ok":true' || exit 1

# 用 ENTRYPOINT + CMD 区分二进制与默认参数，便于 docker compose run 时覆盖
ENTRYPOINT ["/app/benchmark"]
CMD ["run", \
     "--config",  "/app/config.yaml", \
     "--prompts", "/app/prompts", \
     "--corpus",  "/app/corpus/chunks.txt"]
