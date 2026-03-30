# Stage 1: 前端构建
FROM oven/bun:1 AS frontend
WORKDIR /build
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ .
RUN bun run build

# Stage 2: 后端构建
FROM golang:1.25-alpine AS backend
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /build/dist ./web/dist
RUN CGO_ENABLED=0 go build -o panel .

# Stage 3: 运行
FROM alpine:3.19
RUN sed -i 's|dl-cdn.alpinelinux.org|mirrors.tuna.tsinghua.edu.cn|g' /etc/apk/repositories \
    && apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=backend /build/panel .
COPY --from=frontend /build/dist ./web/dist

# 持久化目录（主数据库 + 监控 SQLite）
RUN mkdir -p /data
VOLUME /data

# 环境变量默认值
# NEWAPI_DB_DSN: 主数据库连接串（PostgreSQL/MySQL/SQLite）
# MONITOR_SQLITE_PATH: 监控模块 SQLite 路径
# MONITOR_POLL_INTERVAL: 监控轮询间隔
ENV MONITOR_SQLITE_PATH=/data/monitor.db \
    MONITOR_POLL_INTERVAL=30s

EXPOSE 9090
CMD ["./panel"]
