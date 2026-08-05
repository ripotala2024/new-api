FROM golang:1.22-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o token-viewer ./cmd/token-viewer

FROM alpine:latest
RUN apk --no-cache add ca-certificates tzdata
WORKDIR /app

COPY --from=builder /build/token-viewer .

ENV TZ=Asia/Shanghai \
    OPS_SITE_PORT=3003

EXPOSE 3003

CMD ["./token-viewer"]
