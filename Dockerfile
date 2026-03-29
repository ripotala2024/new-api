FROM docker.m.daocloud.io/oven/bun:latest AS builder

WORKDIR /build
COPY web/package.json web/bun.lock* ./
RUN echo '[install]' > bunfig.toml \
    && echo 'registry = "https://registry.npmmirror.com/"' >> bunfig.toml \
    && bun install
COPY ./web .
COPY ./VERSION .
RUN --mount=type=cache,target=/root/.bun/install/cache \
    NODE_OPTIONS="--max-old-space-size=4096" \
    DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat VERSION) bun run build

FROM docker.m.daocloud.io/library/golang:alpine AS builder2
ENV GO111MODULE=on CGO_ENABLED=0 \
    GOPROXY=https://goproxy.cn,direct

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc

WORKDIR /build

ADD go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .
COPY --from=builder /build/dist ./web/dist
RUN --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$(cat VERSION)'" -o new-api

FROM docker.m.daocloud.io/library/debian:bookworm-slim

RUN sed -i 's|deb.debian.org|mirrors.tuna.tsinghua.edu.cn|g' /etc/apt/sources.list.d/debian.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libasan8 wget \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates

COPY --from=builder2 /build/new-api /
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/new-api"]
