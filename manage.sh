#!/usr/bin/env bash
set -euo pipefail

# ============================================================
# new-api 管理脚本
# 支持 dev / docker / k3s / swarm 四种部署模式
# ============================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 自动加载 .env（如果存在）
if [[ -f "$SCRIPT_DIR/.env" ]]; then
    set -a
    source "$SCRIPT_DIR/.env"
    set +a
fi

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
SWARM_STACK_NAME=""
SWARM_STACK_FILE=""
HEALTH_URL="http://localhost:${APP_PORT}/api/status"
BACKUP_DIR="./backups"
VERSION_FILE="./VERSION"
DATA_DIR="./data"
EXPORT_DIR="./data/backup"
MODE_FILE="./.manage-mode"

# --- COS 镜像仓库 ---
COS_BUCKET="lingmiao-token-1362340643"
COS_IMAGES=("new-api" "new-api-panel")

# --- Registry 镜像仓库 ---
REGISTRY_URL="${REGISTRY_URL:-}"
REGISTRY_USERNAME="${REGISTRY_USERNAME:-}"
REGISTRY_PASSWORD="${REGISTRY_PASSWORD:-}"
REGISTRY_NAMESPACE="${REGISTRY_NAMESPACE:-}"
REGISTRY_IMAGES=("new-api" "new-api-panel" "new-api-docs")
REGISTRY_DOCKERFILES=("Dockerfile" "panel/Dockerfile" "docs-site/Dockerfile")
REGISTRY_CONTEXTS=("." "./panel" "./docs-site")

# --- 当前模式（dev/docker/k3s/swarm）---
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

cos_check_deps() {
    local missing=()
    check_cmd coscli || missing+=("coscli")
    check_cmd jq     || missing+=("jq")
    if (( ${#missing[@]} > 0 )); then
        print_error "缺少依赖: ${missing[*]}"
        print_info "安装方法:"
        for dep in "${missing[@]}"; do
            case "$dep" in
                coscli) print_step "coscli: https://cloud.tencent.com/document/product/436/63144" ;;
                jq)     print_step "jq: brew install jq (macOS) / apt install jq (Linux)" ;;
            esac
        done
        return 1
    fi
    return 0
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

cos_url() {
    # 生成 COS 路径: cos://bucket/image/file
    local image="$1"
    local file="${2:-}"
    if [[ -n "$file" ]]; then
        echo "cos://${COS_BUCKET}/${image}/${file}"
    else
        echo "cos://${COS_BUCKET}/${image}/"
    fi
}

cos_download_manifest() {
    local image="$1"
    local tmp_file="/tmp/${image}-manifest.json"
    if coscli cp "$(cos_url "$image" manifest.json)" "$tmp_file" 2>/dev/null; then
        echo "$tmp_file"
    else
        # 不存在则创建空 manifest
        echo '{"latest":"","versions":[]}' > "$tmp_file"
        echo "$tmp_file"
    fi
}

cos_upload_manifest() {
    local image="$1"
    local tmp_file="/tmp/${image}-manifest.json"
    coscli cp "$tmp_file" "$(cos_url "$image" manifest.json)"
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
    if [[ "$CURRENT_MODE" == "swarm" ]]; then
        if ! check_cmd docker; then
            print_warn "docker 未安装，swarm 模式不可用"
            ((warnings++))
        fi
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
        if [[ "$saved_mode" =~ ^(dev|docker|k3s|k3d|swarm)$ ]]; then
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
    # 自动检测：swarm
    if check_cmd docker && docker info --format '{{.Swarm.LocalNodeState}}' 2>/dev/null | grep -q "active"; then
        if docker stack ls 2>/dev/null | grep -q "^${SWARM_STACK_NAME} "; then
            CURRENT_MODE="swarm"
            return
        fi
        if [[ -f "$SWARM_STACK_FILE" ]]; then
            CURRENT_MODE="swarm"
            return
        fi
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
        swarm)  echo "Docker Swarm 模式" ;;
        *)      echo "未知模式" ;;
    esac
}

# PLACEHOLDER_SERVICE_FUNCTIONS

# === 服务管理 ===

ensure_dirs() {
    mkdir -p "$LOG_DIR" "$DATA_DIR/postgres" "$DATA_DIR/redis" "$BACKUP_DIR"
}

# --- dev 模式 ---
dev_install_deps() {
    print_step "安装 Go 依赖..."
    go mod download
    print_info "Go 依赖安装完成"
    print_step "安装前端依赖..."
    (cd web && bun install)
    print_info "前端依赖安装完成"
}

dev_build() {
    local version
    version=$(get_version)
    print_step "构建前端 (version: $version)..."
    (cd web && VITE_REACT_APP_VERSION="$version" bun run build)
    print_info "前端构建完成: web/dist/"
    print_step "编译后端 (version: $version)..."
    go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=${version}'" -o "$APP_NAME"
    print_info "后端编译完成: ./$APP_NAME"
}

dev_start() {
    ensure_dirs
    if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        print_warn "$APP_NAME 已在运行 (PID: $(cat "$PID_FILE"))"
        return
    fi

    # 检查必要工具
    if ! check_cmd go; then
        print_error "go 未安装，无法启动开发模式"
        return 1
    fi
    if ! check_cmd bun; then
        print_error "bun 未安装，无法启动开发模式"
        return 1
    fi

    # 安装依赖
    dev_install_deps

    # 构建前端 + 编译后端
    dev_build

    # 启动后端
    print_step "启动 $APP_NAME..."
    nohup "$APP_BINARY" --port "$APP_PORT" --log-dir "$LOG_DIR" > "$LOG_DIR/stdout.log" 2>&1 &
    echo $! > "$PID_FILE"
    sleep 1
    if kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        print_info "$APP_NAME 已启动 (PID: $(cat "$PID_FILE"))"
        print_info "访问地址: http://localhost:${APP_PORT}"
    else
        print_error "$APP_NAME 启动失败，请检查日志: $LOG_DIR/stdout.log"
        rm -f "$PID_FILE"
    fi
}

dev_start_frontend_dev() {
    if [[ -f "$FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$FRONTEND_PID_FILE")" 2>/dev/null; then
        print_warn "前端开发服务器已在运行 (PID: $(cat "$FRONTEND_PID_FILE"))"
        return
    fi
    if ! check_cmd bun; then
        print_error "bun 未安装"
        return 1
    fi
    (cd web && bun install)
    print_step "启动前端开发服务器 (Vite HMR)..."
    (cd web && nohup bun run dev > "../$LOG_DIR/frontend-dev.log" 2>&1 &
     echo $! > "../$FRONTEND_PID_FILE")
    sleep 2
    if [[ -f "$FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$FRONTEND_PID_FILE")" 2>/dev/null; then
        print_info "前端开发服务器已启动 (PID: $(cat "$FRONTEND_PID_FILE"))"
        print_info "前端热重载: http://localhost:5173"
    else
        print_error "前端开发服务器启动失败，请检查日志: $LOG_DIR/frontend-dev.log"
        rm -f "$FRONTEND_PID_FILE"
    fi
}

dev_stop_frontend_dev() {
    if [[ -f "$FRONTEND_PID_FILE" ]]; then
        local pid
        pid=$(cat "$FRONTEND_PID_FILE")
        if kill -0 "$pid" 2>/dev/null; then
            print_step "停止前端开发服务器 (PID: $pid)..."
            kill "$pid" 2>/dev/null || true
            sleep 1
            kill -9 "$pid" 2>/dev/null || true
            print_info "前端开发服务器已停止"
        fi
        rm -f "$FRONTEND_PID_FILE"
    fi
}

dev_stop() {
    if [[ -f "$PID_FILE" ]]; then
        local pid
        pid=$(cat "$PID_FILE")
        if kill -0 "$pid" 2>/dev/null; then
            print_step "停止 $APP_NAME (PID: $pid)..."
            kill "$pid"
            sleep 2
            if kill -0 "$pid" 2>/dev/null; then
                print_warn "进程未退出，强制终止..."
                kill -9 "$pid" 2>/dev/null || true
            fi
            print_info "$APP_NAME 已停止"
        else
            print_warn "PID $pid 不存在，清理 PID 文件"
        fi
        rm -f "$PID_FILE"
    else
        print_warn "$APP_NAME 未在运行（无 PID 文件）"
    fi
    dev_stop_frontend_dev
}

dev_restart() {
    dev_stop
    sleep 1
    dev_start
}

dev_status() {
    echo ""
    # 后端状态
    if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        print_info "$APP_NAME 运行中 (PID: $(cat "$PID_FILE"))"
    else
        print_warn "$APP_NAME 未运行"
    fi
    # 前端开发服务器状态
    if [[ -f "$FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$FRONTEND_PID_FILE")" 2>/dev/null; then
        print_info "前端开发服务器运行中 (PID: $(cat "$FRONTEND_PID_FILE"))"
    fi
    echo ""
    print_step "健康检查："
    if curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
        print_info "API 健康检查通过"
    else
        print_warn "API 健康检查失败"
    fi
}

# --- docker 模式 ---
docker_start() {
    ensure_dirs
    print_step "启动所有服务..."
    docker compose -f "$COMPOSE_FILE" up -d
    print_info "所有服务已启动"
}

docker_stop() {
    print_step "停止所有服务..."
    docker compose -f "$COMPOSE_FILE" down
    print_info "所有服务已停止"
}

docker_restart() {
    print_step "重启所有服务..."
    docker compose -f "$COMPOSE_FILE" restart
    print_info "所有服务已重启"
}

docker_status() {
    echo ""
    docker compose -f "$COMPOSE_FILE" ps
    echo ""
    print_step "健康检查："
    if curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
        print_info "API 健康检查通过"
    else
        print_warn "API 健康检查失败"
    fi
}

docker_exec_shell() {
    print_step "进入 $APP_NAME 容器..."
    docker exec -it "$APP_NAME" sh
}

# --- k3s 模式 ---
k3s_start() {
    ensure_dirs
    print_step "部署到 K3s 集群..."
    kubectl apply -f "$K3S_DEPLOY_DIR/"
    print_info "K3s 部署已提交"
    print_step "等待 Pod 就绪..."
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s || true
}

k3s_stop() {
    print_step "删除 K3s 部署..."
    kubectl delete -f "$K3S_DEPLOY_DIR/" --ignore-not-found
    print_info "K3s 部署已删除"
}

k3s_restart() {
    local target="${1:-}"
    if [[ -z "$target" ]]; then
        # 交互选择
        header "选择要重启的服务"
        echo "  1) new-api"
        echo "  2) panel"
        echo "  3) docs"
        echo "  4) 全部"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) target="new-api" ;;
            2) target="panel" ;;
            3) target="docs" ;;
            4) target="all" ;;
            *) print_warn "无效选择"; return ;;
        esac
    fi

    if [[ "$target" == "all" ]]; then
        for dep in new-api panel docs; do
            print_step "重启 $dep..."
            kubectl -n "$K3S_NAMESPACE" rollout restart deployment/"$dep" 2>/dev/null || print_warn "$dep 不存在，跳过"
        done
        for dep in new-api panel docs; do
            kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$dep" --timeout=120s 2>/dev/null || true
        done
    else
        print_step "重启 $target..."
        kubectl -n "$K3S_NAMESPACE" rollout restart deployment/"$target"
        kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$target" --timeout=120s || true
    fi
    print_info "重启完成"
}

k3s_status() {
    echo ""
    print_step "Pods："
    kubectl -n "$K3S_NAMESPACE" get pods -o wide
    echo ""
    print_step "Services："
    kubectl -n "$K3S_NAMESPACE" get svc
    echo ""
    print_step "Deployments："
    kubectl -n "$K3S_NAMESPACE" get deployments
}

k3s_exec_shell() {
    local pod
    pod=$(kubectl -n "$K3S_NAMESPACE" get pods -l app="$APP_NAME" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)
    if [[ -z "$pod" ]]; then
        print_error "未找到运行中的 Pod"
        return 1
    fi
    print_step "进入 Pod $pod..."
    kubectl -n "$K3S_NAMESPACE" exec -it "$pod" -- sh
}

# --- panel 镜像构建 ---
panel_build() {
    local version
    version=$(get_version)
    print_step "构建控制面板镜像 (${version})..."
    podman build -t new-api-panel:local -t "new-api-panel:${version}" ./panel
    print_info "控制面板镜像构建完成: new-api-panel:${version}"
}

# --- 文档站镜像构建 ---
docs_build() {
    print_step "构建文档站镜像..."
    podman build -t new-api-docs:local ./docs-site
    print_info "文档站镜像构建完成: new-api-docs:local"
}

# --- k3s 升级/回滚/扩缩容 ---
k3s_upgrade() {
    local image="${1:-}"
    if [[ -z "$image" ]]; then
        echo -en "${CYAN}请输入新镜像（如 new-api:v1.2.0）: ${NC}"
        read -r image
    fi
    if [[ -z "$image" ]]; then
        print_error "镜像不能为空"
        return 1
    fi
    print_step "滚动升级到 ${image}..."
    kubectl -n "$K3S_NAMESPACE" set image deployment/"$APP_NAME" "$APP_NAME=$image"
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s
    print_info "升级完成: ${image}"
}

k3s_rollback() {
    print_step "回滚到上一版本..."
    kubectl -n "$K3S_NAMESPACE" rollout undo deployment/"$APP_NAME"
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s
    print_info "回滚完成"
}

k3s_scale() {
    local replicas="${1:-}"
    if [[ -z "$replicas" ]]; then
        echo -en "${CYAN}请输入副本数: ${NC}"
        read -r replicas
    fi
    kubectl -n "$K3S_NAMESPACE" scale deployment/"$APP_NAME" --replicas="$replicas"
    print_info "已调整为 ${replicas} 副本"
}

k3s_logs() {
    local lines="${1:-100}"
    kubectl -n "$K3S_NAMESPACE" logs -l app="$APP_NAME" --tail="$lines" --timestamps
}

k3s_logs_follow() {
    kubectl -n "$K3S_NAMESPACE" logs -l app="$APP_NAME" -f --tail=100 --timestamps
}

cos_publish() {
    header "发布镜像到 COS"
    cos_check_deps || return 1
    ensure_podman_env || return 1

    local version
    version=$(get_version)
    if [[ -z "$version" || "$version" == "unknown" ]]; then
        print_error "VERSION 文件为空，请先设置版本号"
        return 1
    fi

    local platform
    platform=$(detect_platform)
    local os="${platform%-*}"
    local arch="${platform#*-}"
    local set_latest=true

    # 解析参数
    for arg in "$@"; do
        case "$arg" in
            --no-latest) set_latest=false ;;
        esac
    done

    print_info "版本: ${version} | 平台: ${platform}"
    echo ""

    for image in "${COS_IMAGES[@]}"; do
        local tar_name="${image}-${version}-${os}-${arch}.tar.gz"
        local tar_path="/tmp/${tar_name}"

        # 导出镜像
        print_step "[${image}] 导出镜像..."
        if ! podman save "${image}:local" | gzip > "$tar_path"; then
            print_error "[${image}] 导出失败，跳过"
            rm -f "$tar_path"
            continue
        fi
        local size
        size=$(du -h "$tar_path" | cut -f1 | tr -d ' ')
        print_info "[${image}] 导出完成: ${tar_name} (${size})"

        # 上传到 COS
        print_step "[${image}] 上传到 COS..."
        if ! coscli cp "$tar_path" "$(cos_url "$image" "$tar_name")"; then
            print_error "[${image}] 上传失败"
            rm -f "$tar_path"
            continue
        fi
        print_info "[${image}] 上传完成"

        # 更新 manifest
        print_step "[${image}] 更新 manifest..."
        local manifest_file
        manifest_file=$(cos_download_manifest "$image")

        # 去重：删除同版本同平台的旧条目，追加新条目
        local new_entry
        new_entry=$(jq -n \
            --arg ver "$version" \
            --arg os "$os" \
            --arg arch "$arch" \
            --arg file "$tar_name" \
            --arg date "$(date +%Y-%m-%d)" \
            --arg size "$size" \
            '{version:$ver, os:$os, arch:$arch, file:$file, date:$date, size:$size}')

        jq --arg ver "$version" --arg os "$os" --arg arch "$arch" \
            '.versions = [.versions[] | select(.version != $ver or .os != $os or .arch != $arch)]' \
            "$manifest_file" > "${manifest_file}.tmp" && mv "${manifest_file}.tmp" "$manifest_file"

        jq --argjson entry "$new_entry" \
            '.versions += [$entry]' \
            "$manifest_file" > "${manifest_file}.tmp" && mv "${manifest_file}.tmp" "$manifest_file"

        # 更新 latest
        if $set_latest; then
            jq --arg ver "$version" '.latest = $ver' \
                "$manifest_file" > "${manifest_file}.tmp" && mv "${manifest_file}.tmp" "$manifest_file"
        fi

        cos_upload_manifest "$image"
        rm -f "$tar_path"
        print_info "[${image}] 发布完成"
        echo ""
    done

    print_info "所有镜像发布完成: v${version} (${platform})"
}

cos_pull() {
    header "从 COS 拉取镜像"
    cos_check_deps || return 1

    local platform
    platform=$(detect_platform)
    local cur_os="${platform%-*}"
    local cur_arch="${platform#*-}"
    local show_all_arch=false

    for arg in "$@"; do
        case "$arg" in
            --all-arch) show_all_arch=true ;;
        esac
    done

    print_info "当前平台: ${platform}"
    echo ""

    # 收集所有镜像的版本信息
    local all_entries=()
    local entry_index=0

    for image in "${COS_IMAGES[@]}"; do
        local manifest_file
        manifest_file=$(cos_download_manifest "$image")
        local latest
        latest=$(jq -r '.latest // ""' "$manifest_file")

        # 按平台过滤
        local versions
        if $show_all_arch; then
            versions=$(jq -c '.versions[]' "$manifest_file")
        else
            versions=$(jq -c --arg os "$cur_os" --arg arch "$cur_arch" \
                '.versions[] | select(.os == $os and .arch == $arch)' "$manifest_file")
        fi

        if [[ -z "$versions" ]]; then
            print_warn "${image}: 无匹配 ${platform} 的版本"
            continue
        fi

        echo -e "  ${GREEN}${image}${NC} (latest: ${latest:-无})"
        echo "  ─────────────────────────────────"

        while IFS= read -r entry; do
            entry_index=$((entry_index + 1))
            local ver file size date entry_os entry_arch
            ver=$(echo "$entry" | jq -r '.version')
            file=$(echo "$entry" | jq -r '.file')
            size=$(echo "$entry" | jq -r '.size // "?"')
            date=$(echo "$entry" | jq -r '.date // "?"')
            entry_os=$(echo "$entry" | jq -r '.os')
            entry_arch=$(echo "$entry" | jq -r '.arch')

            local latest_mark=""
            [[ "$ver" == "$latest" ]] && latest_mark="  ★ latest"

            local arch_info=""
            $show_all_arch && arch_info=" ${entry_os}-${entry_arch}"

            printf "  %2d) %-10s%s  %-6s  %s%s\n" \
                "$entry_index" "$ver" "$arch_info" "$size" "$date" "$latest_mark"

            # 存储条目信息: image|file|version|latest
            all_entries+=("${image}|${file}|${ver}|${latest}")
        done <<< "$versions"
        echo ""
    done

    if (( entry_index == 0 )); then
        print_warn "没有找到匹配当前平台的镜像"
        return 0
    fi

    # 用户选择
    echo -en "${CYAN}请选择要导入的镜像 (多选用逗号分隔, a=全部latest): ${NC}"
    read -r selection

    local selected_indices=()
    if [[ "$selection" == "a" || "$selection" == "A" ]]; then
        # 选择所有 latest 版本
        for i in "${!all_entries[@]}"; do
            IFS='|' read -r img file ver latest <<< "${all_entries[$i]}"
            if [[ "$ver" == "$latest" ]]; then
                selected_indices+=("$i")
            fi
        done
        if (( ${#selected_indices[@]} == 0 )); then
            print_warn "没有设置 latest 的镜像"
            return 0
        fi
    else
        IFS=',' read -ra nums <<< "$selection"
        for num in "${nums[@]}"; do
            num=$(echo "$num" | tr -d ' ')
            if [[ "$num" =~ ^[0-9]+$ ]] && (( num >= 1 && num <= entry_index )); then
                selected_indices+=("$((num - 1))")
            else
                print_warn "忽略无效选择: $num"
            fi
        done
    fi

    if (( ${#selected_indices[@]} == 0 )); then
        print_info "未选择任何镜像"
        return 0
    fi

    # 下载并导入
    for idx in "${selected_indices[@]}"; do
        IFS='|' read -r image file ver latest <<< "${all_entries[$idx]}"
        local tar_path="/tmp/${file}"

        print_step "[${image}] 下载 ${file}..."
        if ! coscli cp "$(cos_url "$image" "$file")" "$tar_path"; then
            print_error "[${image}] 下载失败"
            continue
        fi

        print_step "[${image}] 导入镜像..."
        if [[ "$CURRENT_MODE" == "k3d" ]]; then
            k3d image import "$tar_path" -c "$K3D_CLUSTER_NAME"
        elif [[ "$CURRENT_MODE" == "k3s" ]] && check_cmd ctr; then
            ctr -n k8s.io image import "$tar_path"
        elif check_cmd podman; then
            podman load -i "$tar_path"
        elif check_cmd docker; then
            docker load -i "$tar_path"
        else
            print_error "未找到可用的容器运行时"
            rm -f "$tar_path"
            continue
        fi

        # 打 tag
        if check_cmd podman; then
            podman tag "${image}:${ver}" "${image}:local" 2>/dev/null || true
            [[ "$ver" == "$latest" ]] && podman tag "${image}:${ver}" "${image}:latest" 2>/dev/null || true
        elif check_cmd docker; then
            docker tag "${image}:${ver}" "${image}:local" 2>/dev/null || true
            [[ "$ver" == "$latest" ]] && docker tag "${image}:${ver}" "${image}:latest" 2>/dev/null || true
        fi

        rm -f "$tar_path"
        print_info "[${image}] 导入完成: v${ver}"
    done

    echo ""
    print_info "镜像拉取完成"
}

cos_set_latest() {
    local image="${1:-}"
    local version="${2:-}"

    if [[ -z "$image" || -z "$version" ]]; then
        print_error "用法: manage.sh set-latest <镜像名> <版本号>"
        print_info "可用镜像: ${COS_IMAGES[*]}"
        return 1
    fi

    # 验证镜像名
    local valid=false
    for img in "${COS_IMAGES[@]}"; do
        [[ "$img" == "$image" ]] && valid=true && break
    done
    if ! $valid; then
        print_error "未知镜像: ${image}"
        print_info "可用镜像: ${COS_IMAGES[*]}"
        return 1
    fi

    cos_check_deps || return 1

    print_step "获取 ${image} 的 manifest..."
    local manifest_file
    manifest_file=$(cos_download_manifest "$image")

    # 验证版本存在
    local exists
    exists=$(jq --arg ver "$version" '[.versions[] | select(.version == $ver)] | length' "$manifest_file")
    if (( exists == 0 )); then
        print_error "版本 ${version} 不存在于 ${image} 的 manifest 中"
        print_info "可用版本:"
        jq -r '.versions[] | "  \(.version) (\(.os)-\(.arch))"' "$manifest_file"
        return 1
    fi

    local old_latest
    old_latest=$(jq -r '.latest // ""' "$manifest_file")

    jq --arg ver "$version" '.latest = $ver' \
        "$manifest_file" > "${manifest_file}.tmp" && mv "${manifest_file}.tmp" "$manifest_file"

    cos_upload_manifest "$image"
    print_info "${image} latest: ${old_latest:-无} → ${version}"
}

# === Registry 镜像仓库 ===

registry_check_env() {
    local missing=()
    [[ -z "$REGISTRY_URL" ]] && missing+=("REGISTRY_URL")
    [[ -z "$REGISTRY_USERNAME" ]] && missing+=("REGISTRY_USERNAME")
    [[ -z "$REGISTRY_PASSWORD" ]] && missing+=("REGISTRY_PASSWORD")
    [[ -z "$REGISTRY_NAMESPACE" ]] && missing+=("REGISTRY_NAMESPACE")
    if [[ ${#missing[@]} -gt 0 ]]; then
        print_error "缺少环境变量: ${missing[*]}"
        print_info "请设置: export REGISTRY_URL=xxx REGISTRY_USERNAME=xxx REGISTRY_PASSWORD=xxx REGISTRY_NAMESPACE=xxx"
        return 1
    fi
}

registry_login() {
    print_step "登录镜像仓库 ${REGISTRY_URL}..."
    echo "$REGISTRY_PASSWORD" | podman login "$REGISTRY_URL" -u "$REGISTRY_USERNAME" --password-stdin
    if [[ $? -ne 0 ]]; then
        print_error "登录失败"
        return 1
    fi
    print_info "登录成功"
}

registry_detect_platform() {
    local arch
    arch=$(uname -m)
    case "$arch" in
        arm64|aarch64) echo "linux/arm64" ;;
        x86_64|amd64)  echo "linux/amd64" ;;
        *) print_error "不支持的架构: $arch"; return 1 ;;
    esac
}

registry_gen_tag() {
    local version
    version=$(get_version)
    local base="${version}-$(date +'%Y%m%d')"
    # 如果传入了平台参数且是单平台，追加架构后缀
    local platform="${1:-}"
    if [[ -n "$platform" && "$platform" != *","* ]]; then
        local arch="${platform##*/}"  # linux/arm64 → arm64
        echo "${base}-${arch}"
    else
        echo "$base"
    fi
}

registry_full_image() {
    local name="$1" tag="$2"
    echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/${name}:${tag}"
}

registry_build_push_single() {
    local name="$1" dockerfile="$2" context="$3" platform="$4" tag="$5"
    local full_image full_latest

    full_image=$(registry_full_image "$name" "$tag")
    full_latest=$(registry_full_image "$name" "latest")

    print_step "构建 ${name} (${platform})..."
    podman build \
        --platform "$platform" \
        -f "$dockerfile" \
        -t "$full_image" \
        -t "$full_latest" \
        "$context"
    if [[ $? -ne 0 ]]; then
        print_error "${name} 构建失败"
        return 1
    fi

    print_step "推送 ${full_image}..."
    podman push "$full_image"
    print_step "推送 ${full_latest}..."
    podman push "$full_latest"
    print_info "${name} 推送完成"
}

registry_build_push_multi() {
    local name="$1" dockerfile="$2" context="$3" platforms="$4" tag="$5"
    local full_image full_latest manifest_name

    full_image=$(registry_full_image "$name" "$tag")
    full_latest=$(registry_full_image "$name" "latest")
    manifest_name="localhost/${name}-manifest:${tag}"

    # 清理旧 manifest
    podman manifest rm "$manifest_name" 2>/dev/null || true

    print_step "创建 manifest: ${name}..."
    podman manifest create "$manifest_name"

    IFS=',' read -ra PLATS <<< "$platforms"
    for plat in "${PLATS[@]}"; do
        print_step "构建 ${name} (${plat})..."
        podman build \
            --platform "$plat" \
            -f "$dockerfile" \
            --manifest "$manifest_name" \
            "$context"
        if [[ $? -ne 0 ]]; then
            print_error "${name} 构建失败 (${plat})"
            return 1
        fi
    done

    print_step "推送 manifest ${full_image}..."
    podman manifest push "$manifest_name" "docker://${full_image}"
    print_step "推送 manifest ${full_latest}..."
    podman manifest push "$manifest_name" "docker://${full_latest}"

    # 清理
    podman manifest rm "$manifest_name" 2>/dev/null || true
    print_info "${name} 多平台推送完成"
}

registry_publish() {
    header "Registry 镜像构建与推送"

    registry_check_env || return 1
    registry_login || return 1

    local platform=""
    local only=""

    # 解析参数
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --platform) platform="$2"; shift ;;
            --only) only="$2"; shift ;;
            *) print_warn "未知参数: $1" ;;
        esac
        shift
    done

    # 自动检测平台
    if [[ -z "$platform" ]]; then
        platform=$(registry_detect_platform) || return 1
    fi

    local tag
    tag=$(registry_gen_tag "$platform")
    local is_multi=false
    [[ "$platform" == *","* ]] && is_multi=true

    print_info "版本标签: ${tag}"
    print_info "目标平台: ${platform}"
    print_info "仓库地址: ${REGISTRY_URL}/${REGISTRY_NAMESPACE}"
    echo ""

    local i
    for i in "${!REGISTRY_IMAGES[@]}"; do
        local name="${REGISTRY_IMAGES[$i]}"
        local dockerfile="${REGISTRY_DOCKERFILES[$i]}"
        local ctx="${REGISTRY_CONTEXTS[$i]}"

        # --only 过滤
        if [[ -n "$only" ]]; then
            case "$only" in
                new-api) [[ "$name" != "new-api" ]] && continue ;;
                panel)   [[ "$name" != "new-api-panel" ]] && continue ;;
                docs)    [[ "$name" != "new-api-docs" ]] && continue ;;
                *) print_error "无效的 --only 值: $only (可选: new-api, panel, docs)"; return 1 ;;
            esac
        fi

        if $is_multi; then
            registry_build_push_multi "$name" "$dockerfile" "$ctx" "$platform" "$tag" || return 1
        else
            registry_build_push_single "$name" "$dockerfile" "$ctx" "$platform" "$tag" || return 1
        fi
    done

    echo ""
    print_info "全部推送完成！"
    print_info "标签: ${tag} + latest"
}

registry_status() {
    header "Registry 镜像仓库状态"

    if [[ -z "$REGISTRY_URL" ]]; then
        print_warn "未配置 REGISTRY_URL 环境变量"
    else
        print_info "仓库地址:  ${REGISTRY_URL}"
        print_info "命名空间:  ${REGISTRY_NAMESPACE:-未设置}"
        print_info "用户名:    ${REGISTRY_USERNAME:-未设置}"
        print_info "密码:      ${REGISTRY_PASSWORD:+******}"
    fi

    echo ""
    print_info "本地镜像:"
    for name in "${REGISTRY_IMAGES[@]}"; do
        echo ""
        print_step "${name}:"
        podman images --format "  {{.Repository}}:{{.Tag}}  {{.Size}}  {{.Created}}" \
            --filter "reference=*${name}*" 2>/dev/null || echo "  (无)"
    done
}

# 将 .env 中的 registry 配置同步到 k8s Secret
registry_sync_secret() {
    header "同步 Registry 配置到 K8s Secret"

    registry_check_env || return 1

    local namespace="${K3S_NAMESPACE:-new-api}"
    local secret_name="new-api-secret"

    # 检查 kubectl 可用
    if ! command -v kubectl &>/dev/null; then
        print_error "kubectl 未安装"
        return 1
    fi

    # 检查集群连接
    if ! kubectl cluster-info &>/dev/null; then
        print_error "无法连接 K8s 集群"
        return 1
    fi

    # 检查 secret 是否存在
    if ! kubectl get secret "$secret_name" -n "$namespace" &>/dev/null; then
        print_error "Secret $secret_name 不存在于 $namespace 命名空间"
        return 1
    fi

    print_info "目标: $namespace/$secret_name"
    print_info "写入: REGISTRY_URL=$REGISTRY_URL"
    print_info "写入: REGISTRY_USERNAME=$REGISTRY_USERNAME"
    print_info "写入: REGISTRY_PASSWORD=******"
    print_info "写入: REGISTRY_NAMESPACE=$REGISTRY_NAMESPACE"
    echo ""

    # 用 kubectl patch 写入 base64 编码的值
    kubectl patch secret "$secret_name" -n "$namespace" --type merge -p "{
        \"data\": {
            \"registry-url\": \"$(echo -n "$REGISTRY_URL" | base64)\",
            \"registry-username\": \"$(echo -n "$REGISTRY_USERNAME" | base64)\",
            \"registry-password\": \"$(echo -n "$REGISTRY_PASSWORD" | base64)\",
            \"registry-namespace\": \"$(echo -n "$REGISTRY_NAMESPACE" | base64)\"
        }
    }"

    if [[ $? -eq 0 ]]; then
        print_info "Secret 已更新，重启 panel 以生效:"
        echo "  kubectl rollout restart deployment/panel -n $namespace"
    else
        print_error "Secret 更新失败"
        return 1
    fi
}

k3s_check_system() {
    if [[ "$(uname)" != "Linux" ]]; then
        print_error "K3s 仅支持 Linux 系统"
        return 1
    fi
    if [[ $EUID -ne 0 ]]; then
        print_error "请使用 root 或 sudo 运行"
        return 1
    fi
    local mem_mb
    mem_mb=$(free -m | awk '/Mem:/{print $2}')
    local cpu_count
    cpu_count=$(nproc)
    print_info "系统: $(uname -r) | CPU: ${cpu_count} 核 | 内存: ${mem_mb} MB"
    if (( mem_mb < 1024 )); then
        print_warn "内存不足 1GB，可能影响稳定性"
    fi
}

k3s_setup() {
    header "安装 K3s 主节点"
    k3s_check_system || return 1

    if ! confirm "开始安装 K3s 主节点？"; then
        print_info "已取消"; return
    fi

    local install_args="--disable=traefik"
    if command -v podman &>/dev/null; then
        print_info "检测到 Podman，将配置为容器运行时"
        install_args="${install_args} --container-runtime-endpoint=unix:///run/podman/podman.sock"
    fi

    print_step "下载并安装 K3s..."
    curl -sfL https://get.k3s.io | INSTALL_K3S_EXEC="server ${install_args}" sh -

    print_step "等待集群就绪..."
    local retries=30
    while (( retries > 0 )); do
        if kubectl get nodes &>/dev/null; then break; fi
        sleep 2
        (( retries-- ))
    done

    if (( retries == 0 )); then
        print_error "K3s 启动超时"
        return 1
    fi

    mkdir -p ~/.kube
    cp /etc/rancher/k3s/k3s.yaml ~/.kube/config
    chmod 600 ~/.kube/config
    print_info "K3s 主节点安装完成"

    local token master_ip
    token=$(cat /var/lib/rancher/k3s/server/node-token)
    master_ip=$(hostname -I | awk '{print $1}')

    echo ""
    print_info "加入集群信息:"
    print_step "主节点 IP: ${master_ip}"
    print_step "Token: ${token}"
    echo ""
    print_info "在工作节点上运行: ./manage.sh k3s join"
}

k3s_join() {
    header "加入 K3s 集群"
    k3s_check_system || return 1

    local master_ip token
    echo -en "${CYAN}请输入主节点 IP 地址: ${NC}"
    read -r master_ip
    echo -en "${CYAN}请输入节点 Token: ${NC}"
    read -r token

    if [[ -z "$master_ip" || -z "$token" ]]; then
        print_error "IP 和 Token 不能为空"
        return 1
    fi

    if ! confirm "确认加入集群 ${master_ip}？"; then
        print_info "已取消"; return
    fi

    print_step "加入集群中..."
    curl -sfL https://get.k3s.io | K3S_URL="https://${master_ip}:6443" K3S_TOKEN="${token}" sh -

    print_info "工作节点已加入集群"
}

k3s_traefik() {
    header "安装 Traefik Ingress"

    if ! check_cmd kubectl; then
        print_error "kubectl 未找到，请先安装 K3s"
        return 1
    fi

    if ! check_cmd helm; then
        if confirm "Helm 未安装，是否自动安装？"; then
            curl -sfL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash
        else
            print_error "需要 Helm 来安装 Traefik"
            return 1
        fi
    fi
    print_step "添加 Traefik Helm 仓库..."
    helm repo add traefik https://traefik.github.io/charts 2>/dev/null || true
    helm repo update

    print_step "安装 Traefik..."
    helm upgrade --install traefik traefik/traefik \
        --namespace kube-system \
        --set ports.web.port=80 \
        --set ports.websecure.port=443 \
        --set ingressRoute.dashboard.enabled=true \
        --set providers.kubernetesIngress.enabled=true \
        --set logs.general.level=INFO

    print_info "Traefik 安装完成"
}

k3s_deploy_app() {
    header "部署应用到 K3s 集群"

    if ! check_cmd kubectl; then
        print_error "kubectl 未找到"
        return 1
    fi
    if [[ ! -d "$K3S_DEPLOY_DIR" ]]; then
        print_error "部署目录不存在: ${K3S_DEPLOY_DIR}"
        return 1
    fi

    print_warn "请确认以下配置已修改："
    print_step "deploy/k3s/secret.yaml    — 数据库密码、JWT Secret"
    print_step "deploy/k3s/ingress.yaml   — 域名配置"
    print_step "deploy/k3s/configmap.yaml — 环境变量"
    echo ""

    if ! confirm "配置已就绪，开始部署？"; then
        print_info "已取消"; return
    fi
    local files=(namespace.yaml secret.yaml configmap.yaml postgres.yaml redis.yaml deployment.yaml service.yaml ingress.yaml hpa.yaml panel.yaml)
    for f in "${files[@]}"; do
        local filepath="${K3S_DEPLOY_DIR}/${f}"
        if [[ -f "$filepath" ]]; then
            print_step "部署 ${f}..."
            kubectl apply -f "$filepath"
        fi
    done

    print_step "等待 Pod 就绪..."
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s || true
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/panel --timeout=120s || true

    echo ""
    k3s_status
    print_info "部署完成"
}

k3s_uninstall() {
    header "卸载 K3s"

    if ! confirm "确认卸载 K3s？所有数据将丢失！"; then
        print_info "已取消"; return
    fi

    if [[ -f /usr/local/bin/k3s-uninstall.sh ]]; then
        print_step "卸载 K3s Server..."
        /usr/local/bin/k3s-uninstall.sh
    elif [[ -f /usr/local/bin/k3s-agent-uninstall.sh ]]; then
        print_step "卸载 K3s Agent..."
        /usr/local/bin/k3s-agent-uninstall.sh
    else
        print_warn "未找到 K3s 卸载脚本"
        return 1
    fi

    print_info "K3s 已卸载"
}

# === k3d 本地开发集群 ===

k3d_setup() {
    header "k3d 本地开发环境初始化"

    # 1. 检测工具
    print_step "检测必要工具..."
    local missing=()
    check_cmd k3d     || missing+=("k3d")
    check_cmd kubectl || missing+=("kubectl")

    if [[ ${#missing[@]} -gt 0 ]]; then
        print_warn "缺少工具: ${missing[*]}"
        if check_cmd brew; then
            if confirm "是否通过 Homebrew 安装？"; then
                for tool in "${missing[@]}"; do
                    print_step "安装 ${tool}..."
                    brew install "$tool"
                done
            else
                print_error "请手动安装: brew install ${missing[*]}"
                return 1
            fi
        else
            print_error "请手动安装: ${missing[*]}"
            return 1
        fi
    fi
    print_info "工具检测通过"

    # 2. 检测 Podman 环境
    print_step "检测 Podman 环境..."
    ensure_podman_env || return 1
    print_info "Podman 环境就绪"

    # 3. 创建集群
    if k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_warn "集群 ${K3D_CLUSTER_NAME} 已存在"
        if confirm "是否删除并重建？"; then
            k3d cluster delete "$K3D_CLUSTER_NAME"
        else
            print_info "跳过集群创建"
            return 0
        fi
    fi

    print_step "创建 k3d 集群: ${K3D_CLUSTER_NAME}..."
    k3d cluster create --config "$K3D_CONFIG"
    print_info "集群创建成功"

    # 4. 验证
    print_step "验证集群连接..."
    kubectl cluster-info
    echo ""
    print_info "k3d 本地开发环境初始化完成！"
    echo ""
    print_info "后续步骤:"
    print_step "构建镜像:  ./manage.sh k3d build"
    print_step "部署服务:  ./manage.sh k3d deploy"
    print_step "查看状态:  ./manage.sh k3d status"
}

k3d_build() {
    header "构建本地开发镜像"
    ensure_podman_env || return 1

    local version
    version=$(get_version)
    if [[ -z "$version" || "$version" == "unknown" ]]; then
        print_error "VERSION 文件为空，请先设置版本号"
        return 1
    fi

    print_step "构建 new-api 镜像 (v${version})..."
    podman build -f Dockerfile.k3d -t "new-api:${version}" -t "new-api:local" .
    print_info "new-api 镜像构建完成: new-api:${version}"

    print_step "构建 panel 镜像 (v${version})..."
    podman build -f Dockerfile.k3d -t "new-api-panel:${version}" -t "new-api-panel:local" ./panel
    print_info "panel 镜像构建完成: new-api-panel:${version}"
}

k3d_deploy() {
    header "部署到 k3d 集群"
    ensure_podman_env || return 1

    local version
    version=$(get_version)
    if [[ -z "$version" || "$version" == "unknown" ]]; then
        print_error "VERSION 文件为空，请先设置版本号"
        return 1
    fi

    # 检查集群是否存在
    if ! k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_error "集群 ${K3D_CLUSTER_NAME} 不存在，请先执行: ./manage.sh k3d setup"
        return 1
    fi

    # Podman 镜像无法被 k3d 直接读取，需通过 tar 中转
    local tmp_dir
    tmp_dir=$(mktemp -d)
    trap "rm -rf '$tmp_dir'" RETURN

    print_step "导出 Podman 镜像为 tar..."
    podman save "new-api:local" -o "${tmp_dir}/new-api.tar"
    podman save "new-api-panel:local" -o "${tmp_dir}/panel.tar"

    print_step "导入镜像到 k3d 集群..."
    k3d image import "${tmp_dir}/new-api.tar" "${tmp_dir}/panel.tar" -c "$K3D_CLUSTER_NAME"
    print_info "镜像导入完成"

    # Podman 镜像带 localhost/ 前缀，k8s 短名解析为 docker.io/library/
    # 需要在 k3d 节点内重 tag 以匹配 kustomize 生成的 Pod spec
    local k3d_node="k3d-${K3D_CLUSTER_NAME}-server-0"
    print_step "修正 containerd 镜像标签..."
    docker exec "$k3d_node" ctr -n k8s.io images tag "localhost/new-api:local" "docker.io/library/new-api:local" 2>/dev/null || true
    docker exec "$k3d_node" ctr -n k8s.io images tag "localhost/new-api-panel:local" "localhost/new-api-panel:0.1.0-dev" 2>/dev/null || true

    # 使用 kustomize 部署（--load-restrictor 解决跨目录引用）
    print_step "应用 Kustomize overlay..."
    kubectl kustomize "$K3D_DEPLOY_DIR" --load-restrictor=LoadRestrictionsNone | kubectl apply -f -

    # 重启 deployment 以拉取最新镜像
    print_step "重启 deployment..."
    kubectl -n "$K3S_NAMESPACE" rollout restart deployment/"$APP_NAME"
    kubectl -n "$K3S_NAMESPACE" rollout restart deployment/panel

    # 等待就绪
    print_step "等待 Pod 就绪..."
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s || true
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/panel --timeout=120s || true

    # 等待 Kuboard 就绪并自动导入集群
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/kuboard --timeout=120s || true
    k3d_kuboard_import

    echo ""
    k3d_status
    echo ""
    print_info "部署完成: v${version}"
    print_info "访问地址:"
    print_step "new-api:  http://localhost:30000"
    print_step "panel:    http://localhost:30090"
    print_step "kuboard:  http://localhost:30080"
}

# 自动将当前 k3d 集群导入 Kuboard v4
k3d_kuboard_import() {
    local kuboard_url="http://localhost:30080"
    local kuboard_user="admin"
    local kuboard_pass="Kuboard123"
    local cluster_name="k3d-dev"

    # 等待 Kuboard 就绪
    print_step "等待 Kuboard 就绪..."
    local retries=0
    while ! curl -sf "${kuboard_url}/" >/dev/null 2>&1; do
        retries=$((retries + 1))
        if [[ $retries -ge 30 ]]; then
            print_warn "Kuboard 未就绪，跳过集群导入（可稍后手动访问 ${kuboard_url} 导入）"
            return 0
        fi
        sleep 2
    done

    # 检查是否已导入
    local login_result
    login_result=$(curl -sf -X POST "${kuboard_url}/api/login.kuboard.cn/v4/login" \
        -H 'Content-Type: application/json' \
        -d "{\"username\":\"${kuboard_user}\",\"password\":\"$(echo -n "${kuboard_pass}" | base64)\"}" 2>/dev/null) || {
        print_warn "Kuboard 登录失败，跳过集群导入（默认密码可能已修改）"
        return 0
    }

    local token
    token=$(echo "$login_result" | python3 -c "import sys,json; print(json.load(sys.stdin)['data']['accessToken'])" 2>/dev/null) || {
        print_warn "无法解析 Kuboard Token，跳过集群导入"
        return 0
    }

    # 检查集群是否已存在
    local cluster_list
    cluster_list=$(curl -sf "${kuboard_url}/api/cluster.kuboard.cn/v4/cluster" \
        -H "Authorization: Bearer ${token}" 2>/dev/null)
    if echo "$cluster_list" | grep -q "\"name\":\"${cluster_name}\"" 2>/dev/null; then
        print_info "Kuboard 已导入集群 ${cluster_name}，跳过"
        return 0
    fi

    # 获取 in-cluster ServiceAccount Token
    local sa_token
    sa_token=$(kubectl exec deployment/kuboard -n "$K3S_NAMESPACE" -- \
        cat /var/run/secrets/kubernetes.io/serviceaccount/token 2>/dev/null) || {
        print_warn "无法获取 ServiceAccount Token，跳过集群导入"
        return 0
    }

    # 导入集群
    print_step "导入 k3d 集群到 Kuboard..."
    local import_result
    import_result=$(curl -sf -X POST "${kuboard_url}/api/cluster.kuboard.cn/v4/cluster" \
        -H "Content-Type: application/json" \
        -H "Authorization: Bearer ${token}" \
        -d "{
            \"apiVersion\": \"cluster.kuboard.cn/v4\",
            \"kind\": \"Cluster\",
            \"metadata\": {\"name\": \"${cluster_name}\"},
            \"spec\": {
                \"description\": \"k3d local dev cluster (auto-imported)\",
                \"importType\": \"token\",
                \"importSecretInfo\": \"${sa_token}\",
                \"apiServerUrl\": \"https://kubernetes.default.svc\",
                \"apiServerSkipVerifyHostname\": true,
                \"timeZone\": \"Asia/Shanghai\"
            },
            \"status\": {\"status\": \"unknown\"}
        }" 2>/dev/null) || {
        print_warn "集群导入请求失败"
        return 0
    }

    if echo "$import_result" | grep -q '"code":200' 2>/dev/null; then
        print_info "集群 ${cluster_name} 已成功导入 Kuboard"
    else
        print_warn "集群导入返回异常: ${import_result}"
    fi
}

k3d_status() {
    if ! k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_error "集群 ${K3D_CLUSTER_NAME} 不存在"
        return 1
    fi

    echo ""
    print_step "集群信息："
    k3d cluster list
    echo ""
    print_step "Pods："
    kubectl -n "$K3S_NAMESPACE" get pods -o wide 2>/dev/null || print_warn "namespace ${K3S_NAMESPACE} 不存在或无 Pod"
    echo ""
    print_step "Services："
    kubectl -n "$K3S_NAMESPACE" get svc 2>/dev/null || true
}

k3d_logs() {
    local target="${1:-$APP_NAME}"
    kubectl -n "$K3S_NAMESPACE" logs -l "app=${target}" --tail=100 --timestamps
}

k3d_logs_follow() {
    local target="${1:-$APP_NAME}"
    kubectl -n "$K3S_NAMESPACE" logs -l "app=${target}" -f --tail=100 --timestamps
}

k3d_stop() {
    print_step "暂停 k3d 集群..."
    k3d cluster stop "$K3D_CLUSTER_NAME"
    print_info "集群已暂停（数据保留）"
}

k3d_start() {
    print_step "恢复 k3d 集群..."
    ensure_podman_env || return 1
    k3d cluster start "$K3D_CLUSTER_NAME"
    print_info "集群已恢复"
}

k3d_destroy() {
    if confirm "确认销毁集群 ${K3D_CLUSTER_NAME}？（数据将丢失）"; then
        k3d cluster delete "$K3D_CLUSTER_NAME"
        print_info "集群已销毁"
    fi
}

# --- 统一调度 ---
do_start()   { "${CURRENT_MODE}_start"; }
do_stop()    { "${CURRENT_MODE}_stop"; }
do_restart() { "${CURRENT_MODE}_restart"; }
do_status()  { "${CURRENT_MODE}_status"; }

# PLACEHOLDER_LOG_FUNCTIONS

# === 日志管理 ===

log_tail_file() {
    local lines="${1:-100}"
    local log_file
    log_file=$(find "$LOG_DIR" -name "*.log" -type f -printf '%T@ %p\n' 2>/dev/null | sort -rn | head -1 | awk '{print $2}')
    if [[ -z "$log_file" ]]; then
        # macOS 兼容：find 不支持 -printf
        log_file=$(ls -t "$LOG_DIR"/*.log 2>/dev/null | head -1)
    fi
    if [[ -z "$log_file" ]]; then
        print_warn "未找到日志文件"
        return
    fi
    print_info "日志文件: $log_file"
    tail -n "$lines" "$log_file"
}

log_follow() {
    case "$CURRENT_MODE" in
        dev)
            local log_file
            log_file=$(ls -t "$LOG_DIR"/*.log 2>/dev/null | head -1)
            if [[ -z "$log_file" ]]; then
                print_warn "未找到日志文件"
                return
            fi
            print_info "实时跟踪: $log_file (Ctrl+C 退出)"
            tail -f "$log_file"
            ;;
        docker)
            print_info "实时跟踪 Docker 日志 (Ctrl+C 退出)"
            docker compose -f "$COMPOSE_FILE" logs -f --tail=100 "$APP_NAME"
            ;;
        k3s)
            print_info "实时跟踪 K3s 日志 (Ctrl+C 退出)"
            kubectl -n "$K3S_NAMESPACE" logs -f deployment/"$APP_NAME" --tail=100
            ;;
        swarm)
            print_info "实时跟踪 Swarm 日志 (Ctrl+C 退出)"
            docker service logs -f --tail=100 "${SWARM_STACK_NAME}_new-api"
            ;;
    esac
}

log_errors() {
    case "$CURRENT_MODE" in
        dev)
            print_info "搜索错误日志..."
            grep -i -n "error\|panic\|fatal" "$LOG_DIR"/*.log 2>/dev/null | tail -50 || print_info "未找到错误日志"
            ;;
        docker)
            print_info "搜索 Docker 错误日志..."
            docker compose -f "$COMPOSE_FILE" logs --tail=500 "$APP_NAME" 2>/dev/null | grep -i "error\|panic\|fatal" | tail -50 || print_info "未找到错误日志"
            ;;
        k3s)
            print_info "搜索 K3s 错误日志..."
            kubectl -n "$K3S_NAMESPACE" logs deployment/"$APP_NAME" --tail=500 2>/dev/null | grep -i "error\|panic\|fatal" | tail -50 || print_info "未找到错误日志"
            ;;
        swarm)
            print_info "搜索 Swarm 错误日志..."
            docker service logs --tail=500 "${SWARM_STACK_NAME}_new-api" 2>/dev/null | grep -i "error\|panic\|fatal" | tail -50 || print_info "未找到错误日志"
            ;;
    esac
}

log_search() {
    echo -en "${CYAN}输入搜索关键字: ${NC}"
    read -r keyword
    if [[ -z "$keyword" ]]; then
        print_warn "关键字不能为空"
        return
    fi
    case "$CURRENT_MODE" in
        dev)
            grep -n "$keyword" "$LOG_DIR"/*.log 2>/dev/null | tail -50 || print_info "未找到匹配内容"
            ;;
        docker)
            docker compose -f "$COMPOSE_FILE" logs --tail=1000 "$APP_NAME" 2>/dev/null | grep "$keyword" | tail -50 || print_info "未找到匹配内容"
            ;;
        k3s)
            kubectl -n "$K3S_NAMESPACE" logs deployment/"$APP_NAME" --tail=1000 2>/dev/null | grep "$keyword" | tail -50 || print_info "未找到匹配内容"
            ;;
        swarm)
            docker service logs --tail=1000 "${SWARM_STACK_NAME}_new-api" 2>/dev/null | grep "$keyword" | tail -50 || print_info "未找到匹配内容"
            ;;
    esac
}

log_recent() {
    echo -en "${CYAN}查看最近多少行 [默认 50]: ${NC}"
    read -r lines
    lines="${lines:-50}"
    case "$CURRENT_MODE" in
        dev)    log_tail_file "$lines" ;;
        docker) docker compose -f "$COMPOSE_FILE" logs --tail="$lines" "$APP_NAME" ;;
        k3s)    kubectl -n "$K3S_NAMESPACE" logs deployment/"$APP_NAME" --tail="$lines" ;;
        swarm)  docker service logs --tail="$lines" "${SWARM_STACK_NAME}_new-api" ;;
    esac
}

# PLACEHOLDER_BUILD_FUNCTIONS

# === 构建与编译 ===

build_backend() {
    if ! check_cmd go; then
        print_error "go 未安装，无法编译后端"
        return 1
    fi
    local version
    version=$(get_version)
    print_step "编译后端 (version: $version)..."
    go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=${version}'" -o "$APP_NAME"
    print_info "后端编译完成: ./$APP_NAME"
}

build_frontend() {
    if ! check_cmd bun; then
        print_error "bun 未安装，无法构建前端"
        return 1
    fi
    local version
    version=$(get_version)
    print_step "构建前端 (version: $version)..."
    (cd web && bun install && VITE_REACT_APP_VERSION="$version" bun run build)
    print_info "前端构建完成: web/dist/"
}

build_all() {
    build_frontend
    build_backend
    print_info "全量构建完成"
}

build_docker_image() {
    if ! check_cmd docker; then
        print_error "docker 未安装"
        return 1
    fi
    local version
    version=$(get_version)
    local image_tag="${APP_NAME}:local"
    local backup_keep=5

    # 备份当前镜像（如果存在）
    if docker image inspect "$image_tag" &>/dev/null; then
        local backup_tag="${APP_NAME}:local-$(date +%Y%m%d-%H%M%S)"
        print_step "备份当前镜像: ${image_tag} → ${backup_tag}"
        docker tag "$image_tag" "$backup_tag"
        print_info "备份完成: ${backup_tag}"
    else
        print_step "首次构建，跳过备份"
    fi

    # 构建新镜像
    print_step "构建 Docker 镜像: ${image_tag} (v${version})..."
    if ! docker build -t "$image_tag" .; then
        print_error "Docker 镜像构建失败"
        if [[ -n "${backup_tag:-}" ]]; then
            print_info "旧镜像备份仍在: ${backup_tag}"
        fi
        return 1
    fi

    # 清理旧备份，保留最近 N 个
    local backup_tags=()
    while IFS= read -r tag; do
        [[ -n "$tag" ]] && backup_tags+=("$tag")
    done < <(docker images --format '{{.Tag}}' "$APP_NAME" | grep '^local-' | sort)

    if (( ${#backup_tags[@]} > backup_keep )); then
        local to_remove=$(( ${#backup_tags[@]} - backup_keep ))
        print_step "清理旧备份镜像（保留最近 ${backup_keep} 个，删除 ${to_remove} 个）..."
        for (( i=0; i<to_remove; i++ )); do
            if docker rmi "${APP_NAME}:${backup_tags[$i]}" 2>/dev/null; then
                print_step "已删除: ${APP_NAME}:${backup_tags[$i]}"
            else
                print_warn "无法删除: ${APP_NAME}:${backup_tags[$i]}（可能被容器引用）"
            fi
        done
    fi

    print_info "Docker 镜像构建完成: ${image_tag}"
    print_info "运行 'docker compose up -d' 即可生效"

    # 打印回退提示
    if [[ -n "${backup_tag:-}" ]]; then
        echo ""
        print_info "回退命令: docker tag ${backup_tag} ${image_tag} && docker compose up -d ${APP_NAME}"
    fi
}

build_and_push() {
    echo -en "${CYAN}输入镜像仓库地址 (如 registry.example.com/new-api): ${NC}"
    read -r registry
    if [[ -z "$registry" ]]; then
        print_error "仓库地址不能为空"
        return 1
    fi
    local version
    version=$(get_version)
    local tag="${registry}:${version}"
    print_step "构建并推送: $tag..."
    docker build -t "$tag" -t "${registry}:latest" .
    docker push "$tag"
    docker push "${registry}:latest"
    print_info "镜像已推送: $tag"
}

# PLACEHOLDER_OPS_FUNCTIONS

# === 运维工具 ===

detect_db_type() {
    # 从 docker-compose.yml 检测数据库类型
    if docker ps --format '{{.Names}}' 2>/dev/null | grep -q "^postgres$"; then
        echo "postgres"
    elif docker ps --format '{{.Names}}' 2>/dev/null | grep -q "^mysql$"; then
        echo "mysql"
    else
        echo "unknown"
    fi
}

ops_export_db_zip() {
    mkdir -p "$EXPORT_DIR"
    local db_type
    db_type=$(detect_db_type)
    local timestamp
    timestamp=$(date +%Y%m%d_%H%M%S)
    local sql_file zip_file

    case "$db_type" in
        postgres)
            sql_file="${EXPORT_DIR}/pg_export_${timestamp}.sql"
            zip_file="${EXPORT_DIR}/pg_export_${timestamp}.sql.zip"
            print_step "正在导出 PostgreSQL 数据库..."
            docker exec postgres pg_dump -U root -d new-api > "$sql_file"
            ;;
        mysql)
            sql_file="${EXPORT_DIR}/mysql_export_${timestamp}.sql"
            zip_file="${EXPORT_DIR}/mysql_export_${timestamp}.sql.zip"
            print_step "正在导出 MySQL 数据库..."
            docker exec mysql mysqldump -uroot -p123456 new-api > "$sql_file"
            ;;
        *)
            print_error "未检测到运行中的数据库容器"
            return 1
            ;;
    esac

    print_step "正在压缩为 zip..."
    (cd "$EXPORT_DIR" && zip "$(basename "$zip_file")" "$(basename "$sql_file")" && rm "$(basename "$sql_file")")

    local size
    size=$(du -h "$zip_file" | awk '{print $1}')
    print_info "导出完成: $zip_file ($size)"
    print_info "可拷贝到 Mac 进行还原: psql -U <user> -d <db> -f <解压后的sql文件>"
}

ops_import_db_zip() {
    local zip_files=()
    while IFS= read -r f; do
        zip_files+=("$f")
    done < <(find "$EXPORT_DIR" -maxdepth 1 -name '*.zip' -type f | sort -r)

    if [[ ${#zip_files[@]} -eq 0 ]]; then
        print_error "在 $EXPORT_DIR 下未找到 zip 文件"
        return 1
    fi

    header "选择要导入的数据库备份"
    local i=1
    for f in "${zip_files[@]}"; do
        local fname size
        fname=$(basename "$f")
        size=$(du -h "$f" | awk '{print $1}')
        echo "  ${i}) ${fname}  (${size})"
        ((i++))
    done
    echo ""
    echo "  q) 取消"
    echo ""
    echo -en "${CYAN}请选择: ${NC}"
    read -r choice

    [[ "$choice" == "q" || "$choice" == "Q" ]] && return 0
    if ! [[ "$choice" =~ ^[0-9]+$ ]] || (( choice < 1 || choice > ${#zip_files[@]} )); then
        print_error "无效选择"
        return 1
    fi

    local selected="${zip_files[$((choice - 1))]}"
    print_info "已选择: $(basename "$selected")"

    # 自动检测运行中的 PostgreSQL 容器
    local pg_containers=()
    while IFS= read -r line; do
        [[ -n "$line" ]] && pg_containers+=("$line")
    done < <(docker ps --format '{{.Names}} {{.Image}}' 2>/dev/null | grep -i 'postgres' | awk '{print $1}')

    if [[ ${#pg_containers[@]} -eq 0 ]]; then
        print_error "未检测到运行中的 PostgreSQL 容器"
        return 1
    fi

    local pg_container
    if [[ ${#pg_containers[@]} -eq 1 ]]; then
        pg_container="${pg_containers[0]}"
        print_info "检测到 PG 容器: ${pg_container}"
    else
        echo ""
        echo -e "${CYAN}检测到多个 PG 容器，请选择:${NC}"
        local j=1
        for c in "${pg_containers[@]}"; do
            local img
            img=$(docker inspect --format '{{.Config.Image}}' "$c" 2>/dev/null)
            echo "  ${j}) ${c}  (${img})"
            ((j++))
        done
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r pg_choice
        if ! [[ "$pg_choice" =~ ^[0-9]+$ ]] || (( pg_choice < 1 || pg_choice > ${#pg_containers[@]} )); then
            print_error "无效选择"
            return 1
        fi
        pg_container="${pg_containers[$((pg_choice - 1))]}"
    fi

    local pg_user="${IMPORT_PG_USER:-root}"
    local pg_db="${IMPORT_PG_DB:-new-api}"

    echo ""
    print_info "目标: docker exec ${pg_container} psql -U ${pg_user} -d ${pg_db}"
    print_warn "将先删除再重建目标数据库，所有现有数据会丢失"
    if ! confirm "确认导入？"; then
        print_info "已取消"
        return 0
    fi

    # 删除并重建目标数据库
    print_step "正在重建数据库 ${pg_db}..."
    docker exec "${pg_container}" psql -U "$pg_user" -d postgres \
        -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='${pg_db}' AND pid <> pg_backend_pid();" --quiet 2>/dev/null
    docker exec "${pg_container}" dropdb -U "$pg_user" --if-exists "$pg_db"
    docker exec "${pg_container}" createdb -U "$pg_user" "$pg_db"

    # 解压到临时目录
    local tmp_dir
    tmp_dir=$(mktemp -d)
    trap "rm -rf '$tmp_dir'" RETURN

    print_step "正在解压 $(basename "$selected")..."
    unzip -q "$selected" -d "$tmp_dir"

    local sql_file
    sql_file=$(find "$tmp_dir" -name '*.sql' -type f | head -1)
    if [[ -z "$sql_file" ]]; then
        print_error "zip 中未找到 .sql 文件"
        return 1
    fi

    # 拷贝 sql 文件到容器内并执行
    local container_sql="/tmp/import_$(date +%s).sql"
    print_step "正在拷贝 SQL 到容器..."
    docker cp "$sql_file" "${pg_container}:${container_sql}"

    print_step "正在导入到 ${pg_db}..."
    docker exec "${pg_container}" psql -U "$pg_user" -d "$pg_db" \
        -f "$container_sql" --quiet --set ON_ERROR_STOP=1 2>&1 | tail -5
    local rc=${PIPESTATUS[0]}

    # 清理容器内临时文件
    docker exec "${pg_container}" rm -f "$container_sql" 2>/dev/null

    if [[ $rc -eq 0 ]]; then
        print_info "导入完成！"
    else
        print_error "导入过程中出现错误，请检查上方输出"
        return 1
    fi
}

ops_backup_db() {
    ensure_dirs
    local db_type
    db_type=$(detect_db_type)
    local timestamp
    timestamp=$(date +%Y%m%d_%H%M%S)
    local backup_file

    case "$db_type" in
        postgres)
            backup_file="${BACKUP_DIR}/pg_backup_${timestamp}.sql"
            print_step "备份 PostgreSQL 到 $backup_file..."
            docker exec postgres pg_dump -U root -d new-api > "$backup_file"
            ;;
        mysql)
            backup_file="${BACKUP_DIR}/mysql_backup_${timestamp}.sql"
            print_step "备份 MySQL 到 $backup_file..."
            docker exec mysql mysqldump -uroot -p123456 new-api > "$backup_file"
            ;;
        *)
            print_error "未检测到运行中的数据库容器"
            return 1
            ;;
    esac
    local size
    size=$(du -h "$backup_file" | awk '{print $1}')
    print_info "备份完成: $backup_file ($size)"
}

ops_restore_db() {
    local backups
    backups=$(ls -t "$BACKUP_DIR"/*.sql 2>/dev/null)
    if [[ -z "$backups" ]]; then
        print_warn "未找到备份文件"
        return
    fi
    echo ""
    print_info "可用备份文件："
    local i=1
    local files=()
    while IFS= read -r f; do
        local size
        size=$(du -h "$f" | awk '{print $1}')
        echo "  $i) $(basename "$f") ($size)"
        files+=("$f")
        ((i++))
    done <<< "$backups"
    echo ""
    echo -en "${CYAN}选择备份文件编号: ${NC}"
    read -r choice
    if [[ -z "$choice" ]] || [[ "$choice" -lt 1 ]] || [[ "$choice" -gt ${#files[@]} ]]; then
        print_error "无效选择"
        return 1
    fi
    local selected="${files[$((choice-1))]}"
    if ! confirm "确认从 $(basename "$selected") 恢复数据库？此操作将覆盖现有数据！"; then
        print_warn "已取消"
        return
    fi
    local db_type
    db_type=$(detect_db_type)
    case "$db_type" in
        postgres)
            print_step "恢复 PostgreSQL..."
            docker exec -i postgres psql -U root -d new-api < "$selected"
            ;;
        mysql)
            print_step "恢复 MySQL..."
            docker exec -i mysql mysql -uroot -p123456 new-api < "$selected"
            ;;
        *)
            print_error "未检测到运行中的数据库容器"
            return 1
            ;;
    esac
    print_info "数据库恢复完成"
}

ops_clean_logs() {
    echo -en "${CYAN}清理多少天前的日志？[默认 7]: ${NC}"
    read -r days
    days="${days:-7}"
    local count
    count=$(find "$LOG_DIR" -name "*.log" -mtime +"$days" 2>/dev/null | wc -l | tr -d ' ')
    if [[ "$count" -eq 0 ]]; then
        print_info "没有 ${days} 天前的日志文件"
        return
    fi
    print_info "找到 $count 个日志文件"
    if confirm "确认删除？"; then
        find "$LOG_DIR" -name "*.log" -mtime +"$days" -delete
        print_info "已清理 $count 个日志文件"
    fi
}

ops_disk_usage() {
    echo ""
    print_step "磁盘总览："
    df -h . | head -2
    echo ""
    print_step "项目目录大小："
    du -sh "$DATA_DIR" "$LOG_DIR" "$BACKUP_DIR" 2>/dev/null || true
    echo ""
    if check_cmd docker; then
        print_step "Docker 磁盘使用："
        docker system df 2>/dev/null || true
    fi
}

ops_health_check() {
    echo ""
    print_step "API 健康检查..."
    local response
    if response=$(curl -sf "$HEALTH_URL" 2>/dev/null); then
        print_info "API 响应正常："
        echo "$response" | python3 -m json.tool 2>/dev/null || echo "$response"
    else
        print_error "API 无响应"
    fi
    echo ""
    print_step "端口检查..."
    if command -v lsof &>/dev/null; then
        lsof -i :"$APP_PORT" 2>/dev/null || print_warn "端口 $APP_PORT 未被监听"
    elif command -v ss &>/dev/null; then
        ss -tlnp | grep ":$APP_PORT" || print_warn "端口 $APP_PORT 未被监听"
    fi
}

ops_clean_dangling_images() {
    local runtime=""
    if check_cmd podman 2>/dev/null; then
        runtime="podman"
    elif check_cmd docker 2>/dev/null; then
        runtime="docker"
    fi

    if [[ -z "$runtime" ]]; then
        print_error "未找到 docker 或 podman"
        return 1
    fi

    print_info "使用 $runtime 清理虚悬镜像"
    local images
    images=$($runtime images -f "dangling=true" -q 2>/dev/null)
    if [[ -z "$images" ]]; then
        print_info "没有虚悬镜像"
    else
        local count
        count=$(echo "$images" | wc -l | tr -d ' ')
        echo ""
        print_info "发现 $count 个虚悬镜像："
        $runtime images -f "dangling=true" --format "  {{.ID}}  {{.Size}}  (created {{.CreatedSince}})"
        echo ""
        if confirm "确认删除这些虚悬镜像？"; then
            $runtime image prune -f
            print_info "虚悬镜像已清理"
        else
            print_info "已取消"
        fi
    fi

    # k3s/k3d 节点：用 crictl 清理
    if check_cmd crictl 2>/dev/null; then
        echo ""
        print_info "使用 crictl 清理未使用的容器镜像"
        crictl rmi --prune 2>/dev/null && print_info "crictl 清理完成" || print_warn "crictl 清理跳过"
    fi
}

ops_show_config() {
    echo ""
    print_info "当前配置："
    echo "  模式:       $(mode_label)"
    echo "  版本:       $(get_version)"
    echo "  端口:       $APP_PORT"
    echo "  日志目录:   $LOG_DIR"
    echo "  数据目录:   $DATA_DIR"
    echo "  备份目录:   $BACKUP_DIR"
    echo "  Compose:    $COMPOSE_FILE"
    echo "  K3s 目录:   $K3S_DEPLOY_DIR"
    echo ""
    if [[ "$CURRENT_MODE" == "docker" ]]; then
        print_step "Docker Compose 环境变量："
        docker compose -f "$COMPOSE_FILE" config 2>/dev/null | grep -A 20 "environment:" | head -25 || true
    fi
}

# === 菜单系统 ===

menu_cluster() {
    while true; do
        if [[ "$CURRENT_MODE" == "k3d" ]]; then
            header "k3d 集群管理"
            echo "  1) 初始化集群 (setup)"
            echo "  2) 构建镜像 (build)"
            echo "  3) 部署应用 (deploy)"
            echo "  4) 发布镜像到 COS (publish)"
            echo "  5) 从 COS 拉取镜像 (pull)"
            echo "  6) 查看状态 (status)"
            echo "  7) 查看日志 (logs)"
            echo "  8) 暂停集群 (stop)"
            echo "  9) 恢复集群 (start)"
            echo "  k) 导入集群到 Kuboard (kuboard)"
            echo "  d) 销毁集群 (destroy)"
        elif [[ "$CURRENT_MODE" == "k3s" ]]; then
            header "K3s 集群管理"
            if [[ "$(uname)" != "Linux" ]]; then
                print_warn "当前为 macOS，K3s 安装/加入/卸载仅限 Linux 服务器"
                print_info "本地开发请切换到 k3d 模式: 主菜单 → 切换模式 → k3d"
                echo ""
            fi
            echo "  1) 安装主节点 (setup) [仅 Linux]"
            echo "  2) 加入工作节点 (join) [仅 Linux]"
            echo "  3) 安装 Traefik (traefik)"
            echo "  4) 部署应用 (deploy)"
            echo "  5) 查看状态 (status)"
            echo "  6) 滚动升级 (upgrade)"
            echo "  7) 回滚 (rollback)"
            echo "  8) 扩缩容 (scale)"
            echo "  9) 发布镜像到 COS (publish)"
            echo "  a) 从 COS 拉取镜像 (pull)"
            echo "  b) 设置 latest 版本 (set-latest)"
            echo "  u) 卸载 K3s (uninstall) [仅 Linux]"
        else
            print_warn "集群管理仅在 k3s/k3d 模式下可用，当前模式: $(mode_label)"
            print_info "请先切换模式: 主菜单 → 切换模式 → K3s/k3d"
            pause
            return
        fi
        echo ""
        echo "  q) 返回上级"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice

        if [[ "$CURRENT_MODE" == "k3d" ]]; then
            case "$choice" in
                1) k3d_setup; pause ;;
                2) k3d_build; pause ;;
                3) k3d_deploy; pause ;;
                4) cos_publish; pause ;;
                5) cos_pull; pause ;;
                6) k3d_status; pause ;;
                7) k3d_logs; pause ;;
                8) k3d_stop; pause ;;
                9) k3d_start; pause ;;
                k|K) k3d_kuboard_import; pause ;;
                d|D) k3d_destroy; pause ;;
                q|Q) return ;;
                *) print_warn "无效选择" ;;
            esac
        elif [[ "$CURRENT_MODE" == "k3s" ]]; then
            case "$choice" in
                1) k3s_setup; pause ;;
                2) k3s_join; pause ;;
                3) k3s_traefik; pause ;;
                4) k3s_deploy_app; pause ;;
                5) k3s_status; pause ;;
                6) k3s_upgrade; pause ;;
                7) k3s_rollback; pause ;;
                8) k3s_scale; pause ;;
                9) cos_publish; pause ;;
                a|A) cos_pull; pause ;;
                b|B) cos_set_latest; pause ;;
                u|U) k3s_uninstall; pause ;;
                q|Q) return ;;
                *) print_warn "无效选择" ;;
            esac
        fi
    done
}

menu_service() {
    while true; do
        header "服务管理 [$(mode_label)]"
        echo "  1) 启动服务"
        echo "  2) 停止服务"
        echo "  3) 重启服务"
        echo "  4) 查看状态"
        if [[ "$CURRENT_MODE" == "dev" ]]; then
            echo "  5) 安装依赖 (Go + Bun)"
            echo "  6) 仅编译 (前端 + 后端)"
            echo "  7) 启动前端热重载 (Vite HMR)"
            echo "  8) 停止前端热重载"
        fi
        if [[ "$CURRENT_MODE" == "docker" ]]; then
            echo "  5) 进入容器 Shell"
        fi
        if [[ "$CURRENT_MODE" == "k3s" ]]; then
            echo "  5) 进入 Pod Shell"
        fi
        echo ""
        echo "  q) 返回上级"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) do_start; pause ;;
            2) do_stop; pause ;;
            3) do_restart; pause ;;
            4) do_status; pause ;;
            5)
                case "$CURRENT_MODE" in
                    dev) dev_install_deps; pause ;;
                    docker) docker_exec_shell ;;
                    k3s) k3s_exec_shell ;;
                esac
                ;;
            6)
                if [[ "$CURRENT_MODE" == "dev" ]]; then
                    dev_build; pause
                fi
                ;;
            7)
                if [[ "$CURRENT_MODE" == "dev" ]]; then
                    dev_start_frontend_dev; pause
                fi
                ;;
            8)
                if [[ "$CURRENT_MODE" == "dev" ]]; then
                    dev_stop_frontend_dev; pause
                fi
                ;;
            q|Q) return ;;
            *) print_warn "无效选择" ;;
        esac
    done
}

menu_logs() {
    while true; do
        header "日志管理 [$(mode_label)]"
        echo "  1) 实时跟踪日志"
        echo "  2) 查看错误日志"
        echo "  3) 按关键字搜索"
        echo "  4) 查看最近 N 行"
        echo ""
        echo "  q) 返回上级"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) log_follow ;;
            2) log_errors; pause ;;
            3) log_search; pause ;;
            4) log_recent; pause ;;
            q|Q) return ;;
            *) print_warn "无效选择" ;;
        esac
    done
}

menu_build() {
    while true; do
        header "构建与编译"
        echo "  1) 编译后端 (Go)"
        echo "  2) 构建前端 (Bun)"
        echo "  3) 全量构建 (前端 + 后端)"
        echo "  4) 构建 Docker 镜像"
        echo "  5) 构建并推送镜像"
        echo ""
        echo "  q) 返回上级"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) build_backend; pause ;;
            2) build_frontend; pause ;;
            3) build_all; pause ;;
            4) build_docker_image; pause ;;
            5) build_and_push; pause ;;
            q|Q) return ;;
            *) print_warn "无效选择" ;;
        esac
    done
}

menu_ops() {
    while true; do
        header "运维工具 [$(mode_label)]"
        echo "  1) 数据库备份"
        echo "  2) 数据库恢复"
        echo "  3) 导出数据库(zip，用于迁移/调试)"
        echo "  4) 导入数据库(从zip恢复到本机PG)"
        echo "  5) 清理日志"
        echo "  6) 磁盘空间检查"
        echo "  7) 健康检查"
        echo "  8) 查看配置"
        echo "  9) 清理虚悬镜像 (Docker)"
        echo ""
        echo "  q) 返回上级"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) ops_backup_db; pause ;;
            2) ops_restore_db; pause ;;
            3) ops_export_db_zip; pause ;;
            4) ops_import_db_zip; pause ;;
            5) ops_clean_logs; pause ;;
            6) ops_disk_usage; pause ;;
            7) ops_health_check; pause ;;
            8) ops_show_config; pause ;;
            9) ops_clean_dangling_images; pause ;;
            q|Q) return ;;
            *) print_warn "无效选择" ;;
        esac
    done
}

switch_mode() {
    header "切换模式"
    echo "  当前模式: $(mode_label)"
    echo ""
    echo "  1) 开发模式 (Dev)"
    echo "  2) Docker Compose 模式"
    echo "  3) K3s 集群模式"
    echo "  4) k3d 本地开发模式"
    echo "  5) Docker Swarm 模式"
    echo ""
    echo -en "${CYAN}请选择: ${NC}"
    read -r choice
    case "$choice" in
        1) CURRENT_MODE="dev" ;;
        2) CURRENT_MODE="docker" ;;
        3) CURRENT_MODE="k3s" ;;
        4) CURRENT_MODE="k3d" ;;
        5) CURRENT_MODE="swarm" ;;
        *) print_warn "无效选择"; return ;;
    esac
    check_dependencies
    echo "$CURRENT_MODE" > "$MODE_FILE"
    print_info "已切换到: $(mode_label)（已保存，下次启动将自动使用此模式）"
}

menu_registry() {
    while true; do
        header "镜像仓库管理"
        echo "  1) 查看仓库状态"
        echo "  2) 构建并推送镜像"
        echo "  3) 同步配置到 K8s Secret"
        echo "  4) 清理虚悬镜像"
        echo ""
        echo "  q) 返回上级"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) registry_status; pause ;;
            2) registry_publish; pause ;;
            3) registry_sync_secret; pause ;;
            4) ops_clean_dangling_images; pause ;;
            q|Q) return ;;
            *) print_warn "无效选择" ;;
        esac
    done
}

show_main_menu() {
    while true; do
        header "$APP_NAME 管理工具 v$(get_version) [$(mode_label)]"
        echo "  1) 服务管理"
        echo "  2) 日志管理"
        echo "  3) 构建与编译"
        echo "  4) 运维工具"
        echo "  5) 集群管理 (k3s/k3d)"
        echo "  6) 镜像仓库管理"
        echo "  7) 切换模式"
        echo ""
        echo "  0) 退出"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) menu_service ;;
            2) menu_logs ;;
            3) menu_build ;;
            4) menu_ops ;;
            5) menu_cluster ;;
            6) menu_registry ;;
            7) switch_mode ;;
            0) echo ""; print_info "再见！"; exit 0 ;;
            *) print_warn "无效选择" ;;
        esac
    done
}

# === 命令行参数解析 ===

parse_args() {
    local cmd=""
    local extra_args=()

    while [[ $# -gt 0 ]]; do
        case "$1" in
            --mode=*)
                CURRENT_MODE="${1#*=}"
                if [[ ! "$CURRENT_MODE" =~ ^(dev|docker|k3s|k3d|swarm)$ ]]; then
                    print_error "无效模式: $CURRENT_MODE (可选: dev, docker, k3s, k3d, swarm)"
                    exit 1
                fi
                ;;
            start|stop|restart|status|logs|build|backup|export|health|publish|pull|set-latest|upgrade|rollback|scale|k3d|k3s|registry)
                cmd="$1"
                ;;
            *)
                extra_args+=("$1")
                ;;
        esac
        shift
    done

    # 检测模式
    detect_mode
    check_dependencies

    # 无命令 → 进入交互菜单
    if [[ -z "$cmd" ]]; then
        show_main_menu
        return
    fi

    # 执行命令
    case "$cmd" in
        start)   do_start ;;
        stop)    do_stop ;;
        restart) do_restart ;;
        status)  do_status ;;
        logs)
            local follow=false
            local lines=100
            for arg in "${extra_args[@]}"; do
                case "$arg" in
                    -f|--follow) follow=true ;;
                    -n) ;; # 下一个参数是行数
                    [0-9]*) lines="$arg" ;;
                esac
            done
            if $follow; then
                log_follow
            else
                log_recent <<< "$lines"
            fi
            ;;
        build)
            local target="${extra_args[0]:-all}"
            case "$target" in
                backend)  build_backend ;;
                frontend) build_frontend ;;
                all)      build_all ;;
                docker)   build_docker_image ;;
                panel)    panel_build ;;
                docs)     docs_build ;;
                *) print_error "无效构建目标: $target (可选: backend, frontend, all, docker, panel, docs)"; exit 1 ;;
            esac
            ;;
        backup) ops_backup_db ;;
        export) ops_export_db_zip ;;
        import) ops_import_db_zip ;;
        health) ops_health_check ;;
        publish) cos_publish "${extra_args[@]}" ;;
        pull) cos_pull "${extra_args[@]}" ;;
        set-latest) cos_set_latest "${extra_args[@]}" ;;
        upgrade) k3s_upgrade "${extra_args[0]:-}" ;;
        rollback) k3s_rollback ;;
        scale) k3s_scale "${extra_args[0]:-}" ;;
        k3d)
            local subcmd="${extra_args[0]:-}"
            case "$subcmd" in
                setup)   k3d_setup ;;
                build)   k3d_build ;;
                deploy)  k3d_deploy ;;
                publish) cos_publish ;;
                pull)    cos_pull "${extra_args[@]:1}" ;;
                status)  k3d_status ;;
                logs)    k3d_logs "${extra_args[1]:-}" ;;
                stop)    k3d_stop ;;
                start)   k3d_start ;;
                destroy) k3d_destroy ;;
                kuboard) k3d_kuboard_import ;;
                *)
                    echo "用法: manage.sh k3d <command>"
                    echo ""
                    echo "可用命令:"
                    echo "  setup    一键初始化 k3d 本地开发环境"
                    echo "  build    构建本地开发镜像"
                    echo "  deploy   部署到 k3d 集群"
                    echo "  kuboard  导入集群到 Kuboard"
                    echo "  publish  发布镜像到 COS"
                    echo "  pull     从 COS 拉取镜像"
                    echo "  status   查看集群状态"
                    echo "  logs     查看 Pod 日志"
                    echo "  stop     暂停集群"
                    echo "  start    恢复集群"
                    echo "  destroy  销毁集群"
                    ;;
            esac
            ;;
        k3s)
            local subcmd="${extra_args[0]:-}"
            case "$subcmd" in
                setup)     k3s_setup ;;
                join)      k3s_join ;;
                traefik)   k3s_traefik ;;
                deploy)    k3s_deploy_app ;;
                status)    k3s_status ;;
                logs)      k3s_logs "${extra_args[1]:-100}" ;;
                upgrade)   k3s_upgrade "${extra_args[1]:-}" ;;
                rollback)  k3s_rollback ;;
                scale)     k3s_scale "${extra_args[1]:-}" ;;
                publish)   cos_publish ;;
                pull)        cos_pull "${extra_args[@]:1}" ;;
                set-latest)  cos_set_latest "${extra_args[@]:1}" ;;
                uninstall) k3s_uninstall ;;
                *)
                    echo "用法: manage.sh k3s <command>"
                    echo ""
                    echo "可用命令:"
                    echo "  setup      安装 K3s 主节点"
                    echo "  join       加入集群（工作节点）"
                    echo "  traefik    安装 Traefik Ingress"
                    echo "  deploy     部署应用到集群"
                    echo "  status     查看集群状态"
                    echo "  logs       查看 Pod 日志"
                    echo "  upgrade    滚动升级"
                    echo "  rollback   回滚到上一版本"
                    echo "  scale      扩缩容"
                    echo "  publish    发布镜像到 COS"
                    echo "  pull       从 COS 拉取镜像"
                    echo "  set-latest 设置 latest 版本"
                    echo "  uninstall  卸载 K3s"
                    ;;
            esac
            ;;
        registry)
            local subcmd="${extra_args[0]:-}"
            case "$subcmd" in
                publish) registry_publish "${extra_args[@]:1}" ;;
                status)  registry_status ;;
                sync-secret) registry_sync_secret ;;
                clean) ops_clean_dangling_images ;;
                *)
                    echo "用法: manage.sh registry <command>"
                    echo ""
                    echo "可用命令:"
                    echo "  publish      构建并推送镜像到仓库"
                    echo "  status       查看仓库配置和本地镜像"
                    echo "  sync-secret  将 .env 中的 registry 配置写入 K8s Secret"
                    echo "  clean        清理虚悬镜像"
                    echo ""
                    echo "选项:"
                    echo "  --platform linux/amd64,linux/arm64  指定目标平台（默认自动检测）"
                    echo "  --only new-api|panel|docs           只构建指定镜像"
                    echo ""
                    echo "环境变量:"
                    echo "  REGISTRY_URL        仓库地址"
                    echo "  REGISTRY_USERNAME   用户名"
                    echo "  REGISTRY_PASSWORD   密码"
                    echo "  REGISTRY_NAMESPACE  命名空间"
                    ;;
            esac
            ;;
    esac
}

# === 入口 ===
parse_args "$@"