#!/usr/bin/env bash
# K3s 集群安装与初始化 — 交互式脚本
set -euo pipefail

# ╔══════════════════════════════════════╗
# ║           颜色与样式                  ║
# ╚══════════════════════════════════════╝
RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'
CYAN='\033[0;36m'; BLUE='\033[0;34m'; MAGENTA='\033[0;35m'
BOLD='\033[1m'; DIM='\033[2m'; NC='\033[0m'

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
K3S_DEPLOY_DIR="${SCRIPT_DIR}/deploy/k3s"
K3S_VERSION="${K3S_VERSION:-}"
K3S_NAMESPACE="new-api"

# --- 输出工具 ---
print_step()  { echo -e "  ${CYAN}▸${NC} $1"; }
print_info()  { echo -e "  ${GREEN}✓${NC} $1"; }
print_warn()  { echo -e "  ${YELLOW}⚠${NC} $1"; }
print_error() { echo -e "  ${RED}✗${NC} $1"; }

# 标题框
print_banner() {
    local title="$1"
    local width=50
    local pad=$(( (width - ${#title} - 2) / 2 ))
    echo ""
    echo -e "${BLUE}╔$(printf '═%.0s' $(seq 1 $width))╗${NC}"
    echo -e "${BLUE}║${NC}$(printf ' %.0s' $(seq 1 $pad))${BOLD}${CYAN}${title}${NC}$(printf ' %.0s' $(seq 1 $((width - pad - ${#title}))))${BLUE}║${NC}"
    echo -e "${BLUE}╚$(printf '═%.0s' $(seq 1 $width))╝${NC}"
    echo ""
}

# 分隔线
print_divider() {
    echo -e "  ${DIM}$(printf '─%.0s' $(seq 1 46))${NC}"
}

# 进度条
progress_bar() {
    local current=$1 total=$2 label="${3:-}"
    local width=30
    local pct=$(( current * 100 / total ))
    local filled=$(( current * width / total ))
    local empty=$(( width - filled ))
    local bar="${GREEN}$(printf '█%.0s' $(seq 1 $filled 2>/dev/null) 2>/dev/null)${DIM}$(printf '░%.0s' $(seq 1 $empty 2>/dev/null) 2>/dev/null)${NC}"
    printf "\r  ${bar} ${BOLD}%3d%%${NC} ${DIM}%s${NC}" "$pct" "$label"
    if (( current == total )); then echo ""; fi
}

# 旋转等待动画
spinner() {
    local pid=$1 msg="${2:-等待中...}"
    local frames=('⠋' '⠙' '⠹' '⠸' '⠼' '⠴' '⠦' '⠧' '⠇' '⠏')
    local i=0
    while kill -0 "$pid" 2>/dev/null; do
        printf "\r  ${CYAN}${frames[$i]}${NC} ${msg}"
        i=$(( (i + 1) % ${#frames[@]} ))
        sleep 0.1
    done
    printf "\r  ${GREEN}✓${NC} ${msg}\n"
}

# 确认提示
confirm() {
    local msg="${1:-确认继续？}"
    echo -en "  ${YELLOW}?${NC} ${msg} ${DIM}[y/N]${NC} "
    read -r ans
    [[ "$ans" =~ ^[yY]$ ]]
}

# 输入提示
ask_input() {
    local prompt="$1" default="${2:-}"
    if [[ -n "$default" ]]; then
        echo -en "  ${CYAN}?${NC} ${prompt} ${DIM}[${default}]${NC}: "
    else
        echo -en "  ${CYAN}?${NC} ${prompt}: "
    fi
    read -r ans
    echo "${ans:-$default}"
}

# 菜单选择
select_menu() {
    local title="$1"
    shift
    local options=("$@")
    local selected=0
    local count=${#options[@]}

    # 隐藏光标
    tput civis 2>/dev/null || true

    while true; do
        # 清除菜单区域
        for (( i=0; i<count+2; i++ )); do
            echo -en "\033[2K"
            if (( i < count+1 )); then echo -en "\033[1A"; fi
        done
        echo -en "\r"

        # 绘制菜单
        echo -e "  ${BOLD}${title}${NC}"
        echo ""
        for (( i=0; i<count; i++ )); do
            if (( i == selected )); then
                echo -e "  ${CYAN}❯${NC} ${BOLD}${options[$i]}${NC}"
            else
                echo -e "    ${DIM}${options[$i]}${NC}"
            fi
        done

        # 读取按键
        read -rsn1 key
        case "$key" in
            A|k) (( selected = (selected - 1 + count) % count )) ;;  # 上
            B|j) (( selected = (selected + 1) % count )) ;;          # 下
            '') break ;;  # Enter
        esac
    done

    # 恢复光标
    tput cnorm 2>/dev/null || true
    return $selected
}

# ╔══════════════════════════════════════╗
# ║           系统检查                    ║
# ╚══════════════════════════════════════╝
check_system() {
    print_banner "系统环境检查"

    local checks=0 total=4

    # OS
    checks=$((checks+1)); progress_bar $checks $total "检查操作系统"
    if [[ "$(uname)" != "Linux" ]]; then
        echo ""
        print_error "K3s 仅支持 Linux 系统"
        exit 1
    fi

    # Root
    checks=$((checks+1)); progress_bar $checks $total "检查权限"
    if [[ $EUID -ne 0 ]]; then
        echo ""
        print_error "请使用 root 或 sudo 运行"
        exit 1
    fi

    # 内存
    checks=$((checks+1)); progress_bar $checks $total "检查内存"
    local mem_mb
    mem_mb=$(free -m | awk '/Mem:/{print $2}')

    # CPU
    checks=$((checks+1)); progress_bar $checks $total "检查 CPU"
    local cpu_count
    cpu_count=$(nproc)

    echo ""
    echo -e "  ${BOLD}系统信息${NC}"
    print_divider
    echo -e "  内核    $(uname -r)"
    echo -e "  CPU     ${cpu_count} 核 $(( mem_mb < 2048 )) && echo -e '${YELLOW}⚠${NC}' || true"
    echo -e "  内存    ${mem_mb} MB"
    echo -e "  Podman  $(command -v podman &>/dev/null && podman --version 2>/dev/null | awk '{print $NF}' || echo '未安装')"
    echo -e "  kubectl $(command -v kubectl &>/dev/null && kubectl version --client --short 2>/dev/null | awk '{print $NF}' || echo '未安装')"
    print_divider
    echo ""

    if (( mem_mb < 1024 )); then
        print_warn "内存不足 1GB，可能影响稳定性"
    fi
    if (( cpu_count < 2 )); then
        print_warn "CPU 不足 2 核，建议升级"
    fi
}

# ╔══════════════════════════════════════╗
# ║         安装 K3s 主节点               ║
# ╚══════════════════════════════════════╝
install_master() {
    print_banner "安装 K3s 主节点"

    check_system

    if ! confirm "开始安装 K3s 主节点？"; then
        echo "  已取消"; return
    fi

    local install_args="--disable=traefik"
    if command -v podman &>/dev/null; then
        print_info "检测到 Podman，将配置为容器运行时"
        install_args="${install_args} --container-runtime-endpoint=unix:///run/podman/podman.sock"
    fi

    if [[ -n "$K3S_VERSION" ]]; then
        install_args="${install_args} INSTALL_K3S_VERSION=${K3S_VERSION}"
    fi

    echo ""
    print_step "下载并安装 K3s..."
    curl -sfL https://get.k3s.io | INSTALL_K3S_EXEC="server ${install_args}" sh - &
    spinner $! "安装 K3s 中..."

    print_step "等待集群就绪..."
    local retries=30
    while (( retries > 0 )); do
        if kubectl get nodes &>/dev/null; then break; fi
        progress_bar $((30 - retries)) 30 "等待 API Server"
        sleep 2
        (( retries-- ))
    done
    progress_bar 30 30 "API Server 就绪"

    if (( retries == 0 )); then
        print_error "K3s 启动超时"; exit 1
    fi

    mkdir -p ~/.kube
    cp /etc/rancher/k3s/k3s.yaml ~/.kube/config
    chmod 600 ~/.kube/config

    echo ""
    print_info "K3s 主节点安装完成"
    print_divider

    local token master_ip
    token=$(cat /var/lib/rancher/k3s/server/node-token)
    master_ip=$(hostname -I | awk '{print $1}')

    echo ""
    echo -e "  ${BOLD}加入集群信息${NC}"
    print_divider
    echo -e "  主节点 IP   ${GREEN}${master_ip}${NC}"
    echo -e "  Token       ${DIM}${token}${NC}"
    print_divider
    echo ""
    echo -e "  ${BOLD}在工作节点上运行:${NC}"
    echo -e "  ${CYAN}sudo ./k3s-init.sh${NC}  →  选择 ${BOLD}加入集群（工作节点）${NC}"
    echo ""
}

# ╔══════════════════════════════════════╗
# ║         安装 K3s 工作节点             ║
# ╚══════════════════════════════════════╝
install_worker() {
    print_banner "加入 K3s 集群"

    check_system

    local master_ip token
    master_ip=$(ask_input "主节点 IP 地址")
    token=$(ask_input "节点 Token")

    if [[ -z "$master_ip" || -z "$token" ]]; then
        print_error "IP 和 Token 不能为空"; return
    fi

    echo ""
    echo -e "  ${BOLD}连接信息${NC}"
    print_divider
    echo -e "  主节点   ${master_ip}"
    echo -e "  Token    ${DIM}${token:0:20}...${NC}"
    print_divider
    echo ""

    if ! confirm "确认加入集群？"; then
        echo "  已取消"; return
    fi

    curl -sfL https://get.k3s.io | K3S_URL="https://${master_ip}:6443" K3S_TOKEN="${token}" sh - &
    spinner $! "加入集群中..."

    echo ""
    print_info "工作节点已加入集群"
}

# ╔══════════════════════════════════════╗
# ║         安装 Traefik                  ║
# ╚══════════════════════════════════════╝
install_traefik() {
    print_banner "安装 Traefik Ingress"

    if ! command -v kubectl &>/dev/null; then
        print_error "kubectl 未找到，请先安装 K3s"; return
    fi

    if ! command -v helm &>/dev/null; then
        if confirm "Helm 未安装，是否自动安装？"; then
            curl -sfL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash &
            spinner $! "安装 Helm..."
        else
            print_error "需要 Helm 来安装 Traefik"; return
        fi
    fi

    echo ""
    print_step "添加 Traefik Helm 仓库..."
    helm repo add traefik https://traefik.github.io/charts 2>/dev/null || true
    helm repo update &
    spinner $! "更新 Helm 仓库..."

    print_step "安装 Traefik..."
    helm upgrade --install traefik traefik/traefik \
        --namespace kube-system \
        --set ports.web.port=80 \
        --set ports.websecure.port=443 \
        --set ingressRoute.dashboard.enabled=true \
        --set providers.kubernetesIngress.enabled=true \
        --set logs.general.level=INFO &
    spinner $! "部署 Traefik..."

    echo ""
    print_info "Traefik 安装完成"
}

# ╔══════════════════════════════════════╗
# ║         部署应用                      ║
# ╚══════════════════════════════════════╝
init_app() {
    print_banner "部署 New-API 应用"

    if ! command -v kubectl &>/dev/null; then
        print_error "kubectl 未找到，请先安装 K3s"; return
    fi
    if [[ ! -d "$K3S_DEPLOY_DIR" ]]; then
        print_error "部署目录不存在: ${K3S_DEPLOY_DIR}"; return
    fi

    local steps=(
        "创建命名空间:namespace.yaml"
        "部署 Secret:secret.yaml"
        "部署 ConfigMap:configmap.yaml"
        "部署 PostgreSQL:postgres.yaml"
        "部署 Redis:redis.yaml"
        "部署 New-API:deployment.yaml"
        "部署 Service:service.yaml"
        "部署 Ingress:ingress.yaml"
        "部署 HPA:hpa.yaml"
        "部署控制面板:panel.yaml"
    )
    local total=${#steps[@]}

    # 提示修改配置
    echo -e "  ${BOLD}部署前检查${NC}"
    print_divider
    print_warn "请确认以下配置已修改："
    echo -e "    ${DIM}1. deploy/k3s/secret.yaml    — 数据库密码、JWT Secret${NC}"
    echo -e "    ${DIM}2. deploy/k3s/ingress.yaml   — 域名配置${NC}"
    echo -e "    ${DIM}3. deploy/k3s/configmap.yaml  — 环境变量${NC}"
    print_divider
    echo ""

    if ! confirm "配置已就绪，开始部署？"; then
        echo "  已取消"; return
    fi

    echo ""
    for (( i=0; i<total; i++ )); do
        local label="${steps[$i]%%:*}"
        local file="${steps[$i]##*:}"
        progress_bar $((i+1)) $total "$label"
        kubectl apply -f "${K3S_DEPLOY_DIR}/${file}" >/dev/null 2>&1

        # 数据库部署后等待就绪
        if [[ "$file" == "postgres.yaml" ]]; then
            kubectl -n "$K3S_NAMESPACE" rollout status statefulset/postgres --timeout=120s >/dev/null 2>&1 || true
        elif [[ "$file" == "redis.yaml" ]]; then
            kubectl -n "$K3S_NAMESPACE" rollout status statefulset/redis --timeout=60s >/dev/null 2>&1 || true
        fi
    done

    # 等待主应用就绪
    echo ""
    print_step "等待应用就绪..."
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/new-api --timeout=120s >/dev/null 2>&1 &
    spinner $! "new-api 启动中..."

    echo ""
    print_info "部署完成"
    print_divider
    echo ""
    show_app_status
}

# ╔══════════════════════════════════════╗
# ║         集群状态                      ║
# ╚══════════════════════════════════════╝
show_cluster_status() {
    print_banner "集群状态"

    if ! command -v kubectl &>/dev/null; then
        print_error "kubectl 未找到"; return
    fi

    echo -e "  ${BOLD}节点${NC}"
    print_divider
    kubectl get nodes -o wide 2>/dev/null | while IFS= read -r line; do
        echo "  $line"
    done
    print_divider
    echo ""
}

show_app_status() {
    echo -e "  ${BOLD}应用状态 (${K3S_NAMESPACE})${NC}"
    print_divider

    # Deployments
    echo -e "  ${CYAN}Deployments${NC}"
    kubectl -n "$K3S_NAMESPACE" get deployments -o wide 2>/dev/null | while IFS= read -r line; do
        echo "    $line"
    done
    echo ""

    # Pods
    echo -e "  ${CYAN}Pods${NC}"
    kubectl -n "$K3S_NAMESPACE" get pods -o wide 2>/dev/null | while IFS= read -r line; do
        # 给 Running 标绿，给 Error/CrashLoop 标红
        line="${line//Running/${GREEN}Running${NC}}"
        line="${line//Error/${RED}Error${NC}}"
        line="${line//CrashLoopBackOff/${RED}CrashLoopBackOff${NC}}"
        echo -e "    $line"
    done
    echo ""

    # Services
    echo -e "  ${CYAN}Services${NC}"
    kubectl -n "$K3S_NAMESPACE" get svc 2>/dev/null | while IFS= read -r line; do
        echo "    $line"
    done

    print_divider
}

check_status() {
    show_cluster_status
    show_app_status
}

# ╔══════════════════════════════════════╗
# ║         卸载 K3s                      ║
# ╚══════════════════════════════════════╝
uninstall() {
    print_banner "卸载 K3s"

    echo -e "  ${RED}${BOLD}⚠ 警告：此操作将删除 K3s 及所有集群数据${NC}"
    echo ""

    if ! confirm "确认卸载？此操作不可逆"; then
        echo "  已取消"; return
    fi
    # 二次确认
    if ! confirm "再次确认：真的要卸载吗？"; then
        echo "  已取消"; return
    fi

    if [[ -f /usr/local/bin/k3s-uninstall.sh ]]; then
        /usr/local/bin/k3s-uninstall.sh &
        spinner $! "卸载 K3s 主节点..."
        print_info "K3s 主节点已卸载"
    elif [[ -f /usr/local/bin/k3s-agent-uninstall.sh ]]; then
        /usr/local/bin/k3s-agent-uninstall.sh &
        spinner $! "卸载 K3s 工作节点..."
        print_info "K3s 工作节点已卸载"
    else
        print_warn "未找到 K3s 卸载脚本"
    fi
}

# ╔══════════════════════════════════════╗
# ║         主菜单                        ║
# ╚══════════════════════════════════════╝
main_menu() {
    while true; do
        print_banner "K3s 集群管理"

        echo -e "  ${BOLD}请选择操作：${NC}"
        echo ""
        echo -e "  ${CYAN}1${NC}  安装 K3s 主节点"
        echo -e "  ${CYAN}2${NC}  加入集群（工作节点）"
        echo -e "  ${CYAN}3${NC}  安装 Traefik Ingress"
        echo -e "  ${CYAN}4${NC}  部署应用"
        echo -e "  ${CYAN}5${NC}  查看集群状态"
        echo -e "  ${CYAN}6${NC}  卸载 K3s"
        echo -e "  ${DIM}0${NC}  退出"
        echo ""
        echo -en "  ${CYAN}?${NC} 请输入编号: "
        read -r choice

        case "$choice" in
            1) install_master ;;
            2) install_worker ;;
            3) install_traefik ;;
            4) init_app ;;
            5) check_status ;;
            6) uninstall ;;
            0|q) echo ""; echo -e "  ${DIM}再见 👋${NC}"; echo ""; exit 0 ;;
            *) print_error "无效选项" ;;
        esac

        echo ""
        echo -en "  ${DIM}按 Enter 返回主菜单...${NC}"
        read -r
    done
}

# ╔══════════════════════════════════════╗
# ║         入口                          ║
# ╚══════════════════════════════════════╝
case "${1:-}" in
    master)    install_master ;;
    worker)    install_worker ;;
    traefik)   install_traefik ;;
    app)       init_app ;;
    status)    check_status ;;
    uninstall) uninstall ;;
    *)         main_menu ;;
esac
