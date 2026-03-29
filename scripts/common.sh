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
BACKUP_DIR="./backups"
VERSION_FILE="./VERSION"
DATA_DIR="./data"
EXPORT_DIR="./data/backup"
MODE_FILE="./.manage-mode"

# --- Registry 镜像仓库 ---
REGISTRY_URL="${REGISTRY_URL:-}"
REGISTRY_USERNAME="${REGISTRY_USERNAME:-}"
REGISTRY_PASSWORD="${REGISTRY_PASSWORD:-}"
REGISTRY_NAMESPACE="${REGISTRY_NAMESPACE:-}"
REGISTRY_IMAGES=("new-api" "new-api-panel" "new-api-docs")
REGISTRY_DOCKERFILES=("Dockerfile" "panel/Dockerfile" "docs-site/Dockerfile")
REGISTRY_CONTEXTS=("." "./panel" "./docs-site")

# --- 当前模式（dev/docker/k3s/k3d）---
CURRENT_MODE=""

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
        check_cmd go   || { print_warn "go 未安装，无法编译后端"; ((warnings++)); }
        check_cmd bun  || { print_warn "bun 未安装，无法构建前端"; ((warnings++)); }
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
