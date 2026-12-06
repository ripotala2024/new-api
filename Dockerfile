FROM oven/bun:1.4.4@sha256:1d22548f177f4ff38e0c15baa3c2c46c6c2060ba2d1bc573bb4720b407548f1d AS builder

WORKDIR /build/web
COPY web/package.json web/bun.lock ./
# 保留国内镜像源（CLAUDE.md 要求）：上游直连 registry.npmjs.org 在国内构建极易超时。
RUN echo '[install]' > bunfig.toml \
    && echo 'registry = "https://registry.npmmirror.com/"' >> bunfig.toml \
    && bun install --frozen-lockfile
COPY ./web ./
COPY ./VERSION /build/VERSION
ARG VERSION
RUN --mount=type=cache,target=/root/.bun/install/cache \
    version="${VERSION:-$(cat /build/VERSION)}" \
    && NODE_OPTIONS="--max-old-space-size=4096" \
    DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION="$version" bun run build

FROM golang:1.26.10-alpine@sha256:9ce231b28998b32e116927c61aa5c406183061d4f3f2d61b292c88e7f6bdf7ca AS builder2
# GOPROXY 用国内镜像（CLAUDE.md 要求）；GOWORK=off 来自上游，防止宿主 go.work 干扰构建。
ENV GO111MODULE=on CGO_ENABLED=0 GOWORK=off \
    GOPROXY=https://goproxy.cn,direct

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc

WORKDIR /build

ADD go.mod go.sum ./
# relaykit, tokenkit and pluginkit are local submodules referenced via replace;
# their go.mod files must be present for go mod download to resolve the main
# module graph.
ADD relaykit/go.mod ./relaykit/go.mod
ADD tokenkit/go.mod ./tokenkit/go.mod
ADD pluginkit/go.mod ./pluginkit/go.mod
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .
# 单前端：classic 已下线，只有 web/dist 一份产物。
COPY --from=builder /build/web/dist ./web/dist
ARG VERSION
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod download github.com/MoeForge/moejs \
    && profile_dir="$(go list -m -f '{{.Dir}}' github.com/MoeForge/moejs)" \
    && test -n "$profile_dir" && test -f "$profile_dir/default.pgo" \
    && version="${VERSION:-$(cat VERSION)}" \
    && go build -pgo="$profile_dir/default.pgo" -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$version'" -o new-api

FROM library/debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata wget \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates

COPY --from=builder2 /build/new-api /
COPY LICENSE NOTICE THIRD-PARTY-LICENSES.md /licenses/
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/new-api"]
