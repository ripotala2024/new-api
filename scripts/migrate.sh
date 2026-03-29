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

# ── 主入口（占位，后续 Task 填充）──
main() {
    detect_migrate_platform
    ensure_gum
    ensure_jq
    echo "TUI 向导启动成功 (平台: $MIGRATE_PLATFORM)"
}

main "$@"
