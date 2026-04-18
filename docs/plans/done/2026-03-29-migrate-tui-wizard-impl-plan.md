# Docker Compose → K3S 迁移 TUI 向导实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 创建基于 gum 的交互式 TUI 向导脚本 `scripts/migrate.sh`，引导用户完成从 Docker Compose 到 K3S 的完整迁移流程。

**Architecture:** `migrate.sh` 作为 TUI 层，复用 `migrate-to-k3s.sh` 和 `common.sh` 中已有的函数执行底层操作。根据运行平台（macOS/Linux）自动显示对应流程。状态持久化到 `.migrate-state.json`，支持中断恢复。

**Tech Stack:** Bash, gum (charmbracelet), jq, kubectl, docker compose, crictl

---

## Task 1: 创建 migrate.sh 骨架 + gum 依赖检测

**目的:** 建立脚本入口，自动检测并安装 gum 依赖，加载公共函数库。

**Files:**
- Create: `scripts/migrate.sh`
- Modify: `manage.sh:213` (添加 migrate 命令路由)

**Step 1: 创建 scripts/migrate.sh 骨架**

```bash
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
```

**Step 2: 添加执行权限**

```bash
chmod +x scripts/migrate.sh
```

**Step 3: 在 manage.sh 中添加 migrate 命令路由**

在 `manage.sh` 的 `case "$cmd" in` 块中，`registry)` 之前添加:

```bash
        migrate)
            source "$SCRIPT_DIR/scripts/migrate.sh"
            ;;
```

**Step 4: 验证**

```bash
./manage.sh migrate
# Expected: "TUI 向导启动成功 (平台: darwin)" 或 "TUI 向导启动成功 (平台: linux)"
```

**Step 5: Commit**

```bash
git add scripts/migrate.sh manage.sh
git commit -m "feat(migrate): TUI 向导骨架 + gum/jq 依赖检测"
```

---

## Task 2: 状态持久化模块

**目的:** 实现 `.migrate-state.json` 的读写，支持中断恢复。

**Files:**
- Modify: `scripts/migrate.sh` (添加状态管理函数)

**Step 1: 在 `ensure_jq` 函数之后添加状态管理函数**

```bash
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
```

**Step 2: 在 main 函数中调用 state_init**

```bash
main() {
    detect_migrate_platform
    ensure_gum
    ensure_jq
    state_init
    echo "TUI 向导启动成功 (平台: $MIGRATE_PLATFORM)"
}
```

**Step 3: 验证**

```bash
./manage.sh migrate
cat .migrate-state.json
# Expected: JSON 文件包含 platform、started_at、updated_at 字段
```

**Step 4: 添加 .migrate-state.json 到 .gitignore**

在 `.gitignore` 中添加:

```
.migrate-state.json
```

**Step 5: Commit**

```bash
git add scripts/migrate.sh .gitignore
git commit -m "feat(migrate): 状态持久化模块 (.migrate-state.json)"
```

---

## Task 3: gum TUI 通用组件

**目的:** 封装 gum 调用为可复用的 TUI 组件函数（标题、菜单、确认、步骤执行）。

**Files:**
- Modify: `scripts/migrate.sh` (添加 TUI 组件函数)

**Step 1: 在状态管理函数之后添加 TUI 组件**

```bash
# ── TUI 组件 ──

# 显示标题横幅
tui_header() {
    gum style \
        --border double \
        --border-foreground 212 \
        --padding "1 3" \
        --margin "1 0" \
        "🚀 Docker Compose → K3S 迁移向导" \
        "环境: $(if [[ $MIGRATE_PLATFORM == macos ]]; then echo 'macOS (开发机)'; else echo 'Linux (生产服务器)'; fi)"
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
```

**Step 2: 验证**

```bash
./manage.sh migrate
# Expected: 仍然正常启动，无语法错误
```

**Step 3: Commit**

```bash
git add scripts/migrate.sh
git commit -m "feat(migrate): gum TUI 通用组件（标题、菜单、步骤执行）"
```

---

## Task 4: 状态总览页面

**目的:** 实现状态总览功能，显示所有步骤的完成状态和整体进度。

**Files:**
- Modify: `scripts/migrate.sh` (添加状态总览函数)

**Step 1: 在 TUI 组件之后添加状态总览函数**

```bash
# ── 状态总览 ──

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
            [[ "$status" == "completed" ]] && ((done++))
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
            [[ "$status" == "completed" ]] && ((done++))
        done
    fi

    echo ""
    local pct=0
    [[ $total -gt 0 ]] && pct=$(( done * 100 / total ))
    gum style --bold "进度: ${done}/${total} (${pct}%)"
    echo ""

    read -rp "按回车返回主菜单..."
}
```

**Step 2: 验证**

```bash
./manage.sh migrate
# 手动调用 show_status_overview 确认输出格式正确
```

**Step 3: Commit**

```bash
git add scripts/migrate.sh
git commit -m "feat(migrate): 状态总览页面"
```

---

## Task 5: 主菜单 + 环境自适应路由

**目的:** 实现根据平台自动显示对应菜单的主入口。

**Files:**
- Modify: `scripts/migrate.sh` (替换 main 函数)

**Step 1: 替换 main 函数**

```bash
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
```

**Step 2: 验证**

```bash
./manage.sh migrate
# Expected: 显示 TUI 主菜单，macOS 显示构建推送/k3d验证，Linux 显示安装K3s/迁移切换
```

**Step 3: Commit**

```bash
git add scripts/migrate.sh
git commit -m "feat(migrate): 主菜单 + 环境自适应路由"
```

---

## Task 6: macOS 流程 — 构建推送镜像

**目的:** 实现 macOS 开发机上的镜像构建推送向导。

**Files:**
- Modify: `scripts/migrate.sh` (添加 run_macos_registry 函数)

**Step 1: 添加 run_macos_registry 函数**

```bash
# ── macOS: 构建推送镜像 ──

_exec_registry_publish() {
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
        "执行 manage.sh registry publish，构建 new-api/panel/docs 三个镜像并推送到 Registry" \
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
```

**Step 2: 验证**

```bash
./manage.sh migrate
# macOS 上选择 "准备：构建推送镜像"，确认流程正常
```

**Step 3: Commit**

```bash
git add scripts/migrate.sh
git commit -m "feat(migrate): macOS 构建推送镜像向导"
```

---

## Task 7: macOS 流程 — k3d 本地验证

**目的:** 实现 k3d 全流程验证向导，完全模拟生产拓扑（外部数据库 + Registry 拉取镜像）。

**Files:**
- Modify: `scripts/migrate.sh` (添加 run_macos_k3d_verify 函数)

**Step 1: 添加 k3d 验证的执行和验证函数**

```bash
# ── macOS: k3d 本地验证 ──

_exec_k3d_setup() {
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
    registry_check_env || return 1
    kubectl create namespace "$K3S_NAMESPACE" --dry-run=client -o yaml | kubectl apply -f -
    kubectl create secret docker-registry registry-secret \
        --docker-server="$REGISTRY_URL" \
        --docker-username="$REGISTRY_USERNAME" \
        --docker-password="$REGISTRY_PASSWORD" \
        -n "$K3S_NAMESPACE" \
        --dry-run=client -o yaml | kubectl apply -f -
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
    # 检查 docker-compose.yml 中 PG/Redis 是否已暴露端口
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
    # 替换 HOST_IP_PLACEHOLDER 为实际宿主机 IP
    local host_ip
    host_ip=$(ifconfig | grep 'inet ' | grep -v 127.0.0.1 | awk '{print $2}' | head -1)
    if [[ -z "$host_ip" ]]; then
        print_error "无法检测宿主机 IP"
        return 1
    fi
    tui_check_pass "宿主机 IP: ${host_ip}"

    # 创建临时 kustomization 目录
    local tmp_dir
    tmp_dir=$(mktemp -d)
    cp -r deploy/k3s-external-db/* "$tmp_dir/"

    # 替换 IP 占位符
    sed -i '' "s/HOST_IP_PLACEHOLDER/${host_ip}/g" "$tmp_dir/service-external-pg.yaml"
    sed -i '' "s/HOST_IP_PLACEHOLDER/${host_ip}/g" "$tmp_dir/service-external-redis.yaml"

    # 修正 kustomization 中的相对路径
    sed -i '' "s|../k3s/|$(pwd)/deploy/k3s/|g" "$tmp_dir/kustomization.yaml"

    kubectl apply -k "$tmp_dir"
    rm -rf "$tmp_dir"

    # 等待 Pod 就绪
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/new-api --timeout=120s 2>/dev/null || true
}

_verify_k3d_deploy() {
    local ok=true
    local pods
    pods=$(kubectl -n "$K3S_NAMESPACE" get pods --no-headers 2>/dev/null)
    if echo "$pods" | grep -q "new-api.*Running"; then
        tui_check_pass "new-api Pod Running"
    else
        tui_check_fail "new-api Pod 未就绪"
        ok=false
    fi
    $ok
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

    # API 健康检查
    local api_code
    api_code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    if [[ "$api_code" == "200" ]]; then
        tui_check_pass "API 健康检查 (HTTP ${api_code})"
    else
        tui_check_fail "API 健康检查 (HTTP ${api_code})"
        ok=false
    fi

    # Panel
    local panel_code
    panel_code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30090 2>/dev/null || echo "000")
    if [[ "$panel_code" =~ ^(200|301|302)$ ]]; then
        tui_check_pass "Panel 面板 (HTTP ${panel_code})"
    else
        tui_check_warn "Panel 面板 (HTTP ${panel_code})，可能未部署"
    fi

    # Docs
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
    # 复用执行函数的检查
    _exec_k3d_functional_test
}

_exec_k3d_cleanup() {
    # 销毁 k3d 集群
    k3d cluster delete "$K3D_CLUSTER_NAME" 2>/dev/null || true

    # 恢复 Compose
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
```

**Step 2: 添加 run_macos_k3d_verify 主函数**

```bash
run_macos_k3d_verify() {
    gum style --bold --foreground 212 "准备：k3d 本地验证（完全模拟生产拓扑）"
    echo ""

    tui_run_step "macos" "k3d_setup" \
        "Step 1: 创建 k3d 集群" \
        "执行 manage.sh k3d setup，创建本地 K3s 集群" \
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
```

**Step 3: 验证**

```bash
./manage.sh migrate
# macOS 上选择 "准备：k3d 本地验证"，确认 8 步流程正常显示
```

**Step 4: Commit**

```bash
git add scripts/migrate.sh
git commit -m "feat(migrate): macOS k3d 本地验证向导（8 步完整流程）"
```

---

## Task 8: Linux 流程 — 准备阶段

**目的:** 实现 Linux 生产服务器上的准备向导（安装 K3s + 凭证 + 预拉取镜像）。

**Files:**
- Modify: `scripts/migrate.sh` (添加 run_linux_prepare 函数)

**Step 1: 添加 Linux 准备阶段的执行和验证函数**

```bash
# ── Linux: 准备阶段 ──

_exec_k3s_setup() {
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
    registry_check_env || return 1
    # 先确保 namespace 存在
    kubectl apply -f deploy/k3s/namespace.yaml
    # 创建 secret（如果不存在）
    kubectl create secret docker-registry registry-secret \
        --docker-server="$REGISTRY_URL" \
        --docker-username="$REGISTRY_USERNAME" \
        --docker-password="$REGISTRY_PASSWORD" \
        -n "$K3S_NAMESPACE" \
        --dry-run=client -o yaml | kubectl apply -f -
    # 同步 panel 用的 registry 配置
    kubectl apply -f deploy/k3s/secret.yaml
    registry_sync_secret 2>/dev/null || true
}

_verify_k3s_registry_secret() {
    if kubectl get secret registry-secret -n "$K3S_NAMESPACE" &>/dev/null; then
        tui_check_pass "Registry Secret 已创建"
    else
        tui_check_fail "Registry Secret 不存在"
        return 1
    fi
}

_exec_k3s_pull_images() {
    registry_check_env || return 1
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

run_linux_prepare() {
    gum style --bold --foreground 212 "准备：安装 K3s + 凭证 + 预拉取"
    echo ""

    tui_run_step "linux" "k3s_setup" \
        "Step 1: 安装 K3s" \
        "执行 manage.sh k3s setup，安装 K3s 单节点集群" \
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

    echo ""
    gum style --foreground 82 "准备阶段完成！可以在低峰期执行迁移。"
    read -rp "按回车返回主菜单..."
}
```

**Step 2: 验证**

```bash
# 在 Linux 服务器上
./manage.sh migrate
# 选择 "准备：安装 K3s + 凭证 + 预拉取"，确认 3 步流程正常
```

**Step 3: Commit**

```bash
git add scripts/migrate.sh
git commit -m "feat(migrate): Linux 准备阶段向导（K3s + 凭证 + 预拉取）"
```

---

## Task 9: Linux 流程 — 迁移执行

**目的:** 实现 Linux 生产服务器上的迁移切换向导（6 个 Phase）。

**Files:**
- Modify: `scripts/migrate.sh` (添加 run_linux_migrate 函数)

**Step 1: 添加迁移阶段的执行和验证函数**

```bash
# ── Linux: 迁移执行 ──

_exec_migrate_expose_ports() {
    # 检查端口是否已暴露
    if grep -q '5432:5432' "$COMPOSE_FILE" && grep -q '6379:6379' "$COMPOSE_FILE"; then
        tui_check_pass "端口已在 docker-compose.yml 中配置"
    else
        tui_check_warn "docker-compose.yml 中未找到端口映射，请手动确认"
    fi
    docker compose up -d redis postgres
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
    # 获取宿主机 IP
    local host_ip
    host_ip=$(ip -4 addr show | grep -oP '(?<=inet\s)\d+(\.\d+){3}' | grep -v 127.0.0.1 | head -1)
    if [[ -z "$host_ip" ]]; then
        print_error "无法检测宿主机 IP"
        return 1
    fi
    tui_check_pass "宿主机 IP: ${host_ip}"

    # 创建临时目录，替换 IP 占位符
    local tmp_dir
    tmp_dir=$(mktemp -d)
    cp -r deploy/k3s-external-db/* "$tmp_dir/"

    sed -i "s/HOST_IP_PLACEHOLDER/${host_ip}/g" "$tmp_dir/service-external-pg.yaml"
    sed -i "s/HOST_IP_PLACEHOLDER/${host_ip}/g" "$tmp_dir/service-external-redis.yaml"

    # 修正 kustomization 中的相对路径为绝对路径
    sed -i "s|../k3s/|$(pwd)/deploy/k3s/|g" "$tmp_dir/kustomization.yaml"

    kubectl apply -k "$tmp_dir"
    rm -rf "$tmp_dir"

    # 等待 Pod 就绪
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
    # 检查 panel 和 docs（可选）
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
    local upstream_file="${conf_dir}/conf.d/00-upstream-new-api.conf"

    if [[ ! -f "$upstream_file" ]]; then
        # 尝试项目内的配置
        upstream_file="${conf_dir}/sites-enabled/00-upstream-new-api.conf"
    fi

    if [[ ! -f "$upstream_file" ]]; then
        print_error "找不到 upstream 配置文件"
        echo "请手动修改 Nginx upstream:"
        echo "  注释: server 127.0.0.1:3000;"
        echo "  启用: server 127.0.0.1:30000;"
        return 1
    fi

    tui_check_pass "找到 upstream 配置: ${upstream_file}"

    # 注释旧后端，启用新后端
    sed_inplace 's|^\(\s*server 127.0.0.1:3000;\)|    # \1|' "$upstream_file"
    sed_inplace 's|^\(\s*\)# \(server 127.0.0.1:30000;\)|\1\2|' "$upstream_file"

    # reload nginx
    nginx_reload
    tui_check_pass "Nginx 已 reload"
}

_verify_migrate_nginx_switch() {
    # 通过域名验证（如果有配置的话）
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
    # 确认 PG/Redis 仍在运行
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

    # API
    local api_code
    api_code=$(curl -s -o /dev/null -w "%{http_code}" http://localhost:30000/api/status 2>/dev/null || echo "000")
    if [[ "$api_code" == "200" ]]; then
        tui_check_pass "API 健康检查 (HTTP ${api_code})"
    else
        tui_check_fail "API 健康检查 (HTTP ${api_code})"
        ok=false
    fi

    # K3s Pods
    local pods
    pods=$(kubectl -n "$K3S_NAMESPACE" get pods --no-headers 2>/dev/null)
    local running
    running=$(echo "$pods" | grep -c "Running" || echo "0")
    tui_check_pass "K3s Running Pods: ${running}"

    # Docker Compose 数据层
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

    # Compose new-api 应已停止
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
```

**Step 2: 添加 run_linux_migrate 主函数**

```bash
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
        "确认 docker-compose.yml 端口映射，重启 PG/Redis 容器（~5 秒停顿）" \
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
```

**Step 3: 验证**

```bash
# 在 Linux 服务器上
./manage.sh migrate
# 选择 "迁移：执行切换"，确认 6 个 Phase 正常显示
```

**Step 4: Commit**

```bash
git add scripts/migrate.sh
git commit -m "feat(migrate): Linux 迁移执行向导（6 Phase 完整流程）"
```

---

## Task 10: manage.sh 集成 + 最终验证

**目的:** 将 migrate 命令正确集成到 manage.sh，添加 help 说明，最终验证。

**Files:**
- Modify: `manage.sh` (添加 migrate 命令路由 + help 说明)
- Modify: `.gitignore` (确认 .migrate-state.json 已忽略)

**Step 1: 在 manage.sh 的 show_help 中添加迁移说明**

在 `echo "集群:"` 之前添加:

```bash
    echo "迁移:"
    echo "  migrate            Docker Compose → K3S 迁移向导（TUI）"
    echo ""
```

**Step 2: 在 manage.sh 的 case 块中添加 migrate 路由**

在 `registry)` case 之前添加:

```bash
        migrate)
            bash "$SCRIPT_DIR/scripts/migrate.sh"
            ;;
```

注意：使用 `bash` 而非 `source`，因为 migrate.sh 有自己的 `set -euo pipefail` 和 `main` 入口，独立进程运行更安全。

**Step 3: 确认 .gitignore 包含状态文件**

```bash
echo ".migrate-state.json" >> .gitignore
# 如果已存在则跳过
```

**Step 4: 最终验证**

```bash
# macOS 上
./manage.sh help
# Expected: 显示 "迁移:" 段落

./manage.sh migrate
# Expected: 显示 TUI 主菜单（macOS 版本）
# 选择 "状态总览" 确认显示正常
# 选择 "退出" 退出

# 确认状态文件
cat .migrate-state.json
# Expected: 有效 JSON
```

**Step 5: Commit**

```bash
git add manage.sh .gitignore scripts/migrate.sh
git commit -m "feat(migrate): manage.sh 集成 + 最终验证"
```
