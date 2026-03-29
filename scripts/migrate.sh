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

# ── 平台检测 ──
detect_migrate_platform() {
    case "$(uname -s)" in
        Darwin) MIGRATE_PLATFORM=macos ;;
        Linux)  MIGRATE_PLATFORM=linux ;;
        *)      print_error "不支持的平台: $(uname -s)"; exit 1 ;;
    esac
}

# ── gum 依赖检测与安装 ──
ensure_gum() {
    if command -v gum &>/dev/null; then
        return 0
    fi

    echo ""
    echo "迁移向导需要 gum (TUI 工具)"
    echo ""

    if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
        read -rp "是否自动安装? brew install gum [Y/n] " ans
        if [[ ! "$ans" =~ ^[Nn]$ ]]; then
            brew install gum
        else
            echo "请手动安装: brew install gum"
            exit 1
        fi
    else
        if command -v apt-get &>/dev/null; then
            read -rp "是否自动安装? (apt) [Y/n] " ans
            if [[ ! "$ans" =~ ^[Nn]$ ]]; then
                sudo mkdir -p /etc/apt/keyrings
                curl -fsSL https://repo.charm.sh/apt/gpg.key | sudo gpg --dearmor -o /etc/apt/keyrings/charm.gpg
                echo "deb [signed-by=/etc/apt/keyrings/charm.gpg] https://repo.charm.sh/apt/ * *" | sudo tee /etc/apt/sources.list.d/charm.list
                sudo apt update && sudo apt install -y gum
            else
                echo "请手动安装: https://github.com/charmbracelet/gum#installation"
                exit 1
            fi
        elif command -v yum &>/dev/null; then
            read -rp "是否自动安装? (yum) [Y/n] " ans
            if [[ ! "$ans" =~ ^[Nn]$ ]]; then
                echo '[charm]
name=Charm
baseurl=https://repo.charm.sh/yum/
enabled=1
gpgcheck=1
gpgkey=https://repo.charm.sh/yum/gpg.key' | sudo tee /etc/yum.repos.d/charm.repo
                sudo yum install -y gum
            else
                echo "请手动安装: https://github.com/charmbracelet/gum#installation"
                exit 1
            fi
        else
            echo "请手动安装 gum: https://github.com/charmbracelet/gum#installation"
            exit 1
        fi
    fi

    # 验证安装
    if ! command -v gum &>/dev/null; then
        print_error "gum 安装失败"
        exit 1
    fi
}

# ── jq 依赖检测 ──
ensure_jq() {
    if command -v jq &>/dev/null; then
        return 0
    fi
    print_error "需要 jq 来管理状态文件"
    if [[ "$MIGRATE_PLATFORM" == "macos" ]]; then
        echo "安装: brew install jq"
    else
        echo "安装: sudo apt install -y jq 或 sudo yum install -y jq"
    fi
    exit 1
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
    # 加载 registry 函数
    source "$SCRIPT_DIR/registry.sh"
    registry_check_env || return 1
    registry_login || return 1
    registry_publish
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
    source "$SCRIPT_DIR/registry.sh"
    registry_check_env || return 1
    registry_status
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
