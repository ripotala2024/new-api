#!/usr/bin/env bash
# ============================================================
# new-api 公共函数库
# 供 manage.sh 及其他脚本 source 使用
# ============================================================

# --- 配置常量 ---
APP_NAME="new-api"
APP_PORT=3000
APP_BINARY="./new-api"
PID_FILE="./new-api.pid"
FRONTEND_PID_FILE="./frontend-dev.pid"
LOG_DIR="./logs"
COMPOSE_FILE="./docker-compose.yml"
K3S_DEPLOY_DIR="./deploy/k3s"
K3S_NAMESPACE="new-api"
K3D_CONFIG="./deploy/k3d/k3d-config.yaml"
K3D_CLUSTER_NAME="new-api-dev"
K3D_DEPLOY_DIR="./deploy/k3d"
HEALTH_URL="http://localhost:${APP_PORT}/api/status"
# --- 蓝绿部署 ---
APP_PORT_3001=3001
APP_SERVICE_3001="new-api-3001"
HEALTH_URL_3001="http://localhost:${APP_PORT_3001}/api/status"
BACKUP_DIR="./backups"
VERSION_FILE="./VERSION"
DATA_DIR="./data"
EXPORT_DIR="./data/backup"
MODE_FILE="./.manage-mode"

# --- COS 备份上传 ---
COS_BACKUP_BUCKET="${COS_BACKUP_BUCKET:-}"
COS_BACKUP_PATH="${COS_BACKUP_PATH:-/new-api/backups}"

# --- Dev 模式：Panel / Docs ---
PANEL_DIR="./panel"
PANEL_BINARY="./panel/panel"
PANEL_PORT=9090
PANEL_PID_FILE="./panel.pid"
PANEL_FRONTEND_PID_FILE="./panel-frontend-dev.pid"
DOCS_DIR="./docs-site"
DOCS_PID_FILE="./docs-dev.pid"
DOCS_PORT=5175
DEV_COMPOSE_FILE="./docker-compose.infra.yml"

# --- Registry 镜像仓库 ---
REGISTRY_URL="${REGISTRY_URL:-}"
REGISTRY_USERNAME="${REGISTRY_USERNAME:-}"
REGISTRY_PASSWORD="${REGISTRY_PASSWORD:-}"
REGISTRY_NAMESPACE="${REGISTRY_NAMESPACE:-}"
REGISTRY_IMAGES=("new-api")
REGISTRY_DOCKERFILES=("Dockerfile")
REGISTRY_CONTEXTS=(".")

# --- 国内镜像加速（.env 可覆盖）---
GITHUB_PROXY="${GITHUB_PROXY:-}"
GO_DL_MIRROR="${GO_DL_MIRROR:-https://golang.google.cn/dl}"
DOCKER_MIRROR="${DOCKER_MIRROR:-docker.1ms.run}"

# --- 当前模式（dev/docker/k3s/k3d）---
CURRENT_MODE=""

# --- 禁用 Charm 仓库（国内不可达，会导致 dnf/yum 卡死）---
if [[ -f /etc/yum.repos.d/charm.repo ]] && grep -q 'enabled=1' /etc/yum.repos.d/charm.repo 2>/dev/null; then
    sudo dnf config-manager --set-disabled charm 2>/dev/null || true
fi

# --- 颜色 ---
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
CYAN='\033[0;36m'
NC='\033[0m' # No Color

print_info()    { echo -e "${GREEN}[INFO]${NC} $*"; }
print_warn()    { echo -e "${YELLOW}[WARN]${NC} $*"; }
print_error()   { echo -e "${RED}[ERROR]${NC} $*"; }
print_step()    { echo -e "${CYAN}  ➜${NC} $*"; }

confirm() {
    local msg="${1:-确认执行？}"
    echo -en "${YELLOW}${msg} [y/N]: ${NC}"
    read -r ans
    [[ "$ans" =~ ^[Yy]$ ]]
}

header() {
    echo ""
    echo -e "${BLUE}════════════════════════════════════════${NC}"
    echo -e "${BLUE}  $*${NC}"
    echo -e "${BLUE}════════════════════════════════════════${NC}"
    echo ""
}

get_version() {
    if [[ -f "$VERSION_FILE" ]]; then
        cat "$VERSION_FILE"
    else
        echo "unknown"
    fi
}

check_cmd() {
    command -v "$1" &>/dev/null
}

detect_platform() {
    local os arch
    os=$(uname -s | tr '[:upper:]' '[:lower:]')
    arch=$(uname -m)
    case "$arch" in
        x86_64)  arch="amd64" ;;
        aarch64) arch="arm64" ;;
    esac
    echo "${os}-${arch}"
}

# 判断是否国内网络环境（GITHUB_PROXY 非空即为国内）
is_china_network() {
    [[ -n "${GITHUB_PROXY:-}" ]]
}

# 拼接 GitHub Release 下载 URL，国内环境自动加代理前缀
# 用法: github_release_url "owner/repo" "v1.0.0" "file.tar.gz"
github_release_url() {
    local repo="$1" tag="$2" file="$3"
    local url="https://github.com/${repo}/releases/download/${tag}/${file}"
    if is_china_network; then
        echo "${GITHUB_PROXY}${url}"
    else
        echo "$url"
    fi
}

# 确保 Go 已安装（Linux 走国内镜像二进制安装，macOS 走 brew）
ensure_go() {
    check_cmd go && return 0

    if [[ "$(uname -s)" == "Darwin" ]]; then
        if check_cmd brew; then
            print_step "安装 go (brew)..."
            brew install go
        else
            print_error "请手动安装 Go: https://go.dev/dl/"
            return 1
        fi
    else
        local go_version="1.25.1"
        local arch
        arch=$(uname -m)
        case "$arch" in
            x86_64)  arch="amd64" ;;
            aarch64) arch="arm64" ;;
        esac
        local tarball="go${go_version}.linux-${arch}.tar.gz"
        local url="${GO_DL_MIRROR}/${tarball}"

        print_step "下载 Go ${go_version} (${arch})..."
        print_step "源: ${url}"
        curl -fSL --connect-timeout 10 --max-time 300 -o "/tmp/${tarball}" "$url"
        sudo rm -rf /usr/local/go
        sudo tar -C /usr/local -xzf "/tmp/${tarball}"
        rm -f "/tmp/${tarball}"

        export PATH="/usr/local/go/bin:$PATH"
        if ! grep -q '/usr/local/go/bin' /etc/profile.d/go.sh 2>/dev/null; then
            echo 'export PATH="/usr/local/go/bin:$PATH"' | sudo tee /etc/profile.d/go.sh >/dev/null
        fi
    fi

    if ! check_cmd go; then
        print_error "Go 安装失败"
        return 1
    fi

    # 国内环境配置 GOPROXY（export 优先级高于 go env -w）
    if is_china_network && [[ "${GOPROXY:-}" != *"goproxy.cn"* ]]; then
        export GOPROXY=https://goproxy.cn,direct
        print_info "已配置 GOPROXY=https://goproxy.cn,direct"
    fi

    print_info "Go $(go version | awk '{print $3}') 安装完成"
}

# 确保 Bun 已安装（国内走 npmmirror，海外走 GitHub Release）
ensure_bun() {
    check_cmd bun && return 0

    if [[ "$(uname -s)" == "Darwin" ]]; then
        if check_cmd brew; then
            print_step "安装 bun (brew)..."
            brew install oven-sh/bun/bun
        else
            print_error "请手动安装 Bun: https://bun.sh/docs/installation"
            return 1
        fi
    else
        local bun_version="1.2.5"
        local arch
        arch=$(uname -m)
        case "$arch" in
            x86_64)  arch="x64" ;;
            aarch64) arch="aarch64" ;;
        esac

        if is_china_network; then
            # 国内环境：从 npmmirror 下载 npm 包提取二进制
            local pkg_arch="$arch"
            [[ "$arch" == "aarch64" ]] && pkg_arch="aarch64"
            local tgz_url="https://registry.npmmirror.com/@oven/bun-linux-${pkg_arch}/-/bun-linux-${pkg_arch}-${bun_version}.tgz"
            print_step "下载 Bun ${bun_version} (${arch})..."
            print_step "源: ${tgz_url}"
            if curl -fSL --connect-timeout 10 --max-time 120 -o "/tmp/bun.tgz" "$tgz_url"; then
                tar -xzf /tmp/bun.tgz -C /tmp/ package/bin/bun
                sudo mv /tmp/package/bin/bun /usr/local/bin/bun
                sudo chmod +x /usr/local/bin/bun
                rm -rf /tmp/bun.tgz /tmp/package
            else
                print_error "Bun 下载失败"; return 1
            fi
        else
            # 海外环境：从 GitHub Release 下载
            local zipfile="bun-linux-${arch}.zip"
            local url
            url=$(github_release_url "oven-sh/bun" "bun-v${bun_version}" "$zipfile")

            print_step "下载 Bun ${bun_version} (${arch})..."
            print_step "源: ${url}"
            if ! curl -fSL --connect-timeout 10 --max-time 120 -o "/tmp/${zipfile}" "$url"; then
                local direct_url="https://github.com/oven-sh/bun/releases/download/bun-v${bun_version}/${zipfile}"
                if [[ "$url" != "$direct_url" ]]; then
                    print_warn "代理下载失败，尝试直连..."
                    print_step "源: ${direct_url}"
                    curl -fSL --connect-timeout 10 --max-time 300 -o "/tmp/${zipfile}" "$direct_url" \
                        || { print_error "Bun 下载失败"; return 1; }
                else
                    print_error "Bun 下载失败"; return 1
                fi
            fi

            if ! check_cmd unzip; then
                print_step "安装 unzip..."
                if check_cmd apt-get; then
                    sudo apt-get install -y unzip
                elif check_cmd yum; then
                    sudo yum install -y unzip
                fi
            fi

            unzip -o "/tmp/${zipfile}" -d /tmp/
            sudo mv "/tmp/bun-linux-${arch}/bun" /usr/local/bin/bun
            sudo chmod +x /usr/local/bin/bun
            rm -rf "/tmp/${zipfile}" "/tmp/bun-linux-${arch}"
        fi
    fi

    if ! check_cmd bun; then
        print_error "Bun 安装失败"
        return 1
    fi
    print_info "Bun $(bun --version) 安装完成"
}

# 确保 gum 已安装（Linux 走 GitHub Release 二进制，macOS 走 brew）
ensure_gum() {
    check_cmd gum && return 0

    # 优先安装仓库自带的 bash shim（无外部依赖）
    local shim_path
    shim_path="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/gum-shim.sh"
    if [[ -f "$shim_path" ]]; then
        print_step "安装 gum shim..."
        sudo cp "$shim_path" /usr/local/bin/gum
        sudo chmod +x /usr/local/bin/gum
        print_info "gum (bash shim) 安装完成"
        return 0
    fi

    if [[ "$(uname -s)" == "Darwin" ]]; then
        if check_cmd brew; then
            print_step "安装 gum (brew)..."
            brew install gum
        else
            print_error "请手动安装 gum: https://github.com/charmbracelet/gum#installation"
            return 1
        fi
    else
        local gum_version="0.14.5"
        local arch
        arch=$(uname -m)
        case "$arch" in
            x86_64)  arch="x86_64" ;;
            aarch64) arch="aarch64" ;;
        esac
        local tarball="gum_${gum_version}_Linux_${arch}.tar.gz"
        local url
        url=$(github_release_url "charmbracelet/gum" "v${gum_version}" "$tarball")

        print_step "下载 gum ${gum_version} (${arch})..."
        print_step "源: ${url}"
        if ! curl -fSL --connect-timeout 10 --max-time 120 -o "/tmp/${tarball}" "$url"; then
            local direct_url="https://github.com/charmbracelet/gum/releases/download/v${gum_version}/${tarball}"
            if [[ "$url" != "$direct_url" ]]; then
                print_warn "代理下载失败，尝试直连..."
                print_step "源: ${direct_url}"
                curl -fSL --connect-timeout 10 --max-time 300 -o "/tmp/${tarball}" "$direct_url" \
                    || { print_error "gum 下载失败"; return 1; }
            else
                print_error "gum 下载失败"; return 1
            fi
        fi
        tar -xzf "/tmp/${tarball}" -C /tmp/ gum
        sudo mv /tmp/gum /usr/local/bin/gum
        sudo chmod +x /usr/local/bin/gum
        rm -f "/tmp/${tarball}"
    fi

    if ! check_cmd gum; then
        print_error "gum 安装失败"
        return 1
    fi
    print_info "gum $(gum --version) 安装完成"
}

# 检测并配置 Podman 环境（k3d 需要 Docker socket）
ensure_podman_env() {
    # 检查 podman machine 是否运行
    if check_cmd podman; then
        if ! podman machine inspect 2>/dev/null | grep -q '"State": "running"'; then
            print_error "Podman machine 未运行，请先执行: podman machine start"
            return 1
        fi
    fi

    # 设置 DOCKER_HOST（如果未设置且 podman 可用）
    if [[ -z "${DOCKER_HOST:-}" ]] && check_cmd podman; then
        local socket
        socket=$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}' 2>/dev/null || true)
        if [[ -n "$socket" ]]; then
            export DOCKER_HOST="unix://${socket}"
        fi
    fi

    # 检查内存（建议 >= 6GB）
    if check_cmd podman; then
        local mem_bytes
        mem_bytes=$(podman machine inspect --format '{{.Resources.Memory}}' 2>/dev/null || echo "0")
        local mem_gb=$(( mem_bytes / 1073741824 ))
        if [[ "$mem_gb" -lt 6 ]]; then
            print_warn "Podman machine 内存为 ${mem_gb}GB，建议 >= 6GB"
            print_warn "调整方法: podman machine stop && podman machine set --memory 8192 && podman machine start"
        fi
    fi

    # 检查 rootful 模式（k3d 需要 cgroup 写权限）
    if check_cmd podman; then
        local is_rootful
        is_rootful=$(podman machine inspect 2>/dev/null | grep -c '"Rootful": true' || echo "0")
        if [[ "$is_rootful" -eq 0 ]]; then
            print_error "Podman machine 未启用 rootful 模式，k3d 需要 cgroup 写权限"
            print_warn "修复方法: podman machine stop && podman machine set --rootful && podman machine start"
            return 1
        fi
    fi
    return 0
}

check_dependencies() {
    local warnings=0
    if [[ "$CURRENT_MODE" == "docker" ]]; then
        if ! check_cmd docker; then
            print_warn "docker 未安装，docker 模式不可用"
            ((warnings++))
        fi
        if ! docker compose version &>/dev/null 2>&1; then
            print_warn "docker compose 不可用，docker 模式不可用"
            ((warnings++))
        fi
    fi
    if [[ "$CURRENT_MODE" == "dev" ]]; then
        local missing_dev=()
        check_cmd go  || missing_dev+=("go")
        check_cmd bun || missing_dev+=("bun")
        if [[ ${#missing_dev[@]} -gt 0 ]]; then
            print_warn "缺少依赖: ${missing_dev[*]}"
            if confirm "是否自动安装？"; then
                for dep in "${missing_dev[@]}"; do
                    "ensure_${dep}" || { print_error "${dep} 安装失败"; return 1; }
                done
            else
                print_error "请手动安装: ${missing_dev[*]}"
                return 1
            fi
        fi
    fi
    if [[ "$CURRENT_MODE" == "k3s" ]]; then
        check_cmd kubectl || { print_warn "kubectl 未安装，k3s 模式不可用"; ((warnings++)); }
    fi
    if [[ "$CURRENT_MODE" == "k3d" ]]; then
        check_cmd k3d     || { print_warn "k3d 未安装（宿主机 CLI 工具，k3d 会在 Podman 容器中创建 K3s 集群）"; print_warn "安装方法: brew install k3d"; ((warnings++)); }
        check_cmd kubectl || { print_warn "kubectl 未安装（宿主机 CLI 工具，用于连接和管理集群）"; print_warn "安装方法: brew install kubectl"; ((warnings++)); }
        print_info "提示: 可通过 ./manage.sh k3d setup 一键检测并安装所需工具"
    fi
    return 0
}

detect_mode() {
    # 已通过 --mode 指定
    if [[ -n "$CURRENT_MODE" ]]; then
        return
    fi
    # 读取上次保存的模式
    if [[ -f "$MODE_FILE" ]]; then
        local saved_mode
        saved_mode=$(cat "$MODE_FILE" 2>/dev/null)
        if [[ "$saved_mode" =~ ^(dev|docker|k3s|k3d)$ ]]; then
            CURRENT_MODE="$saved_mode"
            return
        fi
    fi
    # 自动检测：k3s
    if check_cmd kubectl && kubectl get namespace "$K3S_NAMESPACE" &>/dev/null 2>&1; then
        CURRENT_MODE="k3s"
        return
    fi
    # 自动检测：k3d
    if check_cmd k3d && k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        CURRENT_MODE="k3d"
        return
    fi
    # 自动检测：docker（容器正在运行，或 docker 可用且 compose 文件存在）
    if check_cmd docker; then
        if docker ps --format '{{.Names}}' 2>/dev/null | grep -q "^${APP_NAME}$"; then
            CURRENT_MODE="docker"
            return
        fi
        if [[ -f "$COMPOSE_FILE" ]] && docker compose version &>/dev/null 2>&1; then
            CURRENT_MODE="docker"
            return
        fi
    fi
    # 兜底：dev
    CURRENT_MODE="dev"
}

mode_label() {
    case "$CURRENT_MODE" in
        dev)    echo "开发模式 (Dev)" ;;
        docker) echo "Docker Compose 模式" ;;
        k3s)    echo "K3s 集群模式" ;;
        k3d)    echo "k3d 本地开发模式" ;;
        *)      echo "未知模式" ;;
    esac
}

ensure_dirs() {
    mkdir -p "$LOG_DIR" "$DATA_DIR/postgres" "$DATA_DIR/redis" "$BACKUP_DIR"
}
