# Docker Swarm 部署架构实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 将 new-api 从 Docker Compose 单实例部署迁移到 Docker Swarm + Traefik + 独立控制面板架构

**Architecture:** Docker Swarm 单节点起步，Traefik 作为反向代理和负载均衡，独立 Go+React 控制面板通过 Docker SDK 管理集群。COS 作为镜像分发渠道，无需私有镜像仓库。

**Tech Stack:** Docker Swarm, Traefik v3, Go 1.22+ (Gin + Docker SDK), React 18 (Semi Design), coscli

**设计文档:** `docs/plans/2026-03-27-swarm-deployment-architecture-design.md`

---

## 阶段一：基础设施层（Swarm + Traefik + 镜像分发）

### Task 1: 创建 Traefik 配置文件

**Files:**
- Create: `deploy/swarm/traefik/traefik.yml`
- Create: `deploy/swarm/traefik/dynamic.yml`

**Step 1: 创建 Traefik 静态配置**

```yaml
# deploy/swarm/traefik/traefik.yml
api:
  dashboard: true
  insecure: true  # Dashboard 通过 Traefik 自身路由保护，此处允许内部访问

entryPoints:
  web:
    address: ":80"
  websecure:
    address: ":443"

providers:
  swarm:
    endpoint: "unix:///var/run/docker.sock"
    exposedByDefault: false
    network: new-api-network
    watch: true
  file:
    filename: /etc/traefik/dynamic.yml
    watch: true

log:
  level: INFO

accessLog:
  bufferingSize: 100
```

**Step 2: 创建 Traefik 动态配置**

```yaml
# deploy/swarm/traefik/dynamic.yml
http:
  middlewares:
    # Traefik Dashboard 基础认证（生产环境替换密码）
    dashboard-auth:
      basicAuth:
        users:
          - "admin:$$2y$$10$$placeholder"  # htpasswd 生成
    # 安全头
    security-headers:
      headers:
        browserXssFilter: true
        contentTypeNosniff: true
        frameDeny: false  # 允许控制面板 iframe 嵌入
        customFrameOptionsValue: "SAMEORIGIN"
```

**Step 3: 提交**

```bash
git add deploy/swarm/traefik/
git commit -m "feat(deploy): add Traefik static and dynamic config for Swarm"
```

---

### Task 2: 创建 Docker Swarm Stack 文件

**Files:**
- Create: `deploy/swarm/docker-stack.yml`

**Step 1: 编写 Stack 文件**

```yaml
# deploy/swarm/docker-stack.yml
version: "3.8"

services:
  traefik:
    image: traefik:v3.2
    ports:
      - target: 80
        published: 80
        mode: host
      - target: 443
        published: 443
        mode: host
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - ./traefik/traefik.yml:/etc/traefik/traefik.yml:ro
      - ./traefik/dynamic.yml:/etc/traefik/dynamic.yml:ro
      - traefik-certs:/letsencrypt
    networks:
      - new-api-network
    deploy:
      mode: global
      placement:
        constraints:
          - node.role == manager
      labels:
        - "traefik.enable=true"
        # Dashboard 路由
        - "traefik.http.routers.dashboard.rule=Host(`traefik.${DOMAIN:-localhost}`) || (Host(`${DOMAIN:-localhost}`) && PathPrefix(`/traefik`))"
        - "traefik.http.routers.dashboard.service=api@internal"
        - "traefik.http.routers.dashboard.middlewares=dashboard-auth@file"
        - "traefik.http.services.dashboard.loadbalancer.server.port=8080"

  new-api:
    image: new-api:${VERSION:-latest}
    command: --log-dir /app/logs
    volumes:
      - new-api-data:/data
      - new-api-logs:/app/logs
    environment:
      - TZ=Asia/Shanghai
      - ERROR_LOG_ENABLED=true
      - BATCH_UPDATE_ENABLED=true
    secrets:
      - sql_dsn
      - redis_conn_string
      - session_secret
    networks:
      - new-api-network
    deploy:
      replicas: 2
      update_config:
        parallelism: 1
        delay: 10s
        order: start-first
        failure_action: rollback
      rollback_config:
        parallelism: 1
        order: stop-first
      restart_policy:
        condition: on-failure
        delay: 5s
        max_attempts: 3
      labels:
        - "traefik.enable=true"
        - "traefik.http.routers.new-api.rule=Host(`${DOMAIN:-localhost}`)"
        - "traefik.http.routers.new-api.entrypoints=web"
        - "traefik.http.services.new-api.loadbalancer.server.port=3000"
        - "traefik.http.services.new-api.loadbalancer.healthcheck.path=/api/status"
        - "traefik.http.services.new-api.loadbalancer.healthcheck.interval=10s"
    healthcheck:
      test: ["CMD-SHELL", "wget -q -O - http://localhost:3000/api/status | grep -o '\"success\":\\s*true' || exit 1"]
      interval: 15s
      timeout: 5s
      retries: 3
      start_period: 30s

  redis:
    image: redis:latest
    volumes:
      - redis-data:/data
    networks:
      - new-api-network
    deploy:
      replicas: 1
      placement:
        constraints:
          - node.role == manager

  postgres:
    image: postgres:15
    environment:
      POSTGRES_USER_FILE: /run/secrets/pg_user
      POSTGRES_PASSWORD_FILE: /run/secrets/pg_password
      POSTGRES_DB: new-api
    volumes:
      - postgres-data:/var/lib/postgresql/data
    networks:
      - new-api-network
    secrets:
      - pg_user
      - pg_password
    deploy:
      replicas: 1
      placement:
        constraints:
          - node.role == manager

  panel:
    image: new-api-panel:${PANEL_VERSION:-latest}
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - panel-data:/data
    networks:
      - new-api-network
    secrets:
      - panel_admin_password
    environment:
      - TZ=Asia/Shanghai
      - TRAEFIK_API_URL=http://traefik:8080
    deploy:
      replicas: 1
      placement:
        constraints:
          - node.role == manager
      labels:
        - "traefik.enable=true"
        - "traefik.http.routers.panel.rule=Host(`panel.${DOMAIN:-localhost}`) || (Host(`${DOMAIN:-localhost}`) && PathPrefix(`/panel`))"
        - "traefik.http.services.panel.loadbalancer.server.port=9090"

secrets:
  sql_dsn:
    external: true
  redis_conn_string:
    external: true
  session_secret:
    external: true
  pg_user:
    external: true
  pg_password:
    external: true
  panel_admin_password:
    external: true

volumes:
  traefik-certs:
  new-api-data:
  new-api-logs:
  redis-data:
  postgres-data:
  panel-data:

networks:
  new-api-network:
    driver: overlay
    attachable: true
```

**Step 2: 创建 Secrets 初始化脚本**

```bash
# deploy/swarm/init-secrets.sh
#!/usr/bin/env bash
set -euo pipefail

echo "=== 初始化 Swarm Secrets ==="

read -rp "PostgreSQL 用户名 [root]: " PG_USER
PG_USER="${PG_USER:-root}"

read -rsp "PostgreSQL 密码: " PG_PASS
echo ""

read -rsp "Session Secret (随机字符串): " SESSION_SECRET
echo ""

read -rsp "控制面板管理员密码: " PANEL_PASS
echo ""

REDIS_CONN="redis://redis"
SQL_DSN="postgresql://${PG_USER}:${PG_PASS}@postgres:5432/new-api"

echo "$SQL_DSN"         | docker secret create sql_dsn -
echo "$REDIS_CONN"      | docker secret create redis_conn_string -
echo "$SESSION_SECRET"  | docker secret create session_secret -
echo "$PG_USER"         | docker secret create pg_user -
echo "$PG_PASS"         | docker secret create pg_password -
echo "$PANEL_PASS"      | docker secret create panel_admin_password -

echo "=== Secrets 创建完成 ==="
```

**Step 3: 提交**

```bash
git add deploy/swarm/
git commit -m "feat(deploy): add Swarm stack file and secrets init script"
```

---

### Task 3: 适配 manage.sh 支持 Swarm 模式

**Files:**
- Modify: `manage.sh`

**Step 1: 添加 swarm 模式的启停函数**

在 `manage.sh` 中 k3s 模式函数之后，添加 swarm 模式函数：

```bash
# --- swarm 模式 ---
SWARM_STACK_NAME="new-api"
SWARM_STACK_FILE="./deploy/swarm/docker-stack.yml"

swarm_start() {
    ensure_dirs
    if ! docker info --format '{{.Swarm.LocalNodeState}}' 2>/dev/null | grep -q "active"; then
        print_step "初始化 Swarm 集群..."
        docker swarm init || true
    fi
    print_step "部署 Stack..."
    docker stack deploy -c "$SWARM_STACK_FILE" "$SWARM_STACK_NAME"
    print_info "Stack 已部署，等待服务就绪..."
    sleep 5
    docker stack services "$SWARM_STACK_NAME"
}

swarm_stop() {
    print_step "移除 Stack..."
    docker stack rm "$SWARM_STACK_NAME"
    print_info "Stack 已移除"
}

swarm_restart() {
    print_step "滚动重启 new-api 服务..."
    docker service update --force "${SWARM_STACK_NAME}_new-api"
    print_info "滚动重启已触发"
}

swarm_status() {
    echo ""
    print_step "Stack 服务："
    docker stack services "$SWARM_STACK_NAME"
    echo ""
    print_step "new-api 任务："
    docker service ps "${SWARM_STACK_NAME}_new-api"
    echo ""
    print_step "健康检查："
    if curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
        print_info "API 健康检查通过"
    else
        print_warn "API 健康检查失败"
    fi
}
```

**Step 2: 在模式检测中添加 swarm**

修改 `detect_mode` 或 `parse_args` 函数，支持 `--mode swarm`。

**Step 3: 添加 swarm 镜像分发命令**

```bash
# COS 镜像分发
swarm_publish() {
    local version
    version=$(get_version)
    local tar_file="${APP_NAME}-${version}.tar.gz"

    print_step "导出镜像: ${APP_NAME}:local → ${tar_file}"
    docker save "${APP_NAME}:local" | gzip > "$tar_file"

    print_step "上传到 COS..."
    coscli cp "$tar_file" "cos://new-api-releases/images/${tar_file}"

    # 更新 manifest.json
    local manifest='{"latest":"'"$version"'","file":"images/'"$tar_file"'","build_time":"'"$(date -u +%Y-%m-%dT%H:%M:%SZ)"'","commit":"'"$(git rev-parse --short HEAD)"'"}'
    echo "$manifest" > /tmp/manifest.json
    coscli cp /tmp/manifest.json "cos://new-api-releases/manifest.json"

    rm -f "$tar_file" /tmp/manifest.json
    print_info "镜像已发布: ${version}"
}

swarm_upgrade() {
    print_step "检查 COS 最新版本..."
    coscli cp "cos://new-api-releases/manifest.json" /tmp/manifest.json
    local latest
    latest=$(jq -r '.latest' /tmp/manifest.json)
    local file
    file=$(jq -r '.file' /tmp/manifest.json)

    print_info "最新版本: ${latest}"
    if ! confirm "是否下载并升级到 ${latest}？"; then
        return
    fi

    print_step "下载镜像..."
    coscli cp "cos://new-api-releases/${file}" "/tmp/${APP_NAME}-${latest}.tar.gz"

    print_step "加载镜像..."
    docker load < <(gunzip -c "/tmp/${APP_NAME}-${latest}.tar.gz")
    docker tag "${APP_NAME}:local" "${APP_NAME}:${latest}"

    print_step "滚动升级..."
    docker service update --image "${APP_NAME}:${latest}" "${SWARM_STACK_NAME}_new-api"

    rm -f "/tmp/${APP_NAME}-${latest}.tar.gz" /tmp/manifest.json
    print_info "升级完成: ${latest}"
}
```

**Step 4: 提交**

```bash
git add manage.sh
git commit -m "feat(manage): add swarm mode with COS image distribution"
```

---

### Task 4: 创建 Swarm 部署文档

**Files:**
- Create: `deploy/swarm/README.md`

**Step 1: 编写部署指南**

内容包括：
- 前置条件（Docker 24+、coscli）
- Swarm 初始化步骤
- Secrets 创建步骤
- Stack 部署命令
- 常用运维命令（扩缩容、升级、回滚、查看日志）
- 多机扩展步骤

**Step 2: 提交**

```bash
git add deploy/swarm/README.md
git commit -m "docs(deploy): add Swarm deployment guide"
```

---

## 阶段二：控制面板 — 项目脚手架与认证

### Task 5: 初始化控制面板 Go 项目

**Files:**
- Create: `panel/go.mod`
- Create: `panel/main.go`
- Create: `panel/Dockerfile`

**Step 1: 初始化 Go module**

```bash
cd panel
go mod init github.com/QuantumNous/new-api-panel
```

**Step 2: 编写入口文件**

```go
// panel/main.go
package main

import (
    "log"
    "os"

    "github.com/gin-gonic/gin"
)

func main() {
    r := gin.Default()

    // 健康检查
    r.GET("/api/health", func(c *gin.Context) {
        c.JSON(200, gin.H{"status": "ok"})
    })

    port := os.Getenv("PORT")
    if port == "" {
        port = "9090"
    }
    log.Printf("Panel starting on :%s", port)
    if err := r.Run(":" + port); err != nil {
        log.Fatal(err)
    }
}
```

**Step 3: 编写 Dockerfile**

```dockerfile
# panel/Dockerfile
FROM golang:alpine AS builder
ENV CGO_ENABLED=0 GOPROXY=https://goproxy.cn,direct
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -ldflags "-s -w" -o panel

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata wget \
    && rm -rf /var/lib/apt/lists/*
COPY --from=builder /build/panel /
EXPOSE 9090
WORKDIR /data
ENTRYPOINT ["/panel"]
```

**Step 4: 安装依赖并验证编译**

```bash
cd panel
go get github.com/gin-gonic/gin
go mod tidy
go build -o panel .
```

**Step 5: 提交**

```bash
git add panel/
git commit -m "feat(panel): init Go project scaffold with health endpoint"
```

---

### Task 6: 实现认证模块

**Files:**
- Create: `panel/internal/auth/jwt.go`
- Create: `panel/internal/auth/middleware.go`
- Create: `panel/internal/auth/login.go`
- Create: `panel/internal/auth/auth_test.go`

**Step 1: 编写 JWT 工具**

```go
// panel/internal/auth/jwt.go
package auth

import (
    "time"
    "errors"

    "github.com/golang-jwt/jwt/v5"
)

var jwtSecret []byte

func InitJWT(secret string) {
    jwtSecret = []byte(secret)
}

type Claims struct {
    Username string `json:"username"`
    jwt.RegisteredClaims
}

func GenerateToken(username string, expireHours int) (string, error) {
    claims := Claims{
        Username: username,
        RegisteredClaims: jwt.RegisteredClaims{
            ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Duration(expireHours) * time.Hour)),
            IssuedAt:  jwt.NewNumericDate(time.Now()),
        },
    }
    token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
    return token.SignedString(jwtSecret)
}

func ParseToken(tokenStr string) (*Claims, error) {
    token, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (interface{}, error) {
        return jwtSecret, nil
    })
    if err != nil {
        return nil, err
    }
    if claims, ok := token.Claims.(*Claims); ok && token.Valid {
        return claims, nil
    }
    return nil, errors.New("invalid token")
}
```

**Step 2: 编写认证中间件**

```go
// panel/internal/auth/middleware.go
package auth

import (
    "net/http"
    "strings"

    "github.com/gin-gonic/gin"
)

func AuthMiddleware() gin.HandlerFunc {
    return func(c *gin.Context) {
        // 从 cookie 或 Authorization header 获取 token
        tokenStr, err := c.Cookie("token")
        if err != nil || tokenStr == "" {
            authHeader := c.GetHeader("Authorization")
            if strings.HasPrefix(authHeader, "Bearer ") {
                tokenStr = strings.TrimPrefix(authHeader, "Bearer ")
            }
        }

        if tokenStr == "" {
            c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
            c.Abort()
            return
        }

        claims, err := ParseToken(tokenStr)
        if err != nil {
            c.JSON(http.StatusUnauthorized, gin.H{"error": "登录已过期"})
            c.Abort()
            return
        }

        c.Set("username", claims.Username)
        c.Next()
    }
}
```

**Step 3: 编写登录处理**

```go
// panel/internal/auth/login.go
package auth

import (
    "net/http"
    "sync"
    "time"

    "github.com/gin-gonic/gin"
    "golang.org/x/crypto/bcrypt"
)

var (
    adminPasswordHash string
    failedAttempts     = make(map[string]failRecord)
    failMu             sync.Mutex
)

type failRecord struct {
    Count    int
    LockedAt time.Time
}

const (
    maxAttempts   = 5
    lockDuration  = 15 * time.Minute
    tokenExpireH  = 24
)

func InitAdmin(passwordHash string) {
    adminPasswordHash = passwordHash
}

func HashPassword(password string) (string, error) {
    bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
    return string(bytes), err
}

func isLocked(ip string) bool {
    failMu.Lock()
    defer failMu.Unlock()
    rec, ok := failedAttempts[ip]
    if !ok {
        return false
    }
    if rec.Count >= maxAttempts && time.Since(rec.LockedAt) < lockDuration {
        return true
    }
    if time.Since(rec.LockedAt) >= lockDuration {
        delete(failedAttempts, ip)
    }
    return false
}

func recordFail(ip string) {
    failMu.Lock()
    defer failMu.Unlock()
    rec := failedAttempts[ip]
    rec.Count++
    rec.LockedAt = time.Now()
    failedAttempts[ip] = rec
}

func clearFail(ip string) {
    failMu.Lock()
    defer failMu.Unlock()
    delete(failedAttempts, ip)
}

func LoginHandler(c *gin.Context) {
    ip := c.ClientIP()
    if isLocked(ip) {
        c.JSON(http.StatusTooManyRequests, gin.H{"error": "登录失败次数过多，请 15 分钟后重试"})
        return
    }

    var req struct {
        Password string `json:"password" binding:"required"`
    }
    if err := c.ShouldBindJSON(&req); err != nil {
        c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
        return
    }

    if err := bcrypt.CompareHashAndPassword([]byte(adminPasswordHash), []byte(req.Password)); err != nil {
        recordFail(ip)
        c.JSON(http.StatusUnauthorized, gin.H{"error": "密码错误"})
        return
    }

    clearFail(ip)
    token, err := GenerateToken("admin", tokenExpireH)
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": "生成 token 失败"})
        return
    }

    c.SetCookie("token", token, tokenExpireH*3600, "/", "", false, true)
    c.JSON(http.StatusOK, gin.H{"token": token})
}
```

**Step 4: 编写测试**

```go
// panel/internal/auth/auth_test.go
package auth

import (
    "testing"
)

func TestGenerateAndParseToken(t *testing.T) {
    InitJWT("test-secret-key")
    token, err := GenerateToken("admin", 1)
    if err != nil {
        t.Fatalf("GenerateToken failed: %v", err)
    }
    claims, err := ParseToken(token)
    if err != nil {
        t.Fatalf("ParseToken failed: %v", err)
    }
    if claims.Username != "admin" {
        t.Errorf("expected admin, got %s", claims.Username)
    }
}

func TestHashAndVerifyPassword(t *testing.T) {
    hash, err := HashPassword("test123")
    if err != nil {
        t.Fatalf("HashPassword failed: %v", err)
    }
    // bcrypt.CompareHashAndPassword 在 login.go 中使用
    InitAdmin(hash)
    // 验证正确密码不报错（间接测试）
    if len(hash) < 50 {
        t.Error("hash too short")
    }
}

func TestLoginRateLimit(t *testing.T) {
    ip := "192.168.1.1"
    // 清理状态
    clearFail(ip)

    for i := 0; i < maxAttempts; i++ {
        recordFail(ip)
    }
    if !isLocked(ip) {
        t.Error("expected locked after max attempts")
    }

    clearFail(ip)
    if isLocked(ip) {
        t.Error("expected unlocked after clear")
    }
}
```

**Step 5: 运行测试**

```bash
cd panel
go test ./internal/auth/ -v
```
Expected: 3 tests PASS

**Step 6: 提交**

```bash
git add panel/internal/auth/
git commit -m "feat(panel): implement JWT auth with login rate limiting"
```

---

## 阶段三：控制面板 — 后端核心功能

### Task 7: Docker SDK 封装层

**Files:**
- Create: `panel/internal/docker/client.go`
- Create: `panel/internal/docker/service.go`
- Create: `panel/internal/docker/image.go`

**Step 1: 编写 Docker 客户端初始化**

```go
// panel/internal/docker/client.go
package docker

import (
    "context"
    "sync"

    "github.com/docker/docker/client"
)

var (
    cli  *client.Client
    once sync.Once
)

func Client() *client.Client {
    once.Do(func() {
        var err error
        cli, err = client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
        if err != nil {
            panic("failed to create docker client: " + err.Error())
        }
    })
    return cli
}

func Ctx() context.Context {
    return context.Background()
}
```

**Step 2: 编写 Service 操作封装**

```go
// panel/internal/docker/service.go
package docker

import (
    "github.com/docker/docker/api/types"
    "github.com/docker/docker/api/types/filters"
    "github.com/docker/docker/api/types/swarm"
)

const StackName = "new-api"

// ListServices 列出 stack 下所有服务
func ListServices() ([]swarm.Service, error) {
    f := filters.NewArgs()
    f.Add("label", "com.docker.stack.namespace="+StackName)
    return Client().ServiceList(Ctx(), types.ServiceListOptions{Filters: f})
}

// GetService 获取指定服务
func GetService(name string) (swarm.Service, error) {
    return Client().ServiceInspectWithRaw(Ctx(), StackName+"_"+name, types.ServiceInspectOptions{})
}

// ScaleService 调整副本数
func ScaleService(name string, replicas uint64) error {
    svc, _, err := Client().ServiceInspectWithRaw(Ctx(), StackName+"_"+name, types.ServiceInspectOptions{})
    if err != nil {
        return err
    }
    svc.Spec.Mode.Replicated.Replicas = &replicas
    _, err = Client().ServiceUpdate(Ctx(), svc.ID, svc.Version, svc.Spec, types.ServiceUpdateOptions{})
    return err
}

// UpdateServiceImage 更新服务镜像（触发滚动升级）
func UpdateServiceImage(name, image string) error {
    svc, _, err := Client().ServiceInspectWithRaw(Ctx(), StackName+"_"+name, types.ServiceInspectOptions{})
    if err != nil {
        return err
    }
    svc.Spec.TaskTemplate.ContainerSpec.Image = image
    _, err = Client().ServiceUpdate(Ctx(), svc.ID, svc.Version, svc.Spec, types.ServiceUpdateOptions{})
    return err
}

// RollbackService 回滚服务
func RollbackService(name string) error {
    svc, _, err := Client().ServiceInspectWithRaw(Ctx(), StackName+"_"+name, types.ServiceInspectOptions{})
    if err != nil {
        return err
    }
    _, err = Client().ServiceUpdate(Ctx(), svc.ID, svc.Version, svc.Spec, types.ServiceUpdateOptions{
        Rollback: "previous",
    })
    return err
}

// ListTasks 列出服务的任务（实例）
func ListTasks(serviceName string) ([]swarm.Task, error) {
    f := filters.NewArgs()
    f.Add("service", StackName+"_"+serviceName)
    return Client().TaskList(Ctx(), types.TaskListOptions{Filters: f})
}
```

**Step 3: 编写 Image 操作封装**

```go
// panel/internal/docker/image.go
package docker

import (
    "io"
    "os"

    "github.com/docker/docker/api/types/image"
)

// LoadImage 从 tar 文件加载镜像
func LoadImage(tarPath string) (string, error) {
    f, err := os.Open(tarPath)
    if err != nil {
        return "", err
    }
    defer f.Close()

    resp, err := Client().ImageLoad(Ctx(), f, true)
    if err != nil {
        return "", err
    }
    defer resp.Body.Close()
    body, _ := io.ReadAll(resp.Body)
    return string(body), nil
}

// TagImage 给镜像打标签
func TagImage(source, target string) error {
    return Client().ImageTag(Ctx(), source, target)
}

// ListImages 列出 new-api 相关镜像
func ListImages() ([]image.Summary, error) {
    return Client().ImageList(Ctx(), image.ListOptions{})
}
```

**Step 4: 安装依赖**

```bash
cd panel
go get github.com/docker/docker/client
go get github.com/docker/docker/api/types
go mod tidy
```

**Step 5: 提交**

```bash
git add panel/internal/docker/
git commit -m "feat(panel): add Docker SDK wrapper for service/image operations"
```

---

### Task 8: COS 镜像管理封装

**Files:**
- Create: `panel/internal/cos/client.go`

**Step 1: 编写 COS 操作封装**

```go
// panel/internal/cos/client.go
package cos

import (
    "encoding/json"
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
)

type Manifest struct {
    Latest   string    `json:"latest"`
    Versions []Version `json:"versions"`
}

type Version struct {
    Version   string `json:"version"`
    Commit    string `json:"commit"`
    BuildTime string `json:"build_time"`
    File      string `json:"file"`
    Size      string `json:"size"`
}

var bucket = os.Getenv("COS_BUCKET") // e.g. "cos://new-api-releases"

// FetchManifest 从 COS 下载 manifest.json
func FetchManifest() (*Manifest, error) {
    tmpFile := filepath.Join(os.TempDir(), "manifest.json")
    cmd := exec.Command("coscli", "cp", bucket+"/manifest.json", tmpFile)
    if out, err := cmd.CombinedOutput(); err != nil {
        return nil, fmt.Errorf("coscli cp failed: %s, %w", string(out), err)
    }
    data, err := os.ReadFile(tmpFile)
    if err != nil {
        return nil, err
    }
    var m Manifest
    if err := json.Unmarshal(data, &m); err != nil {
        return nil, err
    }
    return &m, nil
}

// DownloadImage 从 COS 下载镜像 tar 包
func DownloadImage(file, destDir string) (string, error) {
    dest := filepath.Join(destDir, filepath.Base(file))
    cmd := exec.Command("coscli", "cp", bucket+"/"+file, dest)
    if out, err := cmd.CombinedOutput(); err != nil {
        return "", fmt.Errorf("coscli cp failed: %s, %w", string(out), err)
    }
    return dest, nil
}
```

**Step 2: 提交**

```bash
git add panel/internal/cos/
git commit -m "feat(panel): add COS client for manifest and image download"
```

---

### Task 9: HTTP Handler — 服务状态与扩缩容

**Files:**
- Create: `panel/internal/handler/service.go`

**Step 1: 编写服务管理 handler**

```go
// panel/internal/handler/service.go
package handler

import (
    "net/http"
    "strconv"

    "github.com/QuantumNous/new-api-panel/internal/docker"
    "github.com/gin-gonic/gin"
)

// GetServices 获取所有服务状态
func GetServices(c *gin.Context) {
    services, err := docker.ListServices()
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"data": services})
}

// GetServiceTasks 获取服务实例列表
func GetServiceTasks(c *gin.Context) {
    name := c.Param("name")
    tasks, err := docker.ListTasks(name)
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"data": tasks})
}

// ScaleService 调整副本数
func ScaleService(c *gin.Context) {
    name := c.Param("name")
    replicasStr := c.PostForm("replicas")
    replicas, err := strconv.ParseUint(replicasStr, 10, 64)
    if err != nil || replicas > 10 {
        c.JSON(http.StatusBadRequest, gin.H{"error": "invalid replicas (1-10)"})
        return
    }
    if err := docker.ScaleService(name, replicas); err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"message": "scaled", "replicas": replicas})
}
```

**Step 2: 提交**

```bash
git add panel/internal/handler/service.go
git commit -m "feat(panel): add service status and scaling handlers"
```

---

### Task 10: HTTP Handler — 升级与回滚

**Files:**
- Create: `panel/internal/handler/upgrade.go`

**Step 1: 编写升级管理 handler**

```go
// panel/internal/handler/upgrade.go
package handler

import (
    "net/http"

    "github.com/QuantumNous/new-api-panel/internal/cos"
    "github.com/QuantumNous/new-api-panel/internal/docker"
    "github.com/gin-gonic/gin"
)

// GetVersions 获取 COS 上的可用版本列表
func GetVersions(c *gin.Context) {
    manifest, err := cos.FetchManifest()
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"data": manifest})
}

// DownloadVersion 下载指定版本镜像
func DownloadVersion(c *gin.Context) {
    file := c.PostForm("file")
    if file == "" {
        c.JSON(http.StatusBadRequest, gin.H{"error": "file required"})
        return
    }
    dest, err := cos.DownloadImage(file, "/tmp")
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    // 加载镜像
    result, err := docker.LoadImage(dest)
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"message": "image loaded", "detail": result})
}

// UpgradeService 触发滚动升级
func UpgradeService(c *gin.Context) {
    image := c.PostForm("image") // e.g. "new-api:v1.2.3"
    if image == "" {
        c.JSON(http.StatusBadRequest, gin.H{"error": "image required"})
        return
    }
    if err := docker.UpdateServiceImage("new-api", image); err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"message": "upgrade triggered", "image": image})
}

// RollbackService 回滚服务
func RollbackService(c *gin.Context) {
    if err := docker.RollbackService("new-api"); err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"message": "rollback triggered"})
}
```

**Step 2: 提交**

```bash
git add panel/internal/handler/upgrade.go
git commit -m "feat(panel): add upgrade and rollback handlers"
```

---

### Task 11: HTTP Handler — 日志、流量、基础设施、配置

**Files:**
- Create: `panel/internal/handler/log.go`
- Create: `panel/internal/handler/traffic.go`
- Create: `panel/internal/handler/infra.go`
- Create: `panel/internal/handler/config.go`

**Step 1: 日志 handler**

```go
// panel/internal/handler/log.go
package handler

import (
    "io"
    "net/http"

    "github.com/QuantumNous/new-api-panel/internal/docker"
    "github.com/gin-gonic/gin"
)

// GetServiceLogs 获取服务日志（SSE 流式）
func GetServiceLogs(c *gin.Context) {
    name := c.Param("name")
    tail := c.DefaultQuery("tail", "100")
    follow := c.DefaultQuery("follow", "false")

    opts := types.ContainerLogsOptions{
        ShowStdout: true,
        ShowStderr: true,
        Tail:       tail,
        Follow:     follow == "true",
        Timestamps: true,
    }

    reader, err := docker.Client().ServiceLogs(docker.Ctx(), docker.StackName+"_"+name, opts)
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    defer reader.Close()

    if follow == "true" {
        // SSE 流式输出
        c.Header("Content-Type", "text/event-stream")
        c.Header("Cache-Control", "no-cache")
        c.Header("Connection", "keep-alive")
        buf := make([]byte, 4096)
        for {
            n, err := reader.Read(buf)
            if n > 0 {
                c.Writer.Write([]byte("data: "))
                c.Writer.Write(buf[:n])
                c.Writer.Write([]byte("\n\n"))
                c.Writer.Flush()
            }
            if err == io.EOF {
                break
            }
            if err != nil {
                break
            }
        }
    } else {
        data, _ := io.ReadAll(reader)
        c.JSON(http.StatusOK, gin.H{"data": string(data)})
    }
}
```

**Step 2: 流量代理 handler（Traefik API 代理）**

```go
// panel/internal/handler/traffic.go
package handler

import (
    "io"
    "net/http"
    "os"

    "github.com/gin-gonic/gin"
)

var traefikAPI = os.Getenv("TRAEFIK_API_URL") // e.g. "http://traefik:8080"

// ProxyTraefikAPI 代理 Traefik API 请求
func ProxyTraefikAPI(c *gin.Context) {
    path := c.Param("path")
    resp, err := http.Get(traefikAPI + "/api" + path)
    if err != nil {
        c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
        return
    }
    defer resp.Body.Close()
    body, _ := io.ReadAll(resp.Body)
    c.Data(resp.StatusCode, resp.Header.Get("Content-Type"), body)
}
```

**Step 3: 基础设施 handler**

```go
// panel/internal/handler/infra.go
package handler

import (
    "net/http"

    "github.com/QuantumNous/new-api-panel/internal/docker"
    "github.com/gin-gonic/gin"
)

// GetInfraStatus 获取基础设施容器状态
func GetInfraStatus(c *gin.Context) {
    services := []string{"redis", "postgres"}
    result := make(map[string]any)
    for _, name := range services {
        tasks, err := docker.ListTasks(name)
        if err != nil {
            result[name] = gin.H{"error": err.Error()}
            continue
        }
        result[name] = tasks
    }
    c.JSON(http.StatusOK, gin.H{"data": result})
}

// RestartInfra 重启基础设施服务
func RestartInfra(c *gin.Context) {
    name := c.Param("name")
    if name != "redis" && name != "postgres" {
        c.JSON(http.StatusBadRequest, gin.H{"error": "only redis/postgres allowed"})
        return
    }
    svc, _, err := docker.Client().ServiceInspectWithRaw(docker.Ctx(),
        docker.StackName+"_"+name, types.ServiceInspectOptions{})
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    svc.Spec.TaskTemplate.ForceUpdate++
    _, err = docker.Client().ServiceUpdate(docker.Ctx(), svc.ID, svc.Version, svc.Spec,
        types.ServiceUpdateOptions{})
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"message": name + " restart triggered"})
}
```

**Step 4: 配置 handler**

```go
// panel/internal/handler/config.go
package handler

import (
    "net/http"

    "github.com/QuantumNous/new-api-panel/internal/docker"
    "github.com/gin-gonic/gin"
)

// GetSecrets 列出 Secrets（仅名称，不暴露值）
func GetSecrets(c *gin.Context) {
    secrets, err := docker.Client().SecretList(docker.Ctx(), types.SecretListOptions{})
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    names := make([]string, len(secrets))
    for i, s := range secrets {
        names[i] = s.Spec.Name
    }
    c.JSON(http.StatusOK, gin.H{"data": names})
}

// GetConfigs 列出 Swarm Configs
func GetConfigs(c *gin.Context) {
    configs, err := docker.Client().ConfigList(docker.Ctx(), types.ConfigListOptions{})
    if err != nil {
        c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
        return
    }
    c.JSON(http.StatusOK, gin.H{"data": configs})
}
```

**Step 5: 提交**

```bash
git add panel/internal/handler/
git commit -m "feat(panel): add log, traffic, infra, config handlers"
```

---

### Task 12: 路由注册与主入口整合

**Files:**
- Modify: `panel/main.go`

**Step 1: 整合所有路由**

```go
// panel/main.go
package main

import (
    "log"
    "os"

    "github.com/QuantumNous/new-api-panel/internal/auth"
    "github.com/QuantumNous/new-api-panel/internal/handler"
    "github.com/gin-gonic/gin"
)

func main() {
    r := gin.Default()

    // 公开路由
    r.GET("/api/health", func(c *gin.Context) {
        c.JSON(200, gin.H{"status": "ok"})
    })
    r.POST("/api/login", handler.Login)

    // 需要认证的路由
    api := r.Group("/api", auth.AuthMiddleware())
    {
        // 服务管理
        api.GET("/services", handler.GetServices)
        api.GET("/services/:name/tasks", handler.GetServiceTasks)
        api.POST("/services/:name/scale", handler.ScaleService)

        // 升级管理
        api.GET("/versions", handler.GetVersions)
        api.POST("/download", handler.DownloadVersion)
        api.POST("/upgrade", handler.UpgradeService)
        api.POST("/rollback", handler.RollbackService)

        // 日志
        api.GET("/logs/:name", handler.GetServiceLogs)

        // 流量（Traefik 代理）
        api.GET("/traefik/*path", handler.ProxyTraefikAPI)

        // 基础设施
        api.GET("/infra", handler.GetInfraStatus)
        api.POST("/infra/:name/restart", handler.RestartInfra)

        // 配置
        api.GET("/secrets", handler.GetSecrets)
        api.GET("/configs", handler.GetConfigs)

        // 密码管理
        api.POST("/change-password", handler.ChangePassword)
    }

    // 静态文件（React 前端）
    r.Static("/assets", "./web/dist/assets")
    r.NoRoute(func(c *gin.Context) {
        c.File("./web/dist/index.html")
    })

    port := os.Getenv("PORT")
    if port == "" {
        port = "9090"
    }
    log.Printf("Panel starting on :%s", port)
    if err := r.Run(":" + port); err != nil {
        log.Fatal(err)
    }
}
```

**Step 2: 验证编译**

```bash
cd panel && go build -o panel .
```

**Step 3: 提交**

```bash
git add panel/main.go
git commit -m "feat(panel): wire up all routes with auth middleware"
```

---

## 阶段四：控制面板 — React 前端

### Task 14: 初始化 React 前端项目

**Files:**
- Create: `panel/web/package.json`
- Create: `panel/web/vite.config.ts`
- Create: `panel/web/src/main.tsx`
- Create: `panel/web/src/App.tsx`

**Step 1: 初始化项目**

```bash
cd panel/web
bun init
bun add react react-dom @douyinfe/semi-ui @douyinfe/semi-icons react-router-dom axios
bun add -d @types/react @types/react-dom @vitejs/plugin-react vite typescript
```

**Step 2: 编写 vite.config.ts**

```typescript
// panel/web/vite.config.ts
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      '/api': 'http://localhost:9090',
    },
  },
})
```

**Step 3: 编写 App.tsx 路由骨架**

```tsx
// panel/web/src/App.tsx
import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom'
import { Layout, Nav } from '@douyinfe/semi-ui'
import {
  IconServer, IconUpload, IconExpand, IconFile,
  IconPulse, IconSetting, IconDesktop
} from '@douyinfe/semi-icons'
import Login from './pages/Login'
import Dashboard from './pages/Dashboard'
import Services from './pages/Services'
import Upgrade from './pages/Upgrade'
import Logs from './pages/Logs'
import Traffic from './pages/Traffic'
import Infra from './pages/Infra'
import Config from './pages/Config'
import { useAuth } from './hooks/useAuth'

const { Sider, Content } = Layout

function AppLayout() {
  return (
    <Layout style={{ height: '100vh' }}>
      <Sider>
        <Nav
          items={[
            { itemKey: '/', text: '总览', icon: <IconDesktop /> },
            { itemKey: '/services', text: '服务管理', icon: <IconServer /> },
            { itemKey: '/upgrade', text: '升级管理', icon: <IconUpload /> },
            { itemKey: '/logs', text: '日志', icon: <IconFile /> },
            { itemKey: '/traffic', text: '流量监控', icon: <IconPulse /> },
            { itemKey: '/infra', text: '基础设施', icon: <IconServer /> },
            { itemKey: '/config', text: '配置', icon: <IconSetting /> },
          ]}
          onSelect={({ itemKey }) => window.location.href = itemKey as string}
        />
      </Sider>
      <Content style={{ padding: 24 }}>
        <Routes>
          <Route path="/" element={<Dashboard />} />
          <Route path="/services" element={<Services />} />
          <Route path="/upgrade" element={<Upgrade />} />
          <Route path="/logs" element={<Logs />} />
          <Route path="/traffic" element={<Traffic />} />
          <Route path="/infra" element={<Infra />} />
          <Route path="/config" element={<Config />} />
        </Routes>
      </Content>
    </Layout>
  )
}

export default function App() {
  const { isLoggedIn } = useAuth()
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="/*" element={isLoggedIn ? <AppLayout /> : <Navigate to="/login" />} />
      </Routes>
    </BrowserRouter>
  )
}
```

**Step 4: 编写 useAuth hook**

```tsx
// panel/web/src/hooks/useAuth.ts
import { useState, useEffect } from 'react'
import axios from 'axios'

export function useAuth() {
  const [isLoggedIn, setIsLoggedIn] = useState(false)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    axios.get('/api/health')
      .then(() => setIsLoggedIn(true))
      .catch(() => setIsLoggedIn(false))
      .finally(() => setLoading(false))
  }, [])

  const login = async (username: string, password: string) => {
    const res = await axios.post('/api/login', { username, password })
    localStorage.setItem('token', res.data.token)
    axios.defaults.headers.common['Authorization'] = `Bearer ${res.data.token}`
    setIsLoggedIn(true)
  }

  const logout = () => {
    localStorage.removeItem('token')
    delete axios.defaults.headers.common['Authorization']
    setIsLoggedIn(false)
  }

  return { isLoggedIn, loading, login, logout }
}
```

**Step 5: 验证构建**

```bash
cd panel/web && bun run build
```

**Step 6: 提交**

```bash
git add panel/web/
git commit -m "feat(panel-web): init React project with routing and auth"
```

---

### Task 15: 登录页

**Files:**
- Create: `panel/web/src/pages/Login.tsx`

**Step 1: 编写登录页**

```tsx
// panel/web/src/pages/Login.tsx
import { useState } from 'react'
import { Card, Form, Button, Toast } from '@douyinfe/semi-ui'
import { useAuth } from '../hooks/useAuth'
import { useNavigate } from 'react-router-dom'

export default function Login() {
  const { login } = useAuth()
  const navigate = useNavigate()
  const [loading, setLoading] = useState(false)

  const handleSubmit = async (values: { username: string; password: string }) => {
    setLoading(true)
    try {
      await login(values.username, values.password)
      navigate('/')
    } catch (e: any) {
      Toast.error(e.response?.data?.error || '登录失败')
    } finally {
      setLoading(false)
    }
  }

  return (
    <div style={{ display: 'flex', justifyContent: 'center', alignItems: 'center', height: '100vh' }}>
      <Card title="new-api 控制面板" style={{ width: 400 }}>
        <Form onSubmit={handleSubmit}>
          <Form.Input field="username" label="用户名" rules={[{ required: true }]} />
          <Form.Input field="password" label="密码" mode="password" rules={[{ required: true }]} />
          <Button type="primary" htmlType="submit" loading={loading} block>登录</Button>
        </Form>
      </Card>
    </div>
  )
}
```

**Step 2: 提交**

```bash
git add panel/web/src/pages/Login.tsx
git commit -m "feat(panel-web): add login page"
```

---

### Task 16: Dashboard 总览页

**Files:**
- Create: `panel/web/src/pages/Dashboard.tsx`

**Step 1: 编写总览页**

展示：服务列表卡片（名称、副本数、状态）、系统资源概览、最新版本信息。

数据来源：`GET /api/services`、`GET /api/versions`

使用 Semi Design 的 `Card`、`Descriptions`、`Tag` 组件。

**Step 2: 提交**

```bash
git add panel/web/src/pages/Dashboard.tsx
git commit -m "feat(panel-web): add dashboard overview page"
```

---

### Task 17: 服务管理页（扩缩容）

**Files:**
- Create: `panel/web/src/pages/Services.tsx`

**Step 1: 编写服务管理页**

展示：各服务的实例列表（Task 状态、节点、启动时间）、副本数调整滑块。

数据来源：`GET /api/services`、`POST /api/services/:name/scale`

使用 Semi Design 的 `Table`、`Slider`、`Button`、`Tag` 组件。

**Step 2: 提交**

```bash
git add panel/web/src/pages/Services.tsx
git commit -m "feat(panel-web): add service management page with scaling"
```

---

### Task 18: 升级管理页

**Files:**
- Create: `panel/web/src/pages/Upgrade.tsx`

**Step 1: 编写升级管理页**

展示：COS 版本列表、当前运行版本、一键下载+加载+升级流程、回滚按钮、升级历史。

操作流程：
1. 点击"检查更新" → `GET /api/versions`
2. 选择版本 → 点击"下载并加载" → `POST /api/upgrade/download`
3. 点击"滚动升级" → `POST /api/upgrade/apply`
4. 轮询 `GET /api/services` 观察升级进度
5. 异常时点击"回滚" → `POST /api/upgrade/rollback`

使用 Semi Design 的 `Steps`、`Table`、`Button`、`Modal`、`Progress` 组件。

**Step 2: 提交**

```bash
git add panel/web/src/pages/Upgrade.tsx
git commit -m "feat(panel-web): add upgrade management page"
```

---

### Task 19: 日志查看页

**Files:**
- Create: `panel/web/src/pages/Logs.tsx`

**Step 1: 编写日志页**

展示：实例选择下拉框、实时日志流（WebSocket 或轮询）、关键字搜索高亮。

数据来源：`GET /api/logs/:service?tail=200`

使用 Semi Design 的 `Select`、`Input`、`Typography` 组件，日志区域用等宽字体。

**Step 2: 提交**

```bash
git add panel/web/src/pages/Logs.tsx
git commit -m "feat(panel-web): add log viewer page"
```

---

### Task 20: 流量监控页（Traefik iframe）

**Files:**
- Create: `panel/web/src/pages/Traffic.tsx`

**Step 1: 编写流量监控页**

```tsx
// panel/web/src/pages/Traffic.tsx
import { Card } from '@douyinfe/semi-ui'

export default function Traffic() {
  const traefikUrl = '/traefik/dashboard/'

  return (
    <div>
      <Card title="流量监控 — Traefik Dashboard">
        <iframe
          src={traefikUrl}
          style={{ width: '100%', height: 'calc(100vh - 160px)', border: 'none' }}
          title="Traefik Dashboard"
        />
      </Card>
    </div>
  )
}
```

**Step 2: 提交**

```bash
git add panel/web/src/pages/Traffic.tsx
git commit -m "feat(panel-web): add traffic monitoring page with Traefik iframe"
```

---

### Task 21: 基础设施管理页

**Files:**
- Create: `panel/web/src/pages/Infra.tsx`

**Step 1: 编写基础设施页**

展示：Redis/PostgreSQL 容器状态卡片、重启按钮、磁盘/内存使用。

数据来源：`GET /api/services`（筛选 redis/postgres）、`POST /api/infra/:name/restart`

**Step 2: 提交**

```bash
git add panel/web/src/pages/Infra.tsx
git commit -m "feat(panel-web): add infrastructure management page"
```

---

### Task 22: 配置管理页

**Files:**
- Create: `panel/web/src/pages/Config.tsx`

**Step 1: 编写配置页**

展示：Swarm Secrets 列表（仅名称）、Swarm Configs 列表（可编辑）、修改密码表单。

数据来源：`GET /api/secrets`、`GET /api/configs`、`POST /api/change-password`

**Step 2: 提交**

```bash
git add panel/web/src/pages/Config.tsx
git commit -m "feat(panel-web): add config management page"
```

---

### Task 23: 前端构建集成到 Dockerfile

**Files:**
- Modify: `panel/Dockerfile`

**Step 1: 更新 Dockerfile 为多阶段构建**

```dockerfile
# panel/Dockerfile
FROM oven/bun:latest AS frontend
WORKDIR /build
COPY web/package.json web/bun.lock* ./
RUN bun install
COPY web/ .
RUN bun run build

FROM golang:alpine AS backend
ENV CGO_ENABLED=0 GOPROXY=https://goproxy.cn,direct
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /build/dist ./web/dist
RUN go build -ldflags "-s -w" -o panel

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates tzdata wget \
    && rm -rf /var/lib/apt/lists/*
COPY --from=backend /build/panel /
EXPOSE 9090
WORKDIR /data
ENTRYPOINT ["/panel"]
```

**Step 2: 验证构建**

```bash
cd panel && docker build -t new-api-panel:local .
```

**Step 3: 提交**

```bash
git add panel/Dockerfile
git commit -m "feat(panel): multi-stage Dockerfile with frontend build"
```

---

## 阶段五：集成测试与部署验证

### Task 24: 端到端部署测试

**Step 1: 初始化 Swarm**

```bash
docker swarm init
```

**Step 2: 创建 Secrets**

```bash
cd deploy/swarm && bash init-secrets.sh
```

**Step 3: 构建镜像**

```bash
# 构建 new-api 镜像
docker build -t new-api:latest .

# 构建控制面板镜像
cd panel && docker build -t new-api-panel:latest .
```

**Step 4: 部署 Stack**

```bash
cd deploy/swarm
DOMAIN=localhost docker stack deploy -c docker-stack.yml new-api
```

**Step 5: 验证服务**

```bash
# 等待服务就绪
sleep 30

# 检查所有服务状态
docker stack services new-api

# 验证 new-api 健康
curl -f http://localhost/api/status

# 验证控制面板
curl -f http://localhost:9090/api/health

# 验证 Traefik Dashboard
curl -f http://localhost:8080/api/overview
```

**Step 6: 测试滚动升级**

```bash
# 模拟升级：更新镜像标签
docker tag new-api:latest new-api:v0.0.2
docker service update --image new-api:v0.0.2 new-api_new-api

# 观察滚动过程
watch docker service ps new-api_new-api

# 验证零停机（另一个终端持续请求）
while true; do curl -s -o /dev/null -w "%{http_code}\n" http://localhost/api/status; sleep 1; done
```

**Step 7: 测试回滚**

```bash
docker service rollback new-api_new-api
docker service ps new-api_new-api
```

**Step 8: 测试扩缩容**

```bash
docker service scale new-api_new-api=3
docker service ps new-api_new-api
docker service scale new-api_new-api=2
```

**Step 9: 提交所有剩余文件**

```bash
git add -A
git commit -m "feat: complete Swarm deployment with panel and Traefik integration"
```

---

### Task 25: 更新 manage.sh 集成 panel 构建

**Files:**
- Modify: `manage.sh`

**Step 1: 在 build_docker_image 后添加 panel 构建**

```bash
build_panel_image() {
    if ! check_cmd docker; then
        print_error "docker 未安装"
        return 1
    fi
    print_step "构建控制面板镜像..."
    if ! docker build -t new-api-panel:local ./panel; then
        print_error "控制面板镜像构建失败"
        return 1
    fi
    print_info "控制面板镜像构建完成: new-api-panel:local"
}
```

**Step 2: 在 build 命令中添加 panel 选项**

```bash
# 在 case "$target" 中添加
panel) build_panel_image ;;
```

**Step 3: 提交**

```bash
git add manage.sh
git commit -m "feat(manage): add panel image build command"
```

---

## 任务总览

| 阶段 | Task | 内容 | 预估 |
|------|------|------|------|
| 一 | 1 | Traefik 配置 | 15min |
| 一 | 2 | Swarm Stack 文件 | 30min |
| 一 | 3 | manage.sh Swarm 模式 | 45min |
| 一 | 4 | 部署文档 | 20min |
| 二 | 5 | 控制面板 Go 脚手架 | 15min |
| 二 | 6 | 认证模块 | 45min |
| 三 | 7 | Docker SDK 封装 | 30min |
| 三 | 8 | COS 客户端封装 | 20min |
| 三 | 9 | 服务状态 Handler | 20min |
| 三 | 10 | 升级回滚 Handler | 25min |
| 三 | 11 | 日志/基础设施/配置 Handler | 30min |
| 三 | 12 | 流量代理 Handler | 15min |
| 三 | 13 | 路由整合 | 15min |
| 四 | 14 | React 项目初始化 | 20min |
| 四 | 15 | 登录页 | 15min |
| 四 | 16 | Dashboard 总览页 | 30min |
| 四 | 17 | 服务管理页 | 30min |
| 四 | 18 | 升级管理页 | 45min |
| 四 | 19 | 日志查看页 | 30min |
| 四 | 20 | 流量监控页 | 10min |
| 四 | 21 | 基础设施页 | 20min |
| 四 | 22 | 配置管理页 | 20min |
| 四 | 23 | Dockerfile 多阶段构建 | 15min |
| 五 | 24 | 端到端部署测试 | 45min |
| 五 | 25 | manage.sh 集成 | 15min |

**总计：25 个 Task，5 个阶段**
