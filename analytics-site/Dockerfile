# Independent Go executable with embedded React + Tailwind Portal.
FROM node:24-alpine AS web-builder
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.25.1-bookworm AS build
# The build host may not reach proxy.golang.org reliably; keep this overrideable
# while using the accessible mainland mirror by default in this environment.
ARG GOPROXY=https://goproxy.cn,direct
ENV CGO_ENABLED=1 \
    GOPROXY=${GOPROXY} \
    GOSUMDB=sum.golang.org \
    GOTOOLCHAIN=local \
    GOFLAGS=-mod=readonly \
    GOMODCACHE=/go/pkg/mod \
    GOPATH=/go

# Keep compiler concurrency below the host's CPU budget during the build.
ENV GOMAXPROCS=2 \
    GOPROXYCONNECTTIMEOUT=30s \
    GOPROXYTIMEOUT=120s \
    GOPRIVATE= \
    GONOSUMDB=

# Build dependencies are downloaded before application sources to maximize layer reuse.
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web-builder /web/dist/ ./cmd/analytics-site/static/
RUN go test -mod=readonly ./...
# Declared after the tests so a new release version reuses the cached test layer.
# The CNB tag pipeline passes the image tag version; local builds report dev.
ARG VERSION=dev
RUN go build -mod=readonly -trimpath -ldflags "-X 'main.version=${VERSION}'" -o /analytics-site ./cmd/analytics-site
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata libstdc++6 && rm -rf /var/lib/apt/lists/*
COPY --from=build /analytics-site /usr/local/bin/analytics-site
RUN mkdir -p /data && chown 65532:65532 /data
# Runtime derives conservative defaults from the actual cgroup; explicit
# deployment GOMAXPROCS/GOMEMLIMIT still take precedence.
VOLUME ["/data"]
EXPOSE 3004
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/analytics-site"]
CMD ["serve"]
