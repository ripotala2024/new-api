#!/usr/bin/env bash
# =============================================================================
# Nginx 配置安装脚本（macOS / CentOS 跨平台）
# 在项目根目录执行: bash deploy/nginx/install-nginx.sh
#
# 功能:
#   1. 复制 SSL 证书到 nginx ssl 目录
#   2. 渲染并安装 4 个 nginx conf 文件（upstream + 三域名）
#   3. 添加 /etc/hosts 解析（仅本地开发，需加 --with-hosts）
#   4. 测试并 reload nginx
# =============================================================================
set -euo pipefail

# ── 参数解析 ──
WITH_HOSTS=false
for arg in "$@"; do
    case "$arg" in
        --with-hosts) WITH_HOSTS=true ;;
    esac
done

# ── 颜色 ──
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
        Darwin)
            PLATFORM=macos
            NGINX_BASE="/opt/homebrew/etc/nginx"
            ;;
        Linux)
            PLATFORM=linux
            NGINX_BASE="/etc/nginx"
            ;;
        *)
            error "不支持的平台: $(uname -s)"
            ;;
    esac
    NGINX_SSL_DIR="$NGINX_BASE/ssl"
    NGINX_CONF_DIR="$NGINX_BASE/conf.d"
    info "平台: $PLATFORM | nginx 路径: $NGINX_BASE"
}

# ── 1. 复制 SSL 证书 ──
install_certs() {
    info "=== 安装 SSL 证书 ==="
    mkdir -p "$NGINX_SSL_DIR"

    local certs=(
        "api-dev.lingmiaoai.crt"
        "api-dev.lingmiaoai.key"
        "lingmiaoai.crt"
        "lingmiaoai.key"
        "xmsxb.com.crt"
        "xmsxb.com.key"
    )

    for cert in "${certs[@]}"; do
        if [[ ! -f "$PROJECT_ROOT/ssl/$cert" ]]; then
            error "证书文件不存在: ssl/$cert"
        fi
        cp "$PROJECT_ROOT/ssl/$cert" "$NGINX_SSL_DIR/$cert"
        info "  ✓ $cert"
    done
}

# ── 2. 渲染并安装 nginx 配置 ──
install_conf() {
    info "=== 安装 nginx 配置 ==="
    mkdir -p "$NGINX_CONF_DIR"

    local confs=(
        "00-upstream-new-api.conf"
        "api.api-dev.lingmiaoai.com.conf"
        "api.lingmiaoai.com.conf"
        "zyapi.xmsxb.com.conf"
    )

    for conf in "${confs[@]}"; do
        local src="$PROJECT_ROOT/deploy/nginx/$conf"
        local dst="$NGINX_CONF_DIR/$conf"

        if [[ ! -f "$src" ]]; then
            error "配置模板不存在: deploy/nginx/$conf"
        fi

        # 替换占位符并写入目标
        sed "s|__NGINX_SSL_DIR__|$NGINX_SSL_DIR|g" "$src" > "$dst"
        info "  ✓ $conf → $dst"
    done
}

# ── 3. 添加 hosts 解析 ──
install_hosts() {
    info "=== 配置 /etc/hosts ==="

    local domains=(
        "api.api-dev.lingmiaoai.com"
        "api.lingmiaoai.com"
        "zyapi.xmsxb.com"
    )

    for domain in "${domains[@]}"; do
        if grep -q "$domain" /etc/hosts; then
            info "  ✓ $domain (已存在)"
        else
            echo "127.0.0.1  $domain" | sudo tee -a /etc/hosts > /dev/null
            info "  ✓ $domain (已添加)"
        fi
    done
}

# ── 4. 测试并 reload ──
test_and_reload() {
    info "=== 测试 nginx 配置 ==="

    if [[ "$PLATFORM" == "macos" ]]; then
        sudo nginx -t 2>&1 || error "nginx 配置测试失败"
    else
        sudo nginx -t 2>&1 || error "nginx 配置测试失败"
    fi
    info "  ✓ 配置测试通过"

    # 检查 nginx 是否在运行
    if pgrep -x nginx > /dev/null 2>&1; then
        info "nginx 正在运行，执行 reload..."
        if [[ "$PLATFORM" == "macos" ]]; then
            sudo nginx -s reload
        else
            sudo systemctl reload nginx
        fi
        info "  ✓ nginx reload 完成"
    else
        warn "nginx 未运行，请手动启动: sudo nginx"
    fi
}

# ── 主流程 ──
main() {
    info "Nginx 配置安装脚本"
    detect_platform
    install_certs
    install_conf
    if [[ "$WITH_HOSTS" == "true" ]]; then
        install_hosts
    else
        info "跳过 hosts 配置（如需添加请加 --with-hosts）"
    fi
    test_and_reload
    echo ""
    info "=== 安装完成 ==="
    info "如果 nginx 未启动，请执行: sudo nginx"
    info "验证: curl -k https://api.api-dev.lingmiaoai.com/api/status"
}

main "$@"
