FROM library/golang:alpine AS builder

ENV GO111MODULE=on CGO_ENABLED=0 \
    GOPROXY=https://goproxy.cn,direct

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}

WORKDIR /build

# 复制整个项目（因为依赖 common/trace.go）
ADD go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

# 编译 trace-uploader
RUN --mount=type=cache,target=/root/.cache/go-build \
    cd cmd/trace-uploader && \
    go build -ldflags "-s -w" -o trace-uploader .

FROM library/alpine:latest

RUN apk --no-cache add ca-certificates tzdata && \
    update-ca-certificates

COPY --from=builder /build/cmd/trace-uploader/trace-uploader /app/trace-uploader

WORKDIR /data
ENTRYPOINT ["/app/trace-uploader"]
