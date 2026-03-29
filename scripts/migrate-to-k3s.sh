#!/usr/bin/env bash
# =============================================================================
# Docker Compose → K3S 无感迁移脚本
# 在目标服务器的项目根目录下执行: bash scripts/migrate-to-k3s.sh
#
# 前置条件:
#   - K3S 已安装 (./manage.sh k3s setup)
#   - 镜像已推送到阿里云仓库 (./manage.sh registry publish)
#   - Docker Compose 正常运行 new-api + PG + Redis
#   - Nginx 已配置域名反代到 localhost:3000
# =============================================================================
set -euo pipefail

# ── 颜色 ──
RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; NC='\033[0m'
info()  { echo -e "${GREEN}[INFO]${NC} $*"; }
warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
error() { echo -e "${RED}[ERROR]${NC} $*"; exit 1; }
confirm() { read -rp "$1 [y/N] " ans; [[ "$ans" =~ ^[Yy]$ ]] || error "用户取消"; }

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
        sudo systemctl reload nginx
    fi
}

# ── 检测宿主机 IP ──
detect_platform
HOST_IP=$(get_host_ip)
[ -z "$HOST_IP" ] && error "无法检测宿主机 IP"
info "检测到宿主机 IP: $HOST_IP"

# =============================================================================
# Phase 1: 暴露数据层端口 (Task 1)
# =============================================================================
phase1() {
    info "=== Phase 1: 暴露 PG/Redis 端口 ==="
    confirm "将重启 PG/Redis 容器（约 3-5 秒停顿），继续？"

    docker compose up -d redis postgres
    sleep 3

    # 验证
    if check_port 5432; then
        info "PG 端口 5432 ✓"
    else
        error "PG 端口 5432 未监听"
    fi

    if check_port 6379; then
        info "Redis 端口 6379 ✓"
    else
        error "Redis 端口 6379 未监听"
    fi

    # 验证 new-api 仍正常
    if curl -sf http://localhost:3000/api/status | grep -q '"success"'; then
        info "旧 new-api 仍正常 ✓"
    else
        warn "旧 new-api 状态异常，请检查"
    fi

    info "Phase 1 完成"
}

# =============================================================================
# Phase 2: 替换 HOST_IP 并部署 K3S (Task 3)
# =============================================================================
phase2() {
    info "=== Phase 2: 部署 K3S 应用层 ==="

    # 替换 HOST_IP_PLACEHOLDER
    sed_inplace "s/HOST_IP_PLACEHOLDER/$HOST_IP/g" deploy/k3s-external-db/service-external-pg.yaml
    sed_inplace "s/HOST_IP_PLACEHOLDER/$HOST_IP/g" deploy/k3s-external-db/service-external-redis.yaml
    info "已替换 HOST_IP_PLACEHOLDER → $HOST_IP"

    # 确保 namespace 存在
    kubectl create namespace new-api 2>/dev/null || true
    kubectl create namespace new-api-tools 2>/dev/null || true

    # 镜像仓库 Secret（如果还没配置）
    if ! kubectl -n new-api get secret regcred &>/dev/null; then
        warn "请手动创建镜像仓库 Secret:"
        echo "  kubectl create secret docker-registry regcred \\"
        echo "    --docker-server=registry.cn-beijing.aliyuncs.com \\"
        echo "    --docker-username=<用户名> \\"
        echo "    --docker-password=<密码> \\"
        echo "    -n new-api"
        confirm "Secret 已创建？"
    fi

    # 部署
    kubectl apply -k deploy/k3s-external-db/
    info "等待 Pod 就绪..."
    kubectl -n new-api wait --for=condition=ready pod -l app=new-api --timeout=120s || warn "Pod 未在 120s 内就绪"

    # 验证
    kubectl -n new-api port-forward svc/new-api 13000:3000 &
    PF_PID=$!
    sleep 3
    if curl -sf http://localhost:13000/api/status | grep -q '"success"'; then
        info "K3S new-api 连接数据库正常 ✓"
    else
        warn "K3S new-api 状态异常"
    fi
    kill $PF_PID 2>/dev/null || true

    info "Phase 2 完成"
}

# =============================================================================
# Phase 3: 验证 NodePort (Task 4)
# =============================================================================
phase3() {
    info "=== Phase 3: 验证 NodePort ==="

    if curl -sf http://localhost:30000/api/status | grep -q '"success"'; then
        info "NodePort :30000 可访问 ✓"
    else
        error "NodePort :30000 不可访问"
    fi

    info "Phase 3 完成"
}

# =============================================================================
# Phase 4: Nginx 灰度切换 (Task 5)
# =============================================================================
phase4() {
    info "=== Phase 4: Nginx 灰度切换 ==="

    # 查找 Nginx 配置
    NGINX_CONF=""
    NGINX_BASE=$(nginx_conf_dir)
    for f in "$NGINX_BASE/conf.d/new-api.conf" "$NGINX_BASE/sites-available/new-api" "$NGINX_BASE/conf.d/default.conf"; do
        [ -f "$f" ] && NGINX_CONF="$f" && break
    done
    [ -z "$NGINX_CONF" ] && error "未找到 Nginx 配置文件，请手动指定"
    info "Nginx 配置: $NGINX_CONF"

    # 备份
    sudo cp "$NGINX_CONF" "${NGINX_CONF}.bak.$(date +%Y%m%d%H%M%S)"
    info "已备份 Nginx 配置"

    warn "请手动编辑 $NGINX_CONF，添加 upstream 配置:"
    cat <<'EOF'

upstream new-api {
    server 127.0.0.1:3000;   # Docker Compose (旧)
    server 127.0.0.1:30000;  # K3S NodePort   (新)
}

# location / 中改为:
#     proxy_pass http://new-api;
#     proxy_buffering off;
#     proxy_cache off;
#     proxy_read_timeout 300s;

EOF
    confirm "Nginx 配置已修改？"

    sudo nginx -t || error "Nginx 配置语法错误"
    nginx_reload
    info "第一次 reload — 两后端轮询中，请观察几分钟..."
    confirm "确认无报错，准备切换全部流量到 K3S？"

    warn "请修改 upstream，将旧后端标记为 down:"
    echo '    server 127.0.0.1:3000 down;'
    echo '    server 127.0.0.1:30000;'
    confirm "已修改？"

    sudo nginx -t || error "Nginx 配置语法错误"
    nginx_reload
    info "第二次 reload — 新请求全部走 K3S"
    info "等待存量 SSE 连接自然结束（3-5 分钟）..."
    sleep 180

    info "Phase 4 完成"
}

# =============================================================================
# Phase 5: 停止旧 new-api (Task 6)
# =============================================================================
phase5() {
    info "=== Phase 5: 停止旧 new-api 容器 ==="
    confirm "确认停止 Docker Compose 的 new-api？"

    docker compose stop new-api
    docker compose rm -f new-api
    info "旧 new-api 已停止并移除"

    # 验证 K3S 仍正常
    if curl -sf http://localhost:30000/api/status | grep -q '"success"'; then
        info "K3S new-api 正常 ✓"
    else
        error "K3S new-api 异常！考虑回滚"
    fi

    info "Phase 5 完成"
}

# =============================================================================
# Phase 6: 全面验证 (Task 8)
# =============================================================================
phase6() {
    info "=== Phase 6: 全面验证 ==="

    echo ""
    info "--- K3S Pod 状态 ---"
    kubectl -n new-api get pods -o wide
    kubectl -n new-api-tools get pods -o wide 2>/dev/null || true

    echo ""
    info "--- Docker Compose 状态 ---"
    docker compose ps

    echo ""
    info "--- API 健康检查 ---"
    if curl -sf http://localhost:30000/api/status | grep -q '"success"'; then
        info "API 状态 ✓"
    else
        warn "API 状态异常"
    fi

    echo ""
    info "--- 数据库连接 ---"
    if psql -h 127.0.0.1 -U root -d new-api -c "SELECT 1;" &>/dev/null; then
        info "PG 连接 ✓"
    else
        warn "PG 连接异常"
    fi

    if redis-cli -h 127.0.0.1 ping 2>/dev/null | grep -q PONG; then
        info "Redis 连接 ✓"
    else
        warn "Redis 连接异常"
    fi

    echo ""
    info "=== 迁移完成 ==="
    info "回滚方法: 见 docs/plans/2026-03-29-compose-to-k3s-migration.md 末尾"
}

# =============================================================================
# 主流程
# =============================================================================
main() {
    info "Docker Compose → K3S 无感迁移"
    info "宿主机 IP: $HOST_IP"
    echo ""

    PS3="选择要执行的阶段: "
    select phase in \
        "Phase 1: 暴露数据层端口" \
        "Phase 2: 部署 K3S 应用层" \
        "Phase 3: 验证 NodePort" \
        "Phase 4: Nginx 灰度切换" \
        "Phase 5: 停止旧 new-api" \
        "Phase 6: 全面验证" \
        "全部执行（顺序）" \
        "退出"; do
        case $REPLY in
            1) phase1 ;;
            2) phase2 ;;
            3) phase3 ;;
            4) phase4 ;;
            5) phase5 ;;
            6) phase6 ;;
            7) phase1; phase2; phase3; phase4; phase5; phase6 ;;
            8) exit 0 ;;
            *) warn "无效选择" ;;
        esac
        echo ""
    done
}

main "$@"
