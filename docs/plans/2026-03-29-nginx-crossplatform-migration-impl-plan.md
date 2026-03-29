# Nginx 反代 + 跨平台迁移脚本 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在 macOS 上完整模拟 Docker Compose → K3S 迁移流程，脚本同时兼容 CentOS

**Architecture:** docker-compose 跑 new-api + PG + Redis 作为起点，宿主机 nginx 反代三域名到 localhost:3000，迁移脚本通过 upstream 灰度切换到 K3S NodePort 30000

**Tech Stack:** nginx, Docker Compose, K3S/k3d, Bash

---

## Task 1: 恢复 docker-compose.yml 中的 new-api 服务

**Files:**
- Modify: `docker-compose.yml`

**Step 1: 在 redis 服务之前添加 new-api 服务定义**

在 `services:` 下、`redis:` 之前插入：

```yaml
  new-api:
    image: ${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api:latest
    container_name: new-api
    restart: always
    command: --log-dir /app/logs
    ports:
      - "3000:3000"
    volumes:
      - ./data:/data
      - ./logs:/app/logs
    env_file:
      - .env
    environment:
      - SQL_DSN=postgresql://root:123456@postgres:5432/new-api
      - REDIS_CONN_STRING=redis://redis
      - TZ=Asia/Shanghai
      - ERROR_LOG_ENABLED=true
      - BATCH_UPDATE_ENABLED=true
    depends_on:
      - redis
      - postgres
    networks:
      - new-api-network
    healthcheck:
      test: ["CMD-SHELL", "wget -q -O - http://localhost:3000/api/status | grep -o '\"success\":\\s*true' || exit 1"]
      interval: 30s
      timeout: 10s
      retries: 3
```

**Step 2: 更新文件头部注释**

将头部注释从：
```
# New-API Data Layer (Docker Compose)
# 应用层已迁移到 K3S，此文件仅管理数据层（PG/Redis）
#
# K3S Pod 通过宿主机 IP + 暴露端口连接数据层
# 部署: docker compose up -d
```

改为：
```
# New-API Docker Compose Configuration
#
# 包含: new-api 应用 + PG + Redis
# 部署: docker compose up -d
# 访问: http://localhost:3000
```

**Step 3: 验证 compose 文件语法**

Run: `docker compose config --quiet`
Expected: 无输出，退出码 0

**Step 4: Commit**

```bash
git add docker-compose.yml
git commit -m "feat(compose): 恢复 new-api 服务定义，用于本地迁移演练"
```

---

## Task 2: 创建 nginx 三域名配置

**Files:**
- Create: `deploy/nginx/new-api.conf`

**Step 1: 创建 deploy/nginx/ 目录和配置文件**

```nginx
# New-API Nginx 反向代理配置
# 三域名: 测试 / 生产 / 备用
# 安装: bash deploy/nginx/install-nginx.sh

# ── 灰度 upstream ──
# 迁移时注释 3000、取消注释 30000 实现切换
upstream new-api-backend {
    server 127.0.0.1:3000;            # Docker Compose
    # server 127.0.0.1:30000;         # K3S NodePort
}

# ============================================================
# 测试: api.api-dev.lingmiaoai.com
# ============================================================
server {
    listen 80;
    server_name api.api-dev.lingmiaoai.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name api.api-dev.lingmiaoai.com;

    ssl_certificate     __NGINX_SSL_DIR__/api-dev.lingmiaoai.crt;
    ssl_certificate_key __NGINX_SSL_DIR__/api-dev.lingmiaoai.key;
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_ciphers         HIGH:!aNULL:!MD5;

    client_max_body_size 100m;

    location / {
        proxy_pass http://new-api-backend;

        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # SSE / streaming
        proxy_buffering    off;
        proxy_cache        off;
        proxy_http_version 1.1;
        proxy_set_header   Connection "";

        # long timeout
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
}

# ============================================================
# 生产: api.lingmiaoai.com
# ============================================================
server {
    listen 80;
    server_name api.lingmiaoai.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name api.lingmiaoai.com;

    ssl_certificate     __NGINX_SSL_DIR__/lingmiaoai.crt;
    ssl_certificate_key __NGINX_SSL_DIR__/lingmiaoai.key;
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_ciphers         HIGH:!aNULL:!MD5;

    client_max_body_size 100m;

    location / {
        proxy_pass http://new-api-backend;

        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        proxy_buffering    off;
        proxy_cache        off;
        proxy_http_version 1.1;
        proxy_set_header   Connection "";

        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
}

# ============================================================
# 备用: zyapi.xmsxb.com
# ============================================================
server {
    listen 80;
    server_name zyapi.xmsxb.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    http2 on;
    server_name zyapi.xmsxb.com;

    ssl_certificate     __NGINX_SSL_DIR__/xmsxb.com.crt;
    ssl_certificate_key __NGINX_SSL_DIR__/xmsxb.com.key;
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_ciphers         HIGH:!aNULL:!MD5;

    client_max_body_size 100m;

    location / {
        proxy_pass http://new-api-backend;

        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        proxy_buffering    off;
        proxy_cache        off;
        proxy_http_version 1.1;
        proxy_set_header   Connection "";

        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
}
```

**Step 2: Commit**

```bash
git add deploy/nginx/new-api.conf
git commit -m "feat(nginx): 三域名反代配置模板，支持灰度 upstream 切换"
```

---

## Task 3: 创建跨平台 nginx 安装脚本

**Files:**
- Create: `deploy/nginx/install-nginx.sh`

**Step 1: 创建安装脚本**

```bash
#!/usr/bin/env bash
# =============================================================================
# Nginx 配置安装脚本（macOS / CentOS 跨平台）
# 在项目根目录执行: bash deploy/nginx/install-nginx.sh
#
# 功能:
#   1. 复制 SSL 证书到 nginx ssl 目录
#   2. 渲染并安装 new-api.conf
#   3. 添加 /etc/hosts 解析
#   4. 测试并 reload nginx
# =============================================================================
set -euo pipefail

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; NC='\033[0m'
info()  { echo -e "${GREEN}[INFO]${NC} $*"; }
warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
error() { echo -e "${RED}[ERROR]${NC} $*"; exit 1; }

# ── 项目根目录 ──
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"

# ── 平台检测 ──
detect_platform() {
    case "$(uname -s)" in
        Darwin) PLATFORM=macos ;;
        Linux)  PLATFORM=linux ;;
        *)      error "不支持的平台: $(uname -s)" ;;
    esac
    info "检测到平台: $PLATFORM"
}

# ── 设置路径 ──
set_paths() {
    if [[ "$PLATFORM" == "macos" ]]; then
        NGINX_BASE="/opt/homebrew/etc/nginx"
    else
        NGINX_BASE="/etc/nginx"
    fi
    NGINX_CONF_DIR="$NGINX_BASE/conf.d"
    NGINX_SSL_DIR="$NGINX_BASE/ssl"
    info "Nginx 配置目录: $NGINX_CONF_DIR"
    info "Nginx SSL 目录: $NGINX_SSL_DIR"
}

# ── 复制 SSL 证书 ──
install_certs() {
    info "安装 SSL 证书..."
    mkdir -p "$NGINX_SSL_DIR"

    local certs=(
        "api-dev.lingmiaoai.crt" "api-dev.lingmiaoai.key"
        "lingmiaoai.crt"         "lingmiaoai.key"
        "xmsxb.com.crt"          "xmsxb.com.key"
    )

    for cert in "${certs[@]}"; do
        if [[ ! -f "$PROJECT_ROOT/ssl/$cert" ]]; then
            error "证书文件不存在: ssl/$cert"
        fi
        cp "$PROJECT_ROOT/ssl/$cert" "$NGINX_SSL_DIR/$cert"
        info "  已复制: $cert"
    done
}

# ── 渲染并安装 conf ──
install_conf() {
    info "安装 nginx 配置..."
    local src="$PROJECT_ROOT/deploy/nginx/new-api.conf"
    local dst="$NGINX_CONF_DIR/new-api.conf"

    [[ ! -f "$src" ]] && error "配置模板不存在: $src"

    # 替换 SSL 路径占位符
    sed "s|__NGINX_SSL_DIR__|$NGINX_SSL_DIR|g" "$src" > "$dst"
    info "已安装: $dst"
}

# ── 添加 hosts 解析 ──
install_hosts() {
    info "检查 /etc/hosts 解析..."
    local domains=(
        "api.api-dev.lingmiaoai.com"
        "api.lingmiaoai.com"
        "zyapi.xmsxb.com"
    )

    for domain in "${domains[@]}"; do
        if grep -q "$domain" /etc/hosts; then
            info "  已存在: $domain"
        else
            echo "127.0.0.1  $domain" | sudo tee -a /etc/hosts > /dev/null
            info "  已添加: $domain → 127.0.0.1"
        fi
    done
}

# ── 测试并 reload ──
test_and_reload() {
    info "测试 nginx 配置..."
    if ! sudo nginx -t 2>&1; then
        error "nginx 配置测试失败"
    fi

    # 检查 nginx 是否在运行
    if pgrep -x nginx > /dev/null 2>&1; then
        info "Reload nginx..."
        sudo nginx -s reload
    else
        info "nginx 未运行，请手动启动: sudo nginx"
    fi
}

# ── 主流程 ──
main() {
    info "=== Nginx 配置安装 ==="
    detect_platform
    set_paths
    install_certs
    install_conf
    install_hosts
    test_and_reload
    info "=== 安装完成 ==="
}

main "$@"
```

**Step 2: 设置可执行权限并 commit**

```bash
chmod +x deploy/nginx/install-nginx.sh
git add deploy/nginx/
git commit -m "feat(nginx): 跨平台 nginx 安装脚本，支持 macOS 和 CentOS"
```

---

## Task 4: 改造迁移脚本为跨平台兼容

**Files:**
- Modify: `scripts/migrate-to-k3s.sh`

**Step 1: 在颜色定义之后、`HOST_IP` 检测之前插入平台检测和 helper 函数**

在第 16 行 `confirm()` 之后、第 22 行 `HOST_IP=` 之前插入：

```bash
# ── 平台检测 ──
detect_platform() {
    case "$(uname -s)" in
        Darwin) PLATFORM=macos ;;
        Linux)  PLATFORM=linux ;;
        *)      error "不支持的平台: $(uname -s)" ;;
    esac
    info "平台: $PLATFORM"
}

# ── 跨平台 helper ──
get_host_ip() {
    if [[ "$PLATFORM" == "macos" ]]; then
        ifconfig | grep 'inet ' | grep -v 127.0.0.1 | awk '{print $2}' | head -1
    else
        ip -4 addr show | grep -oP '(?<=inet\s)\d+(\.\d+){3}' | grep -v 127.0.0.1 | head -1
    fi
}

check_port() {
    local port=$1
    if [[ "$PLATFORM" == "macos" ]]; then
        lsof -iTCP:"$port" -sTCP:LISTEN -P -n 2>/dev/null | grep -q LISTEN
    else
        ss -tlnp | grep -q ":$port"
    fi
}

sed_inplace() {
    if [[ "$PLATFORM" == "macos" ]]; then
        sed -i '' "$@"
    else
        sed -i "$@"
    fi
}

nginx_conf_dir() {
    if [[ "$PLATFORM" == "macos" ]]; then
        echo "/opt/homebrew/etc/nginx"
    else
        echo "/etc/nginx"
    fi
}

nginx_reload() {
    if [[ "$PLATFORM" == "macos" ]]; then
        sudo nginx -s reload
    else
        systemctl reload nginx
    fi
}

detect_platform
```

**Step 2: 替换 HOST_IP 检测**

将第 22-24 行：
```bash
HOST_IP=$(ip -4 addr show | grep -oP '(?<=inet\s)\d+(\.\d+){3}' | grep -v 127.0.0.1 | head -1)
[ -z "$HOST_IP" ] && error "无法检测宿主机 IP"
info "检测到宿主机 IP: $HOST_IP"
```

替换为：
```bash
HOST_IP=$(get_host_ip)
[ -z "$HOST_IP" ] && error "无法检测宿主机 IP"
info "检测到宿主机 IP: $HOST_IP"
```

**Step 3: Phase 1 — 替换端口检测**

将 phase1 中的：
```bash
    if ss -tlnp | grep -q ':5432'; then
```
替换为：
```bash
    if check_port 5432; then
```

将：
```bash
    if ss -tlnp | grep -q ':6379'; then
```
替换为：
```bash
    if check_port 6379; then
```

同样替换对应的 error 行中的 `ss` 调用（如果有的话，保持 error 消息不变即可）。

**Step 4: Phase 2 — 替换 sed -i**

将 phase2 中的：
```bash
    sed -i "s/HOST_IP_PLACEHOLDER/$HOST_IP/g" deploy/k3s-external-db/service-external-pg.yaml
    sed -i "s/HOST_IP_PLACEHOLDER/$HOST_IP/g" deploy/k3s-external-db/service-external-redis.yaml
```

替换为：
```bash
    sed_inplace "s/HOST_IP_PLACEHOLDER/$HOST_IP/g" deploy/k3s-external-db/service-external-pg.yaml
    sed_inplace "s/HOST_IP_PLACEHOLDER/$HOST_IP/g" deploy/k3s-external-db/service-external-redis.yaml
```

**Step 5: Phase 3 — 替换 NodePort 检测**

查看 phase3 中是否有 `ss` 或端口检测命令，替换为 `check_port 30000`。

**Step 6: Phase 4 — 替换 nginx 路径和 reload**

将 phase4 中所有硬编码的 `/etc/nginx` 路径替换为 `$(nginx_conf_dir)`。

将 nginx reload 命令（如 `systemctl reload nginx` 或 `nginx -s reload`）替换为 `nginx_reload`。

如果 phase4 中有 `sed -i` 操作 nginx 配置文件，也替换为 `sed_inplace`。

**Step 7: 验证脚本语法**

Run: `bash -n scripts/migrate-to-k3s.sh`
Expected: 无输出，退出码 0

**Step 8: Commit**

```bash
git add scripts/migrate-to-k3s.sh
git commit -m "feat(migrate): 迁移脚本跨平台兼容，支持 macOS 和 CentOS"
```

---

## Task 5: 端到端验证

**Step 1: 安装 nginx 配置**

Run: `bash deploy/nginx/install-nginx.sh`
Expected: 所有步骤显示 `[INFO]`，无 `[ERROR]`

**Step 2: 启动 Docker Compose**

Run: `docker compose up -d`
Expected: new-api、postgres、redis 三个容器启动

**Step 3: 等待 new-api 就绪并验证**

Run: `sleep 10 && curl -sf http://localhost:3000/api/status`
Expected: 返回包含 `"success":true` 的 JSON

**Step 4: 启动 nginx 并验证 HTTPS**

Run: `sudo nginx`
Run: `curl -sf https://api.api-dev.lingmiaoai.com/api/status`
Expected: 返回包含 `"success":true` 的 JSON

**Step 5: 验证三个域名都通**

Run: `curl -sf https://api.lingmiaoai.com/api/status`
Run: `curl -sf https://zyapi.xmsxb.com/api/status`
Expected: 都返回成功

**Step 6: 运行迁移脚本 Phase 1 验证**

Run: `bash scripts/migrate-to-k3s.sh`（选择 Phase 1）
Expected: PG 5432 ✓、Redis 6379 ✓、旧 new-api 正常 ✓

**Step 7: Commit 所有变更**

```bash
git add -A
git commit -m "feat: nginx 反代 + 跨平台迁移脚本完整实施"
```
