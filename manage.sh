#!/usr/bin/env bash
set -euo pipefail

# ============================================================
# new-api 管理脚本
# 支持 dev / docker / k3s 三种部署模式
# ============================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# --- 配置常量 ---
APP_NAME="new-api"
APP_PORT=3000
APP_BINARY="./new-api"
PID_FILE="./new-api.pid"
LOG_DIR="./logs"
COMPOSE_FILE="./docker-compose.yml"
K3S_DEPLOY_DIR="./deploy/k3s"
K3S_NAMESPACE="new-api"
HEALTH_URL="http://localhost:${APP_PORT}/api/status"
BACKUP_DIR="./backups"
VERSION_FILE="./VERSION"
DATA_DIR="./data"

# --- 当前模式（dev/docker/k3s）---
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

pause() {
    echo ""
    echo -en "${BLUE}按回车键继续...${NC}"
    read -r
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

check_dependencies() {
    local warnings=0
    if ! check_cmd docker; then
        print_warn "docker 未安装，部分功能不可用"
        ((warnings++))
    fi
    if ! docker compose version &>/dev/null 2>&1; then
        print_warn "docker compose 不可用，部分功能不可用"
        ((warnings++))
    fi
    if [[ "$CURRENT_MODE" == "dev" ]]; then
        check_cmd go   || { print_warn "go 未安装，无法编译后端"; ((warnings++)); }
        check_cmd bun  || { print_warn "bun 未安装，无法构建前端"; ((warnings++)); }
    fi
    if [[ "$CURRENT_MODE" == "k3s" ]]; then
        check_cmd kubectl || { print_warn "kubectl 未安装，k3s 模式不可用"; ((warnings++)); }
    fi
    return 0
}

detect_mode() {
    # 已通过 --mode 指定
    if [[ -n "$CURRENT_MODE" ]]; then
        return
    fi
    # 自动检测：k3s
    if check_cmd kubectl && kubectl get namespace "$K3S_NAMESPACE" &>/dev/null 2>&1; then
        CURRENT_MODE="k3s"
        return
    fi
    # 自动检测：docker（new-api 容器正在运行）
    if check_cmd docker && docker ps --format '{{.Names}}' 2>/dev/null | grep -q "^${APP_NAME}$"; then
        CURRENT_MODE="docker"
        return
    fi
    # 兜底：dev
    CURRENT_MODE="dev"
}

mode_label() {
    case "$CURRENT_MODE" in
        dev)    echo "开发模式 (Dev)" ;;
        docker) echo "Docker Compose 模式" ;;
        k3s)    echo "K3s 集群模式" ;;
        *)      echo "未知模式" ;;
    esac
}

# PLACEHOLDER_SERVICE_FUNCTIONS
