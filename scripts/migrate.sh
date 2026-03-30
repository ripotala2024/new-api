#!/usr/bin/env bash
set -euo pipefail

# =============================================================================
# Docker Compose → K3S 迁移 TUI 向导
# 入口: ./manage.sh migrate
# 依赖: gum (charmbracelet), jq
# =============================================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$PROJECT_DIR"

# 加载公共函数库
source "$SCRIPT_DIR/common.sh"

# 状态文件
STATE_FILE="$PROJECT_DIR/.migrate-state.json"

# ── 跨平台工具 ──
sed_inplace() {
    if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
        sed -i '' "$@"
    else
        sed -i "$@"
    fi
}

nginx_conf_dir() {
    if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
        echo "/opt/homebrew/etc/nginx"
    else
        echo "/etc/nginx"
    fi
}

nginx_reload() {
    if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
        sudo nginx -s reload
    else
        sudo systemctl reload nginx
    fi
}

# ── 平台检测 ──
detect_migrate_platform() {
    case "$(uname -s)" in
        Darwin) MIGRATE_PLATFORM=macos ;;
        Linux)  MIGRATE_PLATFORM=linux ;;
        *)      print_error "不支持的平台: $(uname -s)"; exit 1 ;;
    esac
}

# ── gum 依赖检测与安装（调用 common.sh 统一版本）──
# ensure_gum() 已移至 scripts/common.sh

# ── jq 依赖检测 ──
ensure_jq() {
    command -v jq &>/dev/null && return 0

    print_step "安装 jq..."
    if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
        if command -v brew &>/dev/null; then
            brew install jq
        else
            print_error "请手动安装 jq: brew install jq"
            exit 1
        fi
    else
        if command -v dnf &>/dev/null; then
            sudo dnf install -y --disablerepo=charm jq
        elif command -v apt-get &>/dev/null; then
            sudo apt-get update && sudo apt-get install -y jq
        elif command -v yum &>/dev/null; then
            sudo yum install -y --disablerepo=charm jq
        else
            print_error "请手动安装 jq"
            exit 1
        fi
    fi

    if ! command -v jq &>/dev/null; then
        print_error "jq 安装失败"
        exit 1
    fi
}

# ── 状态管理 ──
state_init() {
    if [[ ! -f "$STATE_FILE" ]]; then
        cat > "$STATE_FILE" <<'EOF'
{
  "platform": "",
  "started_at": "",
  "updated_at": "",
  "macos": {},
  "linux": {}
}
EOF
    fi
    # 写入平台和时间
    local now
    now=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
    local tmp
    tmp=$(jq --arg p "$MIGRATE_PLATFORM" --arg t "$now" \
        '.platform = $p | if .started_at == "" then .started_at = $t else . end | .updated_at = $t' \
        "$STATE_FILE")
    echo "$tmp" > "$STATE_FILE"
}

state_get() {
    local key="$1"
    jq -r "$key // empty" "$STATE_FILE"
}

state_set() {
    local key="$1" value="$2"
    local now
    now=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
    local tmp
    tmp=$(jq --arg v "$value" --arg t "$now" \
        "${key} = \$v | .updated_at = \$t" \
        "$STATE_FILE")
    echo "$tmp" > "$STATE_FILE"
}

state_step_status() {
    local platform="$1" step="$2"
    state_get ".${platform}.${step}.status"
}

state_step_complete() {
    local platform="$1" step="$2"
    local now
    now=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
    local tmp
    tmp=$(jq --arg t "$now" \
        ".${platform}.${step} = {\"status\": \"completed\", \"at\": \$t} | .updated_at = \$t" \
        "$STATE_FILE")
    echo "$tmp" > "$STATE_FILE"
}

state_step_reset() {
    local platform="$1" step="$2"
    local tmp
    tmp=$(jq "del(.${platform}.${step})" "$STATE_FILE")
    echo "$tmp" > "$STATE_FILE"
}

# ── TUI 组件 ──

# 显示标题横幅
tui_header() {
    local env_label
    if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
        env_label="macOS (开发机)"
    else
        env_label="Linux (生产服务器)"
    fi
    gum style \
        --border double \
        --border-foreground 212 \
        --padding "1 3" \
        --margin "1 0" \
        "🚀 Docker Compose → K3S 迁移向导" \
        "环境: ${env_label}"
}

# 选择菜单
tui_choose() {
    local header="$1"
    shift
    gum choose --header "$header" "$@"
}

# 确认对话框
tui_confirm() {
    local prompt="${1:-确认执行？}"
    gum confirm "$prompt"
}

# 显示步骤说明框
tui_step_info() {
    local title="$1"
    local body="$2"
    gum style \
        --border rounded \
        --border-foreground 39 \
        --padding "1 2" \
        --margin "0 0 1 0" \
        "$title" "" "$body"
}

# 带 spinner 执行命令
tui_spin() {
    local title="$1"
    shift
    gum spin --spinner dot --title "$title" -- "$@"
}

# 显示验证结果
tui_check_pass() {
    gum style --foreground 82 "  ✅ $1"
}

tui_check_fail() {
    gum style --foreground 196 "  ❌ $1"
}

tui_check_warn() {
    gum style --foreground 214 "  ⚠️  $1"
}

# 步骤状态图标
tui_step_icon() {
    local status="$1"
    case "$status" in
        completed) echo "✅" ;;
        skipped)   echo "⏭️" ;;
        failed)    echo "❌" ;;
        *)         echo "○" ;;
    esac
}

# 统一步骤执行流程: 说明 → 确认 → 执行 → 验证
# 用法: tui_run_step <platform> <step_key> <title> <description> <exec_fn> <verify_fn>
tui_run_step() {
    local platform="$1" step_key="$2" title="$3" desc="$4" exec_fn="$5" verify_fn="$6"

    # 检查是否已完成
    local status
    status=$(state_step_status "$platform" "$step_key")
    if [[ "$status" == "completed" ]]; then
        gum style --foreground 82 "✅ ${title} (已完成，跳过)"
        return 0
    fi

    # 显示说明
    tui_step_info "$title" "$desc"

    # 确认执行
    local choice
    choice=$(gum choose --header "操作选择:" "执行" "跳过" "退出")
    case "$choice" in
        "跳过")
            gum style --foreground 214 "⏭️  已跳过: ${title}"
            return 0
            ;;
        "退出")
            gum style --foreground 214 "退出向导"
            exit 0
            ;;
    esac

    # 执行
    echo ""
    if $exec_fn; then
        echo ""
        # 验证
        if $verify_fn; then
            state_step_complete "$platform" "$step_key"
            echo ""
            gum style --foreground 82 "✅ ${title} 完成"
        else
            echo ""
            tui_check_fail "${title} 验证失败"
            local retry
            retry=$(gum choose --header "验证失败，如何处理？" "重试" "跳过" "退出")
            case "$retry" in
                "重试") tui_run_step "$platform" "$step_key" "$title" "$desc" "$exec_fn" "$verify_fn" ;;
                "跳过") return 0 ;;
                "退出") exit 1 ;;
            esac
        fi
    else
        echo ""
        tui_check_fail "${title} 执行失败"
        local retry
        retry=$(gum choose --header "执行失败，如何处理？" "重试" "跳过" "退出")
        case "$retry" in
            "重试") tui_run_step "$platform" "$step_key" "$title" "$desc" "$exec_fn" "$verify_fn" ;;
            "跳过") return 0 ;;
            "退出") exit 1 ;;
        esac
    fi
}

# ── 步骤定义 ──

# macOS 步骤定义
MACOS_STEPS=(
    "registry_publish:构建推送镜像"
    "registry_verify:验证镜像已推送"
    "k3d_setup:创建 k3d 集群"
    "k3d_registry_secret:配置 Registry 凭证"
    "k3d_expose_ports:暴露 PG/Redis 端口"
    "k3d_deploy:部署应用（external-db）"
    "k3d_verify_nodeport:验证 NodePort"
    "k3d_stop_compose:停 Compose new-api"
    "k3d_functional_test:功能验证"
    "k3d_cleanup:清理（销毁 k3d + 恢复）"
)

# Linux 步骤定义
LINUX_STEPS=(
    "k3s_setup:安装 K3s"
    "k3s_registry_secret:配置 Registry 凭证"
    "k3s_pull_images:预拉取镜像"
    "migrate_expose_ports:暴露 PG/Redis 端口"
    "migrate_deploy:部署 K3s 应用层"
    "migrate_verify_nodeport:验证 NodePort"
    "migrate_nginx_switch:Nginx 切换"
    "migrate_stop_compose:停旧 Compose new-api"
    "migrate_full_verify:全面验证"
)

# ── 状态总览 ──
show_status_overview() {
    tui_header

    local total=0 done=0

    if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
        gum style --bold --foreground 39 "开发机（macOS）步骤:"
        echo ""
        for entry in "${MACOS_STEPS[@]}"; do
            local key="${entry%%:*}"
            local label="${entry#*:}"
            local status
            status=$(state_step_status "macos" "$key")
            local icon
            icon=$(tui_step_icon "$status")
            echo "  ${icon} ${label}"
            ((total++))
            [[ "$status" == "completed" ]] && ((done++)) || true
        done
    else
        gum style --bold --foreground 39 "生产服务器（Linux）步骤:"
        echo ""
        for entry in "${LINUX_STEPS[@]}"; do
            local key="${entry%%:*}"
            local label="${entry#*:}"
            local status
            status=$(state_step_status "linux" "$key")
            local icon
            icon=$(tui_step_icon "$status")
            echo "  ${icon} ${label}"
            ((total++))
            [[ "$status" == "completed" ]] && ((done++)) || true
        done
    fi

    echo ""
    local pct=0
    [[ $total -gt 0 ]] && pct=$(( done * 100 / total ))
    gum style --bold "进度: ${done}/${total} (${pct}%)"
    echo ""

    read -rp "按回车返回主菜单..."
}

# ── macOS: 构建推送镜像 ──

_exec_registry_publish() {
    # registry.sh 中的函数依赖 SCRIPT_DIR 指向项目根
    local _saved_script_dir="$SCRIPT_DIR"
    SCRIPT_DIR="$PROJECT_DIR"
    source "$_saved_script_dir/registry.sh"
    registry_check_env || { SCRIPT_DIR="$_saved_script_dir"; return 1; }
    registry_login || { SCRIPT_DIR="$_saved_script_dir"; return 1; }
    registry_publish
    SCRIPT_DIR="$_saved_script_dir"
}

_verify_registry_publish() {
    local ok=true
    for name in "${REGISTRY_IMAGES[@]}"; do
        local full_latest
        full_latest=$(registry_full_image "$name" "latest")
        if podman image exists "$full_latest" 2>/dev/null; then
            tui_check_pass "${name} 镜像存在"
        else
            tui_check_fail "${name} 镜像不存在"
            ok=false
        fi
    done
    $ok
}

_exec_registry_verify() {
    local _saved_script_dir="$SCRIPT_DIR"
    SCRIPT_DIR="$PROJECT_DIR"
    source "$_saved_script_dir/registry.sh"
    registry_check_env || { SCRIPT_DIR="$_saved_script_dir"; return 1; }
    registry_status
    SCRIPT_DIR="$_saved_script_dir"
}

_verify_registry_verify() {
    tui_check_pass "镜像仓库状态已显示"
    return 0
}

run_macos_registry() {
    gum style --bold --foreground 212 "准备：构建推送镜像"
    echo ""

    tui_run_step "macos" "registry_publish" \
        "Step 1: 构建并推送镜像" \
        "执行 registry publish，构建 new-api/panel/docs 三个镜像并推送到 Registry" \
        _exec_registry_publish \
        _verify_registry_publish

    tui_run_step "macos" "registry_verify" \
        "Step 2: 验证镜像已推送" \
        "检查 Registry 中的镜像状态" \
        _exec_registry_verify \
        _verify_registry_verify

    echo ""
    gum style --foreground 82 "镜像构建推送完成"
    read -rp "按回车返回主菜单..."
}

# ── macOS: k3d 本地验证 ──

_exec_k3d_setup() {
    source "$SCRIPT_DIR/cluster.sh"
    ensure_podman_env || return 1
    k3d_setup
}

_verify_k3d_setup() {
    if k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        tui_check_pass "k3d 集群 ${K3D_CLUSTER_NAME} 已创建"
    else
        tui_check_fail "k3d 集群未找到"
        return 1
    fi
    if kubectl get nodes 2>/dev/null | grep -q "Ready"; then
        tui_check_pass "节点状态 Ready"
    else
        tui_check_fail "节点未就绪"
        return 1
    fi
}

_exec_k3d_registry_secret() {
    local _saved="$SCRIPT_DIR"; SCRIPT_DIR="$PROJECT_DIR"
    source "$_saved/registry.sh"
    registry_check_env || { SCRIPT_DIR="$_saved"; return 1; }
    # 等待 namespace 删除完成（如果处于 Terminating 状态）
    if kubectl get namespace "$K3S_NAMESPACE" &>/dev/null; then
        local ns_status
        ns_status=$(kubectl get namespace "$K3S_NAMESPACE" -o jsonpath='{.status.phase}' 2>/dev/null)
        if [[ "$ns_status" == "Terminating" ]]; then
            print_step "namespace ${K3S_NAMESPACE} 正在删除，清理 finalizer..."
            kubectl get namespace "$K3S_NAMESPACE" -o json | \
                sed 's/"finalizers": \[[^]]*\]/"finalizers": []/' | \
                kubectl replace --raw "/api/v1/namespaces/${K3S_NAMESPACE}/finalize" -f - 2>/dev/null || true
            # 等待最多 10 秒
            local i=0
            while kubectl get namespace "$K3S_NAMESPACE" &>/dev/null && [[ $i -lt 10 ]]; do
                sleep 1
                ((i++))
            done
        fi
    fi
    kubectl create namespace "$K3S_NAMESPACE" --dry-run=client -o yaml | kubectl apply -f -
    kubectl create namespace new-api-tools --dry-run=client -o yaml | kubectl apply -f -
    kubectl create secret docker-registry registry-secret \
        --docker-server="$REGISTRY_URL" \
        --docker-username="$REGISTRY_USERNAME" \
        --docker-password="$REGISTRY_PASSWORD" \
        -n "$K3S_NAMESPACE" \
        --dry-run=client -o yaml | kubectl apply -f -
    kubectl create secret docker-registry registry-secret \
        --docker-server="$REGISTRY_URL" \
        --docker-username="$REGISTRY_USERNAME" \
        --docker-password="$REGISTRY_PASSWORD" \
        -n new-api-tools \
        --dry-run=client -o yaml | kubectl apply -f -
    SCRIPT_DIR="$_saved"
}

_verify_k3d_registry_secret() {
    if kubectl get secret registry-secret -n "$K3S_NAMESPACE" &>/dev/null; then
        tui_check_pass "Registry Secret 已创建"
    else
        tui_check_fail "Registry Secret 不存在"
        return 1
    fi
}

_exec_k3d_expose_ports() {
    if grep -q '5432:5432' "$COMPOSE_FILE" && grep -q '6379:6379' "$COMPOSE_FILE"; then
        tui_check_pass "端口已在 docker-compose.yml 中配置"
    else
        tui_check_warn "请确认 docker-compose.yml 中 PG(5432) 和 Redis(6379) 端口已暴露"
    fi
    docker compose up -d redis postgres
}

_verify_k3d_expose_ports() {
    local ok=true
    if lsof -iTCP:5432 -sTCP:LISTEN -P -n 2>/dev/null | grep -q LISTEN; then
        tui_check_pass "端口 5432 (PG) 已监听"
    else
        tui_check_fail "端口 5432 未监听"
        ok=false
    fi
    if lsof -iTCP:6379 -sTCP:LISTEN -P -n 2>/dev/null | grep -q LISTEN; then
        tui_check_pass "端口 6379 (Redis) 已监听"
    else
        tui_check_fail "端口 6379 未监听"
        ok=false
    fi
    $ok
}

_exec_k3d_deploy() {
    local host_ip
    host_ip=$(ifconfig | grep 'inet ' | grep -v 127.0.0.1 | awk '{print $2}' | head -1)
    if [[ -z "$host_ip" ]]; then
        print_error "无法检测宿主机 IP"
        return 1
    fi
    tui_check_pass "宿主机 IP: ${host_ip}"

    local tmp_dir
    tmp_dir=$(mktemp -d)
    # 将 base 文件复制到 overlay 目录内，避免 kustomize 跨目录安全限制
    cp -r deploy/k3s-external-db/* "$tmp_dir/"
    cp deploy/k3s/namespace.yaml deploy/k3s/configmap.yaml deploy/k3s/secret.yaml \
       deploy/k3s/deployment.yaml deploy/k3s/service.yaml deploy/k3s/panel.yaml \
       deploy/k3s/docs.yaml deploy/k3s/kuboard.yaml deploy/k3s/ingress.yaml \
       deploy/k3s/hpa.yaml "$tmp_dir/"
    # 将 ../k3s/ 引用改为当前目录
    sed -i '' 's|../k3s/||g' "$tmp_dir/kustomization.yaml"

    sed -i '' "s/HOST_IP_PLACEHOLDER/${host_ip}/g" "$tmp_dir/service-external-pg.yaml"
    sed -i '' "s/HOST_IP_PLACEHOLDER/${host_ip}/g" "$tmp_dir/service-external-redis.yaml"

    kubectl apply -k "$tmp_dir"
    rm -rf "$tmp_dir"

    kubectl -n "$K3S_NAMESPACE" rollout status deployment/new-api --timeout=120s 2>/dev/null || true
}

_verify_k3d_deploy() {
    local pods
    pods=$(kubectl -n "$K3S_NAMESPACE" get pods --no-headers 2>/dev/null)
    if echo "$pods" | grep -q "new-api.*Running"; then
        tui_check_pass "new-api Pod Running"
    else
        tui_check_fail "new-api Pod 未就绪"
        return 1
    fi
}

_exec_k3d_verify_nodeport() {
    local result
    result=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    echo "HTTP 状态码: $result"
}

_verify_k3d_verify_nodeport() {
    local code
    code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    if [[ "$code" == "200" ]]; then
        tui_check_pass "NodePort 30000 返回 HTTP 200"
    else
        tui_check_fail "NodePort 30000 返回 HTTP ${code}"
        return 1
    fi
}

_exec_k3d_stop_compose() {
    docker compose stop new-api
}

_verify_k3d_stop_compose() {
    if docker ps --format '{{.Names}}' | grep -q "^new-api$"; then
        tui_check_fail "new-api 容器仍在运行"
        return 1
    else
        tui_check_pass "new-api 容器已停止"
    fi
}

_exec_k3d_functional_test() {
    echo "执行功能验证..."
    local ok=true

    local api_code
    api_code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    if [[ "$api_code" == "200" ]]; then
        tui_check_pass "API 健康检查 (HTTP ${api_code})"
    else
        tui_check_fail "API 健康检查 (HTTP ${api_code})"
        ok=false
    fi

    local panel_code
    panel_code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30090 2>/dev/null || echo "000")
    if [[ "$panel_code" =~ ^(200|301|302)$ ]]; then
        tui_check_pass "Panel 面板 (HTTP ${panel_code})"
    else
        tui_check_warn "Panel 面板 (HTTP ${panel_code})，可能未部署"
    fi

    local docs_code
    docs_code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30080 2>/dev/null || echo "000")
    if [[ "$docs_code" =~ ^(200|301|302)$ ]]; then
        tui_check_pass "Docs 文档站 (HTTP ${docs_code})"
    else
        tui_check_warn "Docs 文档站 (HTTP ${docs_code})，可能未部署"
    fi

    $ok
}

_verify_k3d_functional_test() {
    _exec_k3d_functional_test
}

_exec_k3d_cleanup() {
    k3d cluster delete "$K3D_CLUSTER_NAME" 2>/dev/null || true
    docker compose up -d
}

_verify_k3d_cleanup() {
    local ok=true
    if k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        tui_check_fail "k3d 集群仍存在"
        ok=false
    else
        tui_check_pass "k3d 集群已销毁"
    fi
    if docker ps --format '{{.Names}}' | grep -q "^new-api$"; then
        tui_check_pass "Compose new-api 已恢复"
    else
        tui_check_warn "Compose new-api 未运行"
    fi
    $ok
}

run_macos_k3d_verify() {
    gum style --bold --foreground 212 "准备：k3d 本地验证（完全模拟生产拓扑）"
    echo ""

    tui_run_step "macos" "k3d_setup" \
        "Step 1: 创建 k3d 集群" \
        "创建本地 K3s 集群（k3d）" \
        _exec_k3d_setup \
        _verify_k3d_setup

    tui_run_step "macos" "k3d_registry_secret" \
        "Step 2: 配置 Registry 凭证" \
        "在 k3d 集群内创建 imagePullSecret，用于从 Registry 拉取镜像" \
        _exec_k3d_registry_secret \
        _verify_k3d_registry_secret

    tui_run_step "macos" "k3d_expose_ports" \
        "Step 3: 暴露 PG/Redis 端口" \
        "确认 docker-compose.yml 已暴露 5432/6379，重启 PG/Redis 容器" \
        _exec_k3d_expose_ports \
        _verify_k3d_expose_ports

    tui_run_step "macos" "k3d_deploy" \
        "Step 4: 部署应用（external-db overlay）" \
        "使用 k3s-external-db overlay 部署，Pod 从 Registry 拉取镜像，通过宿主机 IP 连接 Compose 的 PG/Redis" \
        _exec_k3d_deploy \
        _verify_k3d_deploy

    tui_run_step "macos" "k3d_verify_nodeport" \
        "Step 5: 验证 NodePort" \
        "curl http://localhost:30000/api/status 确认应用正常响应" \
        _exec_k3d_verify_nodeport \
        _verify_k3d_verify_nodeport

    tui_run_step "macos" "k3d_stop_compose" \
        "Step 6: 停 Compose new-api" \
        "停止 Docker Compose 中的 new-api 容器，模拟生产切换" \
        _exec_k3d_stop_compose \
        _verify_k3d_stop_compose

    tui_run_step "macos" "k3d_functional_test" \
        "Step 7: 功能验证" \
        "验证 API / Panel / Docs 全部走 K3s NodePort" \
        _exec_k3d_functional_test \
        _verify_k3d_functional_test

    tui_run_step "macos" "k3d_cleanup" \
        "Step 8: 清理（销毁 k3d + 恢复 Compose）" \
        "销毁 k3d 集群，恢复 Docker Compose 原状" \
        _exec_k3d_cleanup \
        _verify_k3d_cleanup

    echo ""
    gum style --foreground 82 "🎉 k3d 本地验证全部通过！可以放心在生产服务器执行迁移。"
    read -rp "按回车返回主菜单..."
}

# ── Linux: 准备阶段 ──

_exec_k3s_setup() {
    source "$SCRIPT_DIR/cluster.sh"
    k3s_setup
}

_verify_k3s_setup() {
    if kubectl get nodes 2>/dev/null | grep -q "Ready"; then
        tui_check_pass "K3s 节点状态 Ready"
    else
        tui_check_fail "K3s 节点未就绪"
        return 1
    fi
}

_exec_k3s_registry_secret() {
    local _saved="$SCRIPT_DIR"; SCRIPT_DIR="$PROJECT_DIR"
    source "$_saved/registry.sh"
    registry_check_env || { SCRIPT_DIR="$_saved"; return 1; }

    # 配置 K3s containerd 的 registry 认证（crictl pull 需要）
    # 同时配置 Docker Hub 国内镜像代理（pause 等基础镜像需要）
    sudo mkdir -p /etc/rancher/k3s
    sudo tee /etc/rancher/k3s/registries.yaml > /dev/null <<EOF
mirrors:
  "${REGISTRY_URL}":
    endpoint:
      - "https://${REGISTRY_URL}"
  "docker.io":
    endpoint:
      - "https://docker.1ms.run"
      - "https://docker.xuanyuan.me"
configs:
  "${REGISTRY_URL}":
    auth:
      username: "${REGISTRY_USERNAME}"
      password: "${REGISTRY_PASSWORD}"
EOF
    # 重启 K3s 使 registries.yaml 生效
    sudo systemctl restart k3s
    print_step "等待 K3s 重启..."
    local retries=30
    while (( retries > 0 )); do
        if kubectl get nodes &>/dev/null; then break; fi
        sleep 2
        (( retries-- ))
    done

    kubectl apply -f deploy/k3s/namespace.yaml
    kubectl create namespace new-api-tools --dry-run=client -o yaml | kubectl apply -f -
    kubectl create secret docker-registry registry-secret \
        --docker-server="$REGISTRY_URL" \
        --docker-username="$REGISTRY_USERNAME" \
        --docker-password="$REGISTRY_PASSWORD" \
        -n "$K3S_NAMESPACE" \
        --dry-run=client -o yaml | kubectl apply -f -
    kubectl create secret docker-registry registry-secret \
        --docker-server="$REGISTRY_URL" \
        --docker-username="$REGISTRY_USERNAME" \
        --docker-password="$REGISTRY_PASSWORD" \
        -n new-api-tools \
        --dry-run=client -o yaml | kubectl apply -f -
    kubectl apply -f deploy/k3s/secret.yaml
    registry_sync_secret 2>/dev/null || true
    SCRIPT_DIR="$_saved"
}

_verify_k3s_registry_secret() {
    local ok=true
    if kubectl get secret registry-secret -n "$K3S_NAMESPACE" &>/dev/null; then
        tui_check_pass "Registry Secret 已创建"
    else
        tui_check_fail "Registry Secret 不存在"
        ok=false
    fi
    if [[ -f /etc/rancher/k3s/registries.yaml ]]; then
        tui_check_pass "K3s registries.yaml 已配置"
    else
        tui_check_fail "K3s registries.yaml 未配置"
        ok=false
    fi
    $ok
}

_exec_k3s_pull_images() {
    local _saved="$SCRIPT_DIR"; SCRIPT_DIR="$PROJECT_DIR"
    source "$_saved/registry.sh"
    registry_check_env || { SCRIPT_DIR="$_saved"; return 1; }
    local ok=true
    for name in "${REGISTRY_IMAGES[@]}"; do
        local full_latest
        full_latest=$(registry_full_image "$name" "latest")
        echo "拉取 ${full_latest}..."
        if crictl pull "$full_latest" 2>/dev/null || \
           ctr -n k8s.io images pull "$full_latest" 2>/dev/null; then
            tui_check_pass "${name} 拉取成功"
        else
            tui_check_fail "${name} 拉取失败"
            ok=false
        fi
    done
    SCRIPT_DIR="$_saved"
    $ok
}

_verify_k3s_pull_images() {
    local ok=true
    for name in "${REGISTRY_IMAGES[@]}"; do
        local full_latest
        full_latest=$(registry_full_image "$name" "latest")
        if crictl images 2>/dev/null | grep -q "$name" || \
           ctr -n k8s.io images list 2>/dev/null | grep -q "$name"; then
            tui_check_pass "${name} 镜像已缓存"
        else
            tui_check_fail "${name} 镜像未找到"
            ok=false
        fi
    done
    $ok
}

_exec_k3s_infra_prepull() {
    local _saved="$SCRIPT_DIR"; SCRIPT_DIR="$PROJECT_DIR"
    source "$_saved/registry.sh"
    registry_prepull_infra
    local rc=$?
    SCRIPT_DIR="$_saved"
    return $rc
}

_verify_k3s_infra_prepull() {
    local ctr_bin="/usr/local/bin/ctr"
    local mirror="${DOCKER_MIRROR:-docker.1ms.run}"
    local ok=true
    for image in "${K3S_INFRA_IMAGES[@]}"; do
        local mirror_ref="${mirror}/${image}"
        if "$ctr_bin" -n k8s.io images ls -q 2>/dev/null | grep -qF "$mirror_ref"; then
            tui_check_pass "${image} 已缓存"
        else
            tui_check_fail "${image} 未找到"
            ok=false
        fi
    done
    $ok
}

_exec_k3s_preflight_nginx() {
    local _saved="$SCRIPT_DIR"; SCRIPT_DIR="$PROJECT_DIR"
    source "$_saved/cluster.sh"
    k3s_preflight_nginx
    local rc=$?
    SCRIPT_DIR="$_saved"
    return $rc
}

_verify_k3s_preflight_nginx() {
    local nginx_dir="/etc/nginx/conf.d"
    local ok=true
    local -A port_checks=(
        ["api.lingmiaoai.com.conf"]="30000"
        ["doc.lingmiaoai.com.conf"]="30080"
        ["panel.api.lingmiaoai.com.conf"]="30090"
        ["kuboard.api.lingmiaoai.com.conf"]="30081"
    )
    for conf in "${!port_checks[@]}"; do
        local port="${port_checks[$conf]}"
        if [[ -f "${nginx_dir}/${conf}" ]] && grep -q "proxy_pass.*127.0.0.1:${port}" "${nginx_dir}/${conf}"; then
            tui_check_pass "${conf} → :${port}"
        else
            tui_check_fail "${conf} 配置异常"
            ok=false
        fi
    done
    if nginx -t 2>/dev/null; then
        tui_check_pass "Nginx 语法检查通过"
    else
        tui_check_fail "Nginx 语法检查失败"
        ok=false
    fi
    $ok
}

run_linux_prepare() {
    gum style --bold --foreground 212 "准备：安装 K3s + 凭证 + 预拉取"
    echo ""

    tui_run_step "linux" "k3s_setup" \
        "Step 1: 安装 K3s" \
        "安装 K3s 单节点集群" \
        _exec_k3s_setup \
        _verify_k3s_setup

    tui_run_step "linux" "k3s_registry_secret" \
        "Step 2: 配置 Registry 拉取凭证" \
        "在 K3s 集群内创建 imagePullSecret + 同步 panel registry 配置" \
        _exec_k3s_registry_secret \
        _verify_k3s_registry_secret

    tui_run_step "linux" "k3s_pull_images" \
        "Step 3: 预拉取镜像" \
        "将 new-api/panel/docs 三个镜像预拉取到 K3s 节点，部署时秒级启动" \
        _exec_k3s_pull_images \
        _verify_k3s_pull_images

    tui_run_step "linux" "k3s_infra_prepull" \
        "Step 4: 预拉取基础设施镜像" \
        "将 postgres/redis/busybox/mysql/kuboard 等基础镜像通过代理导入 K3s" \
        _exec_k3s_infra_prepull \
        _verify_k3s_infra_prepull

    tui_run_step "linux" "k3s_preflight_nginx" \
        "Step 5: Nginx 反代预检查" \
        "验证 nginx 配置文件存在、端口指向 K3s NodePort、SSL 证书和语法正确" \
        _exec_k3s_preflight_nginx \
        _verify_k3s_preflight_nginx

    echo ""
    gum style --foreground 82 "准备阶段完成！可以在低峰期执行迁移。"
    read -rp "按回车返回主菜单..."
}

# ── Linux: 迁移执行 ──

_exec_migrate_expose_ports() {
    if grep -q '5432:5432' "$COMPOSE_FILE" && grep -q '6379:6379' "$COMPOSE_FILE"; then
        tui_check_pass "端口已在 docker-compose.yml 中配置"
    else
        tui_check_warn "docker-compose.yml 中未找到端口映射，请手动确认"
    fi
    # 需要先 down 再 up，否则旧容器没有端口映射
    if check_cmd podman-compose; then
        podman-compose down
        podman-compose up -d redis postgres
    else
        docker compose down
        docker compose up -d redis postgres
    fi
}

_verify_migrate_expose_ports() {
    local ok=true
    if ss -tlnp | grep -q ":5432"; then
        tui_check_pass "端口 5432 (PG) 已监听"
    else
        tui_check_fail "端口 5432 未监听"
        ok=false
    fi
    if ss -tlnp | grep -q ":6379"; then
        tui_check_pass "端口 6379 (Redis) 已监听"
    else
        tui_check_fail "端口 6379 未监听"
        ok=false
    fi
    $ok
}

_exec_migrate_deploy() {
    local host_ip
    host_ip=$(ip -4 addr show | grep -oP '(?<=inet\s)\d+(\.\d+){3}' | grep -v 127.0.0.1 | head -1)
    if [[ -z "$host_ip" ]]; then
        print_error "无法检测宿主机 IP"
        return 1
    fi
    tui_check_pass "宿主机 IP: ${host_ip}"

    local tmp_dir
    tmp_dir=$(mktemp -d)
    cp -r deploy/k3s-external-db/* "$tmp_dir/"
    cp deploy/k3s/namespace.yaml deploy/k3s/configmap.yaml deploy/k3s/secret.yaml \
       deploy/k3s/deployment.yaml deploy/k3s/service.yaml deploy/k3s/panel.yaml \
       deploy/k3s/docs.yaml deploy/k3s/kuboard.yaml deploy/k3s/ingress.yaml \
       deploy/k3s/hpa.yaml "$tmp_dir/"
    sed -i 's|../k3s/||g' "$tmp_dir/kustomization.yaml"

    sed -i "s/HOST_IP_PLACEHOLDER/${host_ip}/g" "$tmp_dir/service-external-pg.yaml"
    sed -i "s/HOST_IP_PLACEHOLDER/${host_ip}/g" "$tmp_dir/service-external-redis.yaml"

    kubectl apply -k "$tmp_dir"
    rm -rf "$tmp_dir"

    echo "等待 Pod 就绪..."
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/new-api --timeout=120s
}

_verify_migrate_deploy() {
    local ok=true
    local pods
    pods=$(kubectl -n "$K3S_NAMESPACE" get pods --no-headers 2>/dev/null)
    if echo "$pods" | grep -q "new-api.*Running"; then
        tui_check_pass "new-api Pod Running"
    else
        tui_check_fail "new-api Pod 未就绪"
        ok=false
    fi
    if echo "$pods" | grep -q "panel.*Running"; then
        tui_check_pass "panel Pod Running"
    else
        tui_check_warn "panel Pod 未就绪（可选）"
    fi
    if echo "$pods" | grep -q "docs.*Running"; then
        tui_check_pass "docs Pod Running"
    else
        tui_check_warn "docs Pod 未就绪（可选）"
    fi
    $ok
}

_exec_migrate_verify_nodeport() {
    local result
    result=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    echo "HTTP 状态码: $result"
}

_verify_migrate_verify_nodeport() {
    local code
    code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    if [[ "$code" == "200" ]]; then
        tui_check_pass "NodePort 30000 返回 HTTP 200"
    else
        tui_check_fail "NodePort 30000 返回 HTTP ${code}"
        return 1
    fi
}

_exec_migrate_nginx_switch() {
    local conf_dir
    conf_dir=$(nginx_conf_dir)

    # 检查 api 配置是否已指向 K3s NodePort
    local api_conf="${conf_dir}/conf.d/api.lingmiaoai.com.conf"
    if [[ ! -f "$api_conf" ]]; then
        print_error "找不到 ${api_conf}"
        return 1
    fi

    # 如果还是旧端口 3000，自动切换到 30000
    if grep -q "proxy_pass.*127.0.0.1:3000;" "$api_conf"; then
        sed_inplace 's|proxy_pass http://127.0.0.1:3000;|proxy_pass http://127.0.0.1:30000;|' "$api_conf"
        tui_check_pass "api 端口 3000 → 30000"
    elif grep -q "proxy_pass.*127.0.0.1:30000;" "$api_conf"; then
        tui_check_pass "api 端口已是 30000"
    else
        print_warn "api 配置中未找到预期的 proxy_pass，请手动检查"
    fi

    # doc 配置
    local doc_conf="${conf_dir}/conf.d/doc.lingmiaoai.com.conf"
    if [[ -f "$doc_conf" ]] && grep -q "proxy_pass.*127.0.0.1:8080;" "$doc_conf"; then
        sed_inplace 's|proxy_pass http://127.0.0.1:8080;|proxy_pass http://127.0.0.1:30080;|' "$doc_conf"
        tui_check_pass "doc 端口 8080 → 30080"
    elif [[ -f "$doc_conf" ]] && grep -q "proxy_pass.*127.0.0.1:30080;" "$doc_conf"; then
        tui_check_pass "doc 端口已是 30080"
    fi

    if nginx -t 2>/dev/null; then
        nginx_reload
        tui_check_pass "Nginx 已 reload"
    else
        print_error "Nginx 语法检查失败，未 reload"
        return 1
    fi
}

_verify_migrate_nginx_switch() {
    local code
    code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    if [[ "$code" == "200" ]]; then
        tui_check_pass "通过 NodePort 访问正常 (HTTP ${code})"
    else
        tui_check_fail "访问异常 (HTTP ${code})"
        return 1
    fi
}

_exec_migrate_stop_compose() {
    echo ""
    gum style --foreground 214 "⚠️  等待存量 SSE 请求自然结束..."
    echo "建议等待 3-5 分钟，确保长连接断开"
    echo ""

    if tui_confirm "是否已确认无活跃 SSE 连接？"; then
        docker compose stop new-api
    else
        echo "请稍后再执行此步骤"
        return 1
    fi
}

_verify_migrate_stop_compose() {
    if docker ps --format '{{.Names}}' | grep -q "^new-api$"; then
        tui_check_fail "new-api 容器仍在运行"
        return 1
    else
        tui_check_pass "new-api 容器已停止"
    fi
    if docker ps --format '{{.Names}}' | grep -q "^postgres$"; then
        tui_check_pass "postgres 容器仍在运行"
    else
        tui_check_fail "postgres 容器已停止（不应该！）"
        return 1
    fi
    if docker ps --format '{{.Names}}' | grep -q "^redis$"; then
        tui_check_pass "redis 容器仍在运行"
    else
        tui_check_fail "redis 容器已停止（不应该！）"
        return 1
    fi
}

_exec_migrate_full_verify() {
    echo "执行全面验证..."
    local ok=true

    local api_code
    api_code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    if [[ "$api_code" == "200" ]]; then
        tui_check_pass "API 健康检查 (HTTP ${api_code})"
    else
        tui_check_fail "API 健康检查 (HTTP ${api_code})"
        ok=false
    fi

    local pods
    pods=$(kubectl -n "$K3S_NAMESPACE" get pods --no-headers 2>/dev/null)
    local running
    running=$(echo "$pods" | grep -c "Running" || echo "0")
    tui_check_pass "K3s Running Pods: ${running}"

    if docker ps --format '{{.Names}}' | grep -q "^postgres$"; then
        tui_check_pass "Compose postgres 运行中"
    else
        tui_check_fail "Compose postgres 未运行"
        ok=false
    fi
    if docker ps --format '{{.Names}}' | grep -q "^redis$"; then
        tui_check_pass "Compose redis 运行中"
    else
        tui_check_fail "Compose redis 未运行"
        ok=false
    fi

    if docker ps --format '{{.Names}}' | grep -q "^new-api$"; then
        tui_check_warn "Compose new-api 仍在运行（应已停止）"
    else
        tui_check_pass "Compose new-api 已停止"
    fi

    $ok
}

_verify_migrate_full_verify() {
    _exec_migrate_full_verify
}

run_linux_migrate() {
    gum style --bold --foreground 196 "迁移：执行切换（低峰期操作）"
    echo ""

    gum style --foreground 214 \
        "⚠️  以下操作将切换线上流量，请确认在低峰期执行" \
        "⚠️  回滚方法: Nginx 切回 :3000 + docker compose up -d new-api"
    echo ""

    if ! tui_confirm "确认开始迁移？"; then
        return
    fi

    tui_run_step "linux" "migrate_expose_ports" \
        "Phase 1: 暴露 PG/Redis 端口" \
        "确认 docker-compose.yml 端口映射，重启 PG/Redis 容器" \
        _exec_migrate_expose_ports \
        _verify_migrate_expose_ports

    tui_run_step "linux" "migrate_deploy" \
        "Phase 2: 部署 K3s 应用层" \
        "使用 k3s-external-db overlay 部署，Pod 通过宿主机 IP 连接 Compose 的 PG/Redis" \
        _exec_migrate_deploy \
        _verify_migrate_deploy

    tui_run_step "linux" "migrate_verify_nodeport" \
        "Phase 3: 验证 NodePort" \
        "curl http://localhost:30000/api/status 确认 K3s 应用正常响应" \
        _exec_migrate_verify_nodeport \
        _verify_migrate_verify_nodeport

    tui_run_step "linux" "migrate_nginx_switch" \
        "Phase 4: Nginx 切换" \
        "修改 upstream 配置，注释 :3000（Compose），启用 :30000（K3s），reload Nginx" \
        _exec_migrate_nginx_switch \
        _verify_migrate_nginx_switch

    tui_run_step "linux" "migrate_stop_compose" \
        "Phase 5: 停旧 Compose new-api" \
        "等待存量 SSE 请求结束后，停止 Compose 中的 new-api 容器（PG/Redis 保留）" \
        _exec_migrate_stop_compose \
        _verify_migrate_stop_compose

    tui_run_step "linux" "migrate_full_verify" \
        "Phase 6: 全面验证" \
        "验证 API / K3s Pods / Compose 数据层 / Nginx 全链路" \
        _exec_migrate_full_verify \
        _verify_migrate_full_verify

    echo ""
    gum style --border double --border-foreground 82 --padding "1 3" \
        "🎉 迁移完成！" \
        "" \
        "最终状态:" \
        "  Docker Compose: 只跑 PG + Redis（数据层）" \
        "  K3s:           跑 new-api + panel + docs（应用层）" \
        "  Nginx:         反代到 K3s NodePort 30000" \
        "" \
        "回滚方法:" \
        "  1. Nginx upstream 改回 server 127.0.0.1:3000" \
        "  2. nginx -s reload" \
        "  3. docker compose up -d new-api"
    read -rp "按回车返回主菜单..."
}

# ── 主菜单 ──
show_main_menu() {
    while true; do
        clear
        tui_header

        local choice
        if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
            choice=$(tui_choose "选择操作:" \
                "准备：构建推送镜像" \
                "准备：k3d 本地验证" \
                "状态总览" \
                "重置状态" \
                "退出")
        else
            choice=$(tui_choose "选择操作:" \
                "准备：安装 K3s + 凭证 + 预拉取" \
                "迁移：执行切换" \
                "状态总览" \
                "重置状态" \
                "退出")
        fi

        case "$choice" in
            "准备：构建推送镜像")     run_macos_registry ;;
            "准备：k3d 本地验证")     run_macos_k3d_verify ;;
            "准备：安装 K3s + 凭证 + 预拉取") run_linux_prepare ;;
            "迁移：执行切换")         run_linux_migrate ;;
            "状态总览")              show_status_overview ;;
            "重置状态")
                if tui_confirm "确认重置所有状态？"; then
                    rm -f "$STATE_FILE"
                    state_init
                    gum style --foreground 82 "状态已重置"
                    sleep 1
                fi
                ;;
            "退出") exit 0 ;;
        esac
    done
}

main() {
    detect_migrate_platform
    ensure_gum
    ensure_jq
    state_init
    show_main_menu
}

main "$@"
