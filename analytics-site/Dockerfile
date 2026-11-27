# Offline P1B executable only. No web/API or production startup.
FROM golang:1.25.1-bookworm AS build
ENV CGO_ENABLED=1
WORKDIR /src
COPY go.mod ./
# P1 dependency lock must be generated and reviewed in network-enabled CI.
COPY cmd/ cmd/
COPY internal/ internal/
RUN go mod tidy && go test ./... && go build -trimpath -o /analytics-site ./cmd/analytics-site
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata libstdc++6 && rm -rf /var/lib/apt/lists/*
COPY --from=build /analytics-site /usr/local/bin/analytics-site
ENV GOMAXPROCS=1 GOMEMLIMIT=160MiB
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/analytics-site"]
CMD ["check"]
