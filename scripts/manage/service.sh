#!/usr/bin/env bash
# scripts/manage/service.sh — 服务管理

# === dev 模式 ===

dev_ensure_infra() {
    if ! check_cmd docker; then
        print_error "docker 未安装，无法启动开发基础设施"
        return 1
    fi
    print_step "启动开发基础设施（PG + Redis）..."
    ./dev.sh init-env || return 1
    docker compose --env-file .env.local -f "$DEV_COMPOSE_FILE" up -d || return 1
    print_info "基础设施已就绪（PG: localhost:5432, Redis: localhost:6379）"
}

dev_stop_infra() {
    if ! check_cmd docker; then
        return 0
    fi
    local running=0
    for pf in "$PID_FILE" "$PANEL_PID_FILE" "$DOCS_PID_FILE"; do
        if [[ -f "$pf" ]] && kill -0 "$(cat "$pf")" 2>/dev/null; then
            running=$((running + 1))
        fi
    done
    if (( running == 0 )); then
        if [[ ! -f .env.local ]]; then
            print_info "未找到 .env.local，跳过开发基础设施关闭"
            return 0
        fi
        print_step "关闭开发基础设施..."
        docker compose --env-file .env.local -f "$DEV_COMPOSE_FILE" down || return 1
        print_info "基础设施已关闭"
    else
        print_info "仍有 $running 个服务运行中，保留基础设施"
    fi
}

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
    local target="${1:-new-api}"

    case "$target" in
        new-api)
            dev_ensure_infra || return 1
            ensure_dirs
            if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
                print_warn "$APP_NAME 已在运行 (PID: $(cat "$PID_FILE"))"
                return
            fi
            if ! check_cmd go; then
                print_error "go 未安装，无法启动开发模式"
                return 1
            fi
            if ! check_cmd bun; then
                print_error "bun 未安装，无法启动开发模式"
                return 1
            fi
            dev_install_deps
            dev_build
            print_step "启动 $APP_NAME..."
            (
                set -a
                source ./.env.local || exit 1
                set +a
                exec nohup "$APP_BINARY" --port "$APP_PORT" --log-dir "$LOG_DIR"
            ) > "$LOG_DIR/stdout.log" 2>&1 &
            echo $! > "$PID_FILE"
            sleep 1
            if kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
                print_info "$APP_NAME 已启动 (PID: $(cat "$PID_FILE"))"
                print_info "访问地址: http://localhost:${APP_PORT}"
            else
                print_error "$APP_NAME 启动失败，请检查日志: $LOG_DIR/stdout.log"
                rm -f "$PID_FILE"
            fi
            ;;
        panel)
            panel_dev_start
            ;;
        docs)
            docs_dev_start
            ;;
        all)
            dev_start new-api || return 1
            panel_dev_start
            docs_dev_start
            ;;
        *)
            print_error "未知目标: $target (可选: new-api, panel, docs, all)"
            return 1
            ;;
    esac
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

# === dev 模式: panel ===

panel_dev_build() {
    if ! check_cmd go; then
        print_error "go 未安装，无法编译 panel"
        return 1
    fi
    local version
    version=$(get_version)
    print_step "编译 panel 后端 (version: $version)..."
    (cd "$PANEL_DIR" && go build -o panel .)
    print_info "panel 编译完成: $PANEL_BINARY"
}

panel_dev_start() {
    dev_ensure_infra || return 1
    ensure_dirs
    mkdir -p "$DATA_DIR/panel"

    if [[ -f "$PANEL_PID_FILE" ]] && kill -0 "$(cat "$PANEL_PID_FILE")" 2>/dev/null; then
        print_warn "panel 已在运行 (PID: $(cat "$PANEL_PID_FILE"))"
        return
    fi

    if check_cmd bun && [[ -d "$PANEL_DIR/web" ]]; then
        (cd "$PANEL_DIR/web" && bun install)
    fi

    panel_dev_build || return 1

    print_step "启动 panel..."
    (
        orig_newapi_db_dsn="${NEWAPI_DB_DSN:-}"
        set -a
        source ./.env.local || exit 1
        set +a
        export NEWAPI_DB_DSN="${orig_newapi_db_dsn:-${NEWAPI_DB_DSN:-${SQL_DSN:?}}}"
        export MONITOR_SQLITE_PATH="$DATA_DIR/panel/monitor.db"
        exec nohup "$PANEL_BINARY"
    ) > "$LOG_DIR/panel-stdout.log" 2>&1 &
    echo $! > "$PANEL_PID_FILE"
    sleep 1
    if [[ -f "$PANEL_PID_FILE" ]] && kill -0 "$(cat "$PANEL_PID_FILE")" 2>/dev/null; then
        print_info "panel 已启动 (PID: $(cat "$PANEL_PID_FILE"))"
        print_info "访问地址: http://localhost:${PANEL_PORT}"
    else
        print_error "panel 启动失败，请检查日志: $LOG_DIR/panel-stdout.log"
        rm -f "$PANEL_PID_FILE"
    fi
}

panel_dev_start_frontend() {
    if [[ -f "$PANEL_FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$PANEL_FRONTEND_PID_FILE")" 2>/dev/null; then
        print_warn "panel 前端开发服务器已在运行 (PID: $(cat "$PANEL_FRONTEND_PID_FILE"))"
        return
    fi
    if ! check_cmd bun; then
        print_error "bun 未安装"
        return 1
    fi
    (cd "$PANEL_DIR/web" && bun install)
    print_step "启动 panel 前端开发服务器..."
    (cd "$PANEL_DIR/web" && nohup bun run dev --port 5174 > "../../$LOG_DIR/panel-frontend-dev.log" 2>&1 &
     echo $! > "../../$PANEL_FRONTEND_PID_FILE")
    sleep 2
    if [[ -f "$PANEL_FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$PANEL_FRONTEND_PID_FILE")" 2>/dev/null; then
        print_info "panel 前端开发服务器已启动 (PID: $(cat "$PANEL_FRONTEND_PID_FILE"))"
        print_info "panel 前端热重载: http://localhost:5174"
    else
        print_error "panel 前端开发服务器启动失败，请检查日志: $LOG_DIR/panel-frontend-dev.log"
        rm -f "$PANEL_FRONTEND_PID_FILE"
    fi
}

panel_dev_stop() {
    if [[ -f "$PANEL_FRONTEND_PID_FILE" ]]; then
        local pid
        pid=$(cat "$PANEL_FRONTEND_PID_FILE")
        if kill -0 "$pid" 2>/dev/null; then
            print_step "停止 panel 前端开发服务器 (PID: $pid)..."
            kill "$pid" 2>/dev/null || true
            sleep 1
            kill -9 "$pid" 2>/dev/null || true
            print_info "panel 前端开发服务器已停止"
        fi
        rm -f "$PANEL_FRONTEND_PID_FILE"
    fi
    if [[ -f "$PANEL_PID_FILE" ]]; then
        local pid
        pid=$(cat "$PANEL_PID_FILE")
        if kill -0 "$pid" 2>/dev/null; then
            print_step "停止 panel (PID: $pid)..."
            kill "$pid"
            sleep 2
            if kill -0 "$pid" 2>/dev/null; then
                kill -9 "$pid" 2>/dev/null || true
            fi
            print_info "panel 已停止"
        else
            print_warn "panel PID $pid 不存在，清理 PID 文件"
        fi
        rm -f "$PANEL_PID_FILE"
    else
        print_warn "panel 未在运行（无 PID 文件）"
    fi
}

# === dev 模式: docs-site ===

docs_dev_start() {
    if [[ -f "$DOCS_PID_FILE" ]] && kill -0 "$(cat "$DOCS_PID_FILE")" 2>/dev/null; then
        print_warn "docs-site 已在运行 (PID: $(cat "$DOCS_PID_FILE"))"
        return
    fi
    if ! check_cmd bun; then
        print_error "bun 未安装"
        return 1
    fi
    print_step "启动 docs-site 开发服务器..."
    (cd "$DOCS_DIR" && bun install)
    (cd "$DOCS_DIR" && nohup bun run dev --port "$DOCS_PORT" > "../$LOG_DIR/docs-dev.log" 2>&1 &
     echo $! > "../$DOCS_PID_FILE")
    sleep 2
    if [[ -f "$DOCS_PID_FILE" ]] && kill -0 "$(cat "$DOCS_PID_FILE")" 2>/dev/null; then
        print_info "docs-site 已启动 (PID: $(cat "$DOCS_PID_FILE"))"
        print_info "访问地址: http://localhost:${DOCS_PORT}"
    else
        print_error "docs-site 启动失败，请检查日志: $LOG_DIR/docs-dev.log"
        rm -f "$DOCS_PID_FILE"
    fi
}

docs_dev_stop() {
    if [[ -f "$DOCS_PID_FILE" ]]; then
        local pid
        pid=$(cat "$DOCS_PID_FILE")
        if kill -0 "$pid" 2>/dev/null; then
            print_step "停止 docs-site (PID: $pid)..."
            kill "$pid" 2>/dev/null || true
            sleep 1
            kill -9 "$pid" 2>/dev/null || true
            print_info "docs-site 已停止"
        fi
        rm -f "$DOCS_PID_FILE"
    else
        print_warn "docs-site 未在运行（无 PID 文件）"
    fi
}

dev_stop() {
    local target="${1:-new-api}"

    case "$target" in
        new-api)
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
            dev_stop_infra
            ;;
        panel)
            panel_dev_stop
            ;;
        docs)
            docs_dev_stop
            ;;
        all)
            dev_stop new-api
            panel_dev_stop
            docs_dev_stop
            dev_stop_infra
            ;;
        *)
            print_error "未知目标: $target (可选: new-api, panel, docs, all)"
            return 1
            ;;
    esac
}

dev_restart() {
    local target="${1:-new-api}"
    dev_stop "$target"
    sleep 1
    dev_start "$target"
}

dev_status() {
    echo ""
    # 基础设施状态
    if check_cmd docker; then
        print_step "开发基础设施："
        docker compose --env-file .env.local -f "$DEV_COMPOSE_FILE" ps -a 2>/dev/null || print_warn "dev compose 未运行"
        echo ""
    fi
    # new-api 状态
    if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        print_info "$APP_NAME 运行中 (PID: $(cat "$PID_FILE"))"
    else
        print_warn "$APP_NAME 未运行"
    fi
    if [[ -f "$FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$FRONTEND_PID_FILE")" 2>/dev/null; then
        print_info "new-api 前端开发服务器运行中 (PID: $(cat "$FRONTEND_PID_FILE"))"
    fi
    # panel 状态
    if [[ -f "$PANEL_PID_FILE" ]] && kill -0 "$(cat "$PANEL_PID_FILE")" 2>/dev/null; then
        print_info "panel 运行中 (PID: $(cat "$PANEL_PID_FILE"))"
    else
        print_warn "panel 未运行"
    fi
    if [[ -f "$PANEL_FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$PANEL_FRONTEND_PID_FILE")" 2>/dev/null; then
        print_info "panel 前端开发服务器运行中 (PID: $(cat "$PANEL_FRONTEND_PID_FILE"))"
    fi
    # docs 状态
    if [[ -f "$DOCS_PID_FILE" ]] && kill -0 "$(cat "$DOCS_PID_FILE")" 2>/dev/null; then
        print_info "docs-site 运行中 (PID: $(cat "$DOCS_PID_FILE"))"
    else
        print_warn "docs-site 未运行"
    fi
    echo ""
    print_step "健康检查："
    if curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
        print_info "new-api 健康检查通过"
    else
        print_warn "new-api 健康检查失败"
    fi
    if curl -sf "http://localhost:${PANEL_PORT}/api/health" >/dev/null 2>&1; then
        print_info "panel 健康检查通过"
    else
        print_warn "panel 健康检查失败（可能未启动）"
    fi
}

# === docker 模式 ===

# 可用服务及其 profile 映射
# 核心服务（无 profile）: new-api, redis, postgres
# 可选服务（有 profile）: panel(panel), docs-site(docs)
DOCKER_PROFILE_SERVICES=()
DOCKER_CORE_SERVICES=("new-api" "new-api-3001" "redis" "postgres")

# 静默执行 docker compose 命令，失败时输出错误信息
_docker_compose_quiet() {
    local output
    if ! output=$(docker compose "$@" 2>&1); then
        echo "$output" >&2
        return 1
    fi
}

# 将服务名映射为镜像地址（用于 docker pull 精确拉取单个镜像）
_docker_resolve_image() {
    local svc="$1"
    case "$svc" in
        new-api)      echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api:${IMAGE_TAG:-latest}" ;;
        new-api-3001) echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api:${IMAGE_TAG_3001:-latest}" ;;
        panel)        echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api-panel:${PANEL_IMAGE_TAG:-latest}" ;;
        docs-site)    echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api-docs:${DOCS_IMAGE_TAG:-latest}" ;;
        *)            echo "" ;;
    esac
}

# 将用户友好名称映射为 compose 服务名和 profile
_docker_resolve_target() {
    local target="$1"
    case "$target" in
        3000|new-api)      echo "new-api" ;;
        3001|new-api-3001) echo "new-api-3001" ;;
        panel)             echo "panel panel" ;;
        docs|doc)          echo "docs-site docs" ;;
        redis)             echo "redis" ;;
        postgres|pg)       echo "postgres" ;;
        *)                 echo "" ;;
    esac
}

docker_start() {
    ensure_dirs
    local target="${1:-}"

    if [[ -z "$target" ]]; then
        # 默认：只启动核心服务
        print_step "启动核心服务 (new-api + postgres + redis)..."
        docker compose -f "$COMPOSE_FILE" up -d
        print_info "核心服务已启动"
    elif [[ "$target" == "all" ]]; then
        # 全部启动（含 panel + docs）
        print_step "启动全部服务..."
        COMPOSE_PROFILES=panel,docs docker compose -f "$COMPOSE_FILE" up -d
        print_info "全部服务已启动"
    else
        local resolved
        resolved=$(_docker_resolve_target "$target")
        if [[ -z "$resolved" ]]; then
            print_error "未知服务: $target (可选: new-api, redis, postgres, panel, docs, all)"
            return 1
        fi
        local svc profile
        svc=$(echo "$resolved" | awk '{print $1}')
        profile=$(echo "$resolved" | awk '{print $2}')
        if [[ -n "$profile" ]]; then
            print_step "启动 $svc..."
            COMPOSE_PROFILES="$profile" docker compose -f "$COMPOSE_FILE" up -d "$svc"
        else
            print_step "启动 $svc..."
            docker compose -f "$COMPOSE_FILE" up -d "$svc"
        fi
        print_info "$svc 已启动"
    fi
}

docker_stop() {
    local target="${1:-}"

    if [[ -z "$target" ]]; then
        print_step "停止核心服务..."
        docker compose -f "$COMPOSE_FILE" down
        print_info "核心服务已停止"
    elif [[ "$target" == "all" ]]; then
        print_step "停止全部服务..."
        COMPOSE_PROFILES=panel,docs docker compose -f "$COMPOSE_FILE" down
        print_info "全部服务已停止"
    else
        local resolved
        resolved=$(_docker_resolve_target "$target")
        if [[ -z "$resolved" ]]; then
            print_error "未知服务: $target (可选: new-api, redis, postgres, panel, docs, all)"
            return 1
        fi
        local svc profile
        svc=$(echo "$resolved" | awk '{print $1}')
        profile=$(echo "$resolved" | awk '{print $2}')
        print_step "停止 $svc..."
        if [[ -n "$profile" ]]; then
            COMPOSE_PROFILES="$profile" docker compose -f "$COMPOSE_FILE" stop "$svc"
            COMPOSE_PROFILES="$profile" docker compose -f "$COMPOSE_FILE" rm -f "$svc"
        else
            docker compose -f "$COMPOSE_FILE" stop "$svc"
        fi
        print_info "$svc 已停止"
    fi
}

docker_restart() {
    local target="${1:-}"

    if [[ -z "$target" ]]; then
        print_step "重启核心服务..."
        docker compose -f "$COMPOSE_FILE" restart
        print_info "核心服务已重启"
    elif [[ "$target" == "all" ]]; then
        print_step "重启全部服务..."
        COMPOSE_PROFILES=panel,docs docker compose -f "$COMPOSE_FILE" restart
        print_info "全部服务已重启"
    else
        local resolved
        resolved=$(_docker_resolve_target "$target")
        if [[ -z "$resolved" ]]; then
            print_error "未知服务: $target (可选: new-api, redis, postgres, panel, docs, all)"
            return 1
        fi
        local svc profile
        svc=$(echo "$resolved" | awk '{print $1}')
        profile=$(echo "$resolved" | awk '{print $2}')
        print_step "重启 $svc..."
        if [[ -n "$profile" ]]; then
            COMPOSE_PROFILES="$profile" docker compose -f "$COMPOSE_FILE" restart "$svc"
        else
            docker compose -f "$COMPOSE_FILE" restart "$svc"
        fi
        print_info "$svc 已重启"
    fi
}

docker_deploy() {
    local target="${1:-}"

    registry_login || return 1

    # podman-compose pull 会拉取所有活跃服务的镜像，无法精确指定单个服务
    # 因此使用 docker pull 直接拉取目标镜像，再用 compose up -d 更新容器
    if [[ -z "$target" ]]; then
        local img
        img=$(_docker_resolve_image "new-api")
        print_step "拉取并更新核心服务 (new-api)..."
        docker pull "$img"
        _docker_compose_quiet -f "$COMPOSE_FILE" up -d new-api
        print_info "new-api 已更新"
    elif [[ "$target" == "all" ]]; then
        print_step "拉取并更新全部服务..."
        local svc img
        for svc in new-api panel docs-site; do
            img=$(_docker_resolve_image "$svc")
            [[ -n "$img" ]] && docker pull "$img"
        done
        COMPOSE_PROFILES=panel,docs _docker_compose_quiet -f "$COMPOSE_FILE" up -d
        print_info "全部服务已更新"
    else
        local resolved
        resolved=$(_docker_resolve_target "$target")
        if [[ -z "$resolved" ]]; then
            print_error "未知服务: $target (可选: new-api, panel, docs, all)"
            return 1
        fi
        local svc profile img
        svc=$(echo "$resolved" | awk '{print $1}')
        profile=$(echo "$resolved" | awk '{print $2}')
        img=$(_docker_resolve_image "$svc")
        print_step "拉取并更新 $svc..."
        [[ -n "$img" ]] && docker pull "$img"
        if [[ -n "$profile" ]]; then
            COMPOSE_PROFILES="$profile" _docker_compose_quiet -f "$COMPOSE_FILE" up -d "$svc"
        else
            _docker_compose_quiet -f "$COMPOSE_FILE" up -d "$svc"
        fi
        print_info "$svc 已更新"
    fi
}

docker_status() {
    echo ""
    print_step "服务状态："
    docker compose -f "$COMPOSE_FILE" ps -a
    echo ""
    print_step "健康检查："
    if curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
        print_info "new-api (3000) 健康检查通过"
    else
        print_warn "new-api (3000) 健康检查失败"
    fi
    if curl -sf "$HEALTH_URL_3001" >/dev/null 2>&1; then
        print_info "new-api-3001 (3001) 健康检查通过"
    else
        print_warn "new-api-3001 (3001) 健康检查失败（可能未启动）"
    fi
}

docker_exec_shell() {
    print_step "进入 $APP_NAME 容器..."
    docker exec -it "$APP_NAME" sh
}

_docker_check_image_tag() {
    local svc="$1"
    case "$svc" in
        new-api)
            if [[ -z "${IMAGE_TAG:-}" ]]; then
                print_error "IMAGE_TAG 未设置，请先在 .env 中配置版本号"
                return 1
            fi
            ;;
        new-api-3001)
            if [[ -z "${IMAGE_TAG_3001:-}" ]]; then
                if ! grep -q "^IMAGE_TAG_3001=" "$SCRIPT_DIR/.env" 2>/dev/null; then
                    echo "IMAGE_TAG_3001=" >> "$SCRIPT_DIR/.env"
                    print_warn "已在 .env 中添加 IMAGE_TAG_3001 变量，请填写版本号后重试"
                else
                    print_error "IMAGE_TAG_3001 为空，请在 .env 中填写版本号"
                fi
                return 1
            fi
            ;;
    esac
    return 0
}

docker_pull() {
    local target="${1:-}"

    if [[ -z "$target" || "$target" == "all" ]]; then
        local svc
        for svc in new-api new-api-3001; do
            _docker_check_image_tag "$svc" || return 1
        done
    else
        local resolved
        resolved=$(_docker_resolve_target "$target")
        if [[ -z "$resolved" ]]; then
            print_error "未知目标: $target (可选: 3000, 3001, all)"
            return 1
        fi
        local svc
        svc=$(echo "$resolved" | awk '{print $1}')
        _docker_check_image_tag "$svc" || return 1
    fi

    registry_login || return 1

    if [[ -z "$target" || "$target" == "all" ]]; then
        print_step "拉取所有 new-api 镜像..."
        local svc img
        for svc in new-api new-api-3001; do
            img=$(_docker_resolve_image "$svc")
            if [[ -n "$img" ]]; then
                print_step "拉取 $svc: $img"
                docker pull "$img"
            fi
        done
        print_info "镜像拉取完成"
    else
        local img
        img=$(_docker_resolve_image "$svc")
        if [[ -z "$img" ]]; then
            print_error "无法解析 $svc 的镜像地址"
            return 1
        fi
        print_step "拉取 $svc: $img"
        docker pull "$img"
        print_info "$svc 镜像拉取完成"
    fi
}

# === k3s 模式 ===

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
    local target="${1:-all}"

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

# === k3d 模式 ===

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

# === 统一调度 ===

do_start()   { "${CURRENT_MODE}_start" "$@"; }
do_stop()    { "${CURRENT_MODE}_stop" "$@"; }
do_restart() { "${CURRENT_MODE}_restart" "$@"; }
do_status()  { "${CURRENT_MODE}_status"; }
do_deploy()  { "${CURRENT_MODE}_deploy" "$@"; }
