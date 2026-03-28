# Stage 1: 前端构建
FROM oven/bun:1 AS frontend
WORKDIR /build
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ .
RUN bun run build

# Stage 2: 后端构建
FROM golang:1.22-alpine AS backend
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /build/dist ./web/dist
RUN CGO_ENABLED=0 go build -o panel .

# Stage 3: 运行
FROM alpine:3.19
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=backend /build/panel .
COPY --from=frontend /build/dist ./web/dist
EXPOSE 9090
CMD ["./panel"]
