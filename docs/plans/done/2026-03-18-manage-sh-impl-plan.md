# manage.sh 管理脚本实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 创建一个菜单向导式管理脚本 `manage.sh`，支持 dev/docker/k3s 三种部署模式下的服务启停、日志查看、构建编译和运维操作。

**Architecture:** 单文件 bash 脚本，通过函数组织各功能模块。启动时自动检测部署模式（dev/docker/k3s），也支持 `--mode` 手动指定和命令行直接传参。所有持久化数据映射到项目目录下，不使用 Docker named volumes。

**Tech Stack:** Bash, Docker Compose, kubectl, Go build toolchain, Bun

---

## Task 1: 创建脚本骨架 — 配置常量、工具函数、模式检测

**Files:**
- Create: `manage.sh`

**Step 1: 创建脚本文件，写入 shebang、配置常量和颜色/工具函数**

```bash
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

# PLACEHOLDER_UTIL_FUNCTIONS
```

**Step 2: 添加工具函数（print_info, print_error, confirm, pause, header）**

在 `# PLACEHOLDER_UTIL_FUNCTIONS` 处追加：

```bash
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

# PLACEHOLDER_DEPENDENCY_CHECK
```

**Step 3: 添加依赖检查函数**

在 `# PLACEHOLDER_DEPENDENCY_CHECK` 处追加：

```bash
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

# PLACEHOLDER_MODE_DETECT
```

**Step 4: 添加模式检测函数**

在 `# PLACEHOLDER_MODE_DETECT` 处追加：

```bash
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
```

**Step 5: 赋予执行权限并验证语法**

Run: `chmod +x manage.sh && bash -n manage.sh && echo "语法检查通过"`
Expected: `语法检查通过`

**Step 6: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): 创建脚本骨架 — 配置常量、工具函数、模式检测"
```

---

## Task 2: 服务管理功能 — 启动、停止、重启、状态

**Files:**
- Modify: `manage.sh`

**Step 1: 添加 dev 模式服务管理函数**

在 `# PLACEHOLDER_SERVICE_FUNCTIONS` 处追加：

```bash
# === 服务管理 ===

ensure_dirs() {
    mkdir -p "$LOG_DIR" "$DATA_DIR/postgres" "$DATA_DIR/redis" "$BACKUP_DIR"
}

# --- dev 模式 ---
dev_start_infra() {
    print_step "启动基础设施容器 (postgres + redis)..."
    docker compose -f "$COMPOSE_FILE" up -d redis postgres
    print_info "基础设施已启动"
}

dev_stop_infra() {
    print_step "停止基础设施容器..."
    docker compose -f "$COMPOSE_FILE" stop redis postgres
    print_info "基础设施已停止"
}

dev_start() {
    ensure_dirs
    dev_start_infra
    if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        print_warn "$APP_NAME 已在运行 (PID: $(cat "$PID_FILE"))"
        return
    fi
    print_step "启动 $APP_NAME..."
    nohup "$APP_BINARY" --port "$APP_PORT" --log-dir "$LOG_DIR" > "$LOG_DIR/stdout.log" 2>&1 &
    echo $! > "$PID_FILE"
    sleep 1
    if kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        print_info "$APP_NAME 已启动 (PID: $(cat "$PID_FILE"))"
    else
        print_error "$APP_NAME 启动失败，请检查日志"
        rm -f "$PID_FILE"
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
    dev_stop_infra
}

dev_restart() {
    dev_stop
    sleep 1
    dev_start
}

dev_status() {
    echo ""
    if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        print_info "$APP_NAME 运行中 (PID: $(cat "$PID_FILE"))"
    else
        print_warn "$APP_NAME 未运行"
    fi
    echo ""
    print_step "基础设施容器状态："
    docker compose -f "$COMPOSE_FILE" ps redis postgres 2>/dev/null || print_warn "无法获取容器状态"
    echo ""
    print_step "健康检查："
    if curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
        print_info "API 健康检查通过"
    else
        print_warn "API 健康检查失败"
    fi
}

# PLACEHOLDER_DOCKER_SERVICE
```

**Step 2: 添加 docker 模式服务管理函数**

在 `# PLACEHOLDER_DOCKER_SERVICE` 处追加：

```bash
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

# PLACEHOLDER_K3S_SERVICE
```

**Step 3: 添加 k3s 模式服务管理函数**

在 `# PLACEHOLDER_K3S_SERVICE` 处追加：

```bash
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
    print_step "滚动重启..."
    kubectl -n "$K3S_NAMESPACE" rollout restart deployment/"$APP_NAME"
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s || true
    print_info "滚动重启完成"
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

# --- 统一调度 ---
do_start()   { "${CURRENT_MODE}_start"; }
do_stop()    { "${CURRENT_MODE}_stop"; }
do_restart() { "${CURRENT_MODE}_restart"; }
do_status()  { "${CURRENT_MODE}_status"; }

# PLACEHOLDER_LOG_FUNCTIONS
```

**Step 4: 验证语法**

Run: `bash -n manage.sh && echo "语法检查通过"`
Expected: `语法检查通过`

**Step 5: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): 添加三种模式的服务启停和状态管理"
```

---

## Task 3: 日志管理功能

**Files:**
- Modify: `manage.sh`

**Step 1: 添加日志管理函数**

在 `# PLACEHOLDER_LOG_FUNCTIONS` 处追加：

```bash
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
    esac
}

# PLACEHOLDER_BUILD_FUNCTIONS
```

**Step 2: 验证语法**

Run: `bash -n manage.sh && echo "语法检查通过"`
Expected: `语法检查通过`

**Step 3: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): 添加日志查看、错误过滤、关键字搜索功能"
```

---

## Task 4: 构建与编译功能

**Files:**
- Modify: `manage.sh`

**Step 1: 添加构建函数**

在 `# PLACEHOLDER_BUILD_FUNCTIONS` 处追加：

```bash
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
    local tag="${APP_NAME}:${version}"
    print_step "构建 Docker 镜像: $tag..."
    docker build -t "$tag" -t "${APP_NAME}:latest" .
    print_info "Docker 镜像构建完成: $tag"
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
```

**Step 2: 验证语法**

Run: `bash -n manage.sh && echo "语法检查通过"`
Expected: `语法检查通过`

**Step 3: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): 添加后端编译、前端构建、Docker 镜像构建功能"
```

---

## Task 5: 运维工具功能

**Files:**
- Modify: `manage.sh`

**Step 1: 添加运维工具函数**

在 `# PLACEHOLDER_OPS_FUNCTIONS` 处追加：

```bash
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
    if [[ "$CURRENT_MODE" == "docker" ]] || [[ "$CURRENT_MODE" == "dev" ]]; then
        print_step "Docker Compose 环境变量："
        docker compose -f "$COMPOSE_FILE" config 2>/dev/null | grep -A 20 "environment:" | head -25 || true
    fi
}

# PLACEHOLDER_MENUS
```

**Step 2: 验证语法**

Run: `bash -n manage.sh && echo "语法检查通过"`
Expected: `语法检查通过`

**Step 3: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): 添加数据库备份恢复、日志清理、磁盘检查等运维工具"
```

---

## Task 6: 菜单系统与命令行参数解析

**Files:**
- Modify: `manage.sh`

**Step 1: 添加子菜单函数**

在 `# PLACEHOLDER_MENUS` 处追加：

```bash
# === 菜单系统 ===

menu_service() {
    while true; do
        header "服务管理 [$(mode_label)]"
        echo "  1) 启动服务"
        echo "  2) 停止服务"
        echo "  3) 重启服务"
        echo "  4) 查看状态"
        if [[ "$CURRENT_MODE" == "dev" ]]; then
            echo "  5) 仅启动基础设施 (DB + Redis)"
            echo "  6) 仅停止基础设施"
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
                    dev) dev_start_infra; pause ;;
                    docker) docker_exec_shell ;;
                    k3s) k3s_exec_shell ;;
                esac
                ;;
            6)
                if [[ "$CURRENT_MODE" == "dev" ]]; then
                    dev_stop_infra; pause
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
        echo "  3) 清理日志"
        echo "  4) 磁盘空间检查"
        echo "  5) 健康检查"
        echo "  6) 查看配置"
        echo ""
        echo "  q) 返回上级"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) ops_backup_db; pause ;;
            2) ops_restore_db; pause ;;
            3) ops_clean_logs; pause ;;
            4) ops_disk_usage; pause ;;
            5) ops_health_check; pause ;;
            6) ops_show_config; pause ;;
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
    echo ""
    echo -en "${CYAN}请选择: ${NC}"
    read -r choice
    case "$choice" in
        1) CURRENT_MODE="dev" ;;
        2) CURRENT_MODE="docker" ;;
        3) CURRENT_MODE="k3s" ;;
        *) print_warn "无效选择"; return ;;
    esac
    check_dependencies
    print_info "已切换到: $(mode_label)"
}

show_main_menu() {
    while true; do
        header "$APP_NAME 管理工具 v$(get_version) [$(mode_label)]"
        echo "  1) 服务管理"
        echo "  2) 日志管理"
        echo "  3) 构建与编译"
        echo "  4) 运维工具"
        echo "  5) 切换模式"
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
            5) switch_mode ;;
            0) echo ""; print_info "再见！"; exit 0 ;;
            *) print_warn "无效选择" ;;
        esac
    done
}

# PLACEHOLDER_CLI_PARSER
```

**Step 2: 添加命令行参数解析和 main 入口**

在 `# PLACEHOLDER_CLI_PARSER` 处追加：

```bash
# === 命令行参数解析 ===

parse_args() {
    local cmd=""
    local extra_args=()

    while [[ $# -gt 0 ]]; do
        case "$1" in
            --mode=*)
                CURRENT_MODE="${1#*=}"
                if [[ ! "$CURRENT_MODE" =~ ^(dev|docker|k3s)$ ]]; then
                    print_error "无效模式: $CURRENT_MODE (可选: dev, docker, k3s)"
                    exit 1
                fi
                ;;
            start|stop|restart|status|logs|build|backup|health)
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
                *) print_error "无效构建目标: $target (可选: backend, frontend, all, docker)"; exit 1 ;;
            esac
            ;;
        backup) ops_backup_db ;;
        health) ops_health_check ;;
    esac
}

# === 入口 ===
parse_args "$@"
```

**Step 3: 验证语法**

Run: `bash -n manage.sh && echo "语法检查通过"`
Expected: `语法检查通过`

**Step 4: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): 添加菜单系统和命令行参数解析"
```

---

## Task 7: 创建 K3s 部署资源文件

**Files:**
- Create: `deploy/k3s/namespace.yaml`
- Create: `deploy/k3s/configmap.yaml`
- Create: `deploy/k3s/postgres.yaml`
- Create: `deploy/k3s/redis.yaml`
- Create: `deploy/k3s/deployment.yaml`
- Create: `deploy/k3s/service.yaml`
- Create: `deploy/k3s/ingress.yaml`

**Step 1: 创建 namespace.yaml**

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: new-api
```

**Step 2: 创建 configmap.yaml**

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: new-api-config
  namespace: new-api
data:
  SQL_DSN: "postgresql://root:123456@postgres:5432/new-api"
  REDIS_CONN_STRING: "redis://redis:6379"
  TZ: "Asia/Shanghai"
  ERROR_LOG_ENABLED: "true"
  BATCH_UPDATE_ENABLED: "true"
```

**Step 3: 创建 postgres.yaml**

```yaml
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: postgres
  namespace: new-api
spec:
  serviceName: postgres
  replicas: 1
  selector:
    matchLabels:
      app: postgres
  template:
    metadata:
      labels:
        app: postgres
    spec:
      containers:
        - name: postgres
          image: postgres:15
          ports:
            - containerPort: 5432
          env:
            - name: POSTGRES_USER
              value: "root"
            - name: POSTGRES_PASSWORD
              value: "123456"
            - name: POSTGRES_DB
              value: "new-api"
          volumeMounts:
            - name: pg-data
              mountPath: /var/lib/postgresql/data
      volumes:
        - name: pg-data
          hostPath:
            path: /opt/new-api/data/postgres
            type: DirectoryOrCreate
---
apiVersion: v1
kind: Service
metadata:
  name: postgres
  namespace: new-api
spec:
  selector:
    app: postgres
  ports:
    - port: 5432
      targetPort: 5432
```

**Step 4: 创建 redis.yaml**

```yaml
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: redis
  namespace: new-api
spec:
  serviceName: redis
  replicas: 1
  selector:
    matchLabels:
      app: redis
  template:
    metadata:
      labels:
        app: redis
    spec:
      containers:
        - name: redis
          image: redis:latest
          ports:
            - containerPort: 6379
          volumeMounts:
            - name: redis-data
              mountPath: /data
      volumes:
        - name: redis-data
          hostPath:
            path: /opt/new-api/data/redis
            type: DirectoryOrCreate
---
apiVersion: v1
kind: Service
metadata:
  name: redis
  namespace: new-api
spec:
  selector:
    app: redis
  ports:
    - port: 6379
      targetPort: 6379
```

**Step 5: 创建 deployment.yaml**

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: new-api
  namespace: new-api
spec:
  replicas: 1
  selector:
    matchLabels:
      app: new-api
  template:
    metadata:
      labels:
        app: new-api
    spec:
      containers:
        - name: new-api
          image: calciumion/new-api:latest
          args: ["--log-dir", "/app/logs"]
          ports:
            - containerPort: 3000
          envFrom:
            - configMapRef:
                name: new-api-config
          volumeMounts:
            - name: app-data
              mountPath: /data
            - name: app-logs
              mountPath: /app/logs
          readinessProbe:
            httpGet:
              path: /api/status
              port: 3000
            initialDelaySeconds: 10
            periodSeconds: 10
          livenessProbe:
            httpGet:
              path: /api/status
              port: 3000
            initialDelaySeconds: 30
            periodSeconds: 30
      volumes:
        - name: app-data
          hostPath:
            path: /opt/new-api/data/new-api
            type: DirectoryOrCreate
        - name: app-logs
          hostPath:
            path: /opt/new-api/logs
            type: DirectoryOrCreate
```

**Step 6: 创建 service.yaml**

```yaml
apiVersion: v1
kind: Service
metadata:
  name: new-api
  namespace: new-api
spec:
  selector:
    app: new-api
  ports:
    - port: 3000
      targetPort: 3000
  type: ClusterIP
```

**Step 7: 创建 ingress.yaml**

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: new-api
  namespace: new-api
  annotations:
    # 根据实际 Ingress Controller 调整
    # traefik.ingress.kubernetes.io/router.entrypoints: websecure
spec:
  rules:
    - host: api.example.com  # 修改为实际域名
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: new-api
                port:
                  number: 3000
```

**Step 8: Commit**

```bash
git add deploy/k3s/
git commit -m "feat(deploy): 添加 K3s 部署资源文件（namespace/configmap/postgres/redis/deployment/service/ingress）"
```

---

## Task 8: 更新 docker-compose.yml — 使用 hostPath 卷映射

**Files:**
- Modify: `docker-compose.yml`

**Step 1: 将 postgres volumes 从 named volume 改为 hostPath**

将 `docker-compose.yml` 中：
```yaml
    volumes:
      - pg_data:/var/lib/postgresql/data
```
改为：
```yaml
    volumes:
      - ./data/postgres:/var/lib/postgresql/data
```

**Step 2: 为 redis 添加持久化卷**

在 redis 服务中添加：
```yaml
    volumes:
      - ./data/redis:/data
```

**Step 3: 删除底部的 named volumes 定义**

删除：
```yaml
volumes:
  pg_data:
#  mysql_data:
```

**Step 4: 同步更新 mysql 注释块的 volumes（如有）**

将注释中的 `mysql_data:/var/lib/mysql` 改为 `./data/mysql:/var/lib/mysql`。

**Step 5: Commit**

```bash
git add docker-compose.yml
git commit -m "refactor(docker): 将 named volumes 改为 hostPath 映射到项目目录"
```

---

## Task 9: 端到端验证

**Step 1: 语法检查**

Run: `bash -n manage.sh && echo "OK"`
Expected: `OK`

**Step 2: 帮助信息验证（无参数启动不报错）**

Run: `echo "0" | bash manage.sh --mode=dev`
Expected: 显示主菜单后正常退出

**Step 3: 命令行模式验证**

Run: `bash manage.sh --mode=dev status`
Expected: 显示 dev 模式状态信息（即使服务未运行也不应报错退出）

**Step 4: K3s yaml 语法验证（如有 kubectl）**

Run: `kubectl --dry-run=client -f deploy/k3s/ apply 2>&1 || echo "kubectl 不可用，跳过"`

**Step 5: 最终 Commit**

```bash
git add -A
git commit -m "feat(manage): manage.sh 管理脚本完成，支持 dev/docker/k3s 三种模式"
```
