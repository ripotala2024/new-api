# 开发环境混合模式 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 实现 docker-compose 开发/生产双环境，开发时基础设施（PG/Redis）容器化，应用服务（new-api/panel/docs）本机源码运行。

**Architecture:** 新增 `docker-compose.dev.yml` 只含 PG+Redis；扩展 `manage.sh` dev 模式支持 target 参数路由到 new-api/panel/docs 三个服务的独立启停；每个服务独立 PID 文件管理。

**Tech Stack:** Docker Compose, Bash, Go, Bun/Vite, VitePress

---

### Task 1: 新建 docker-compose.dev.yml

**Files:**
- Create: `docker-compose.dev.yml`

**Step 1: 创建文件**

```yaml
# 开发环境：只有基础设施（PG + Redis）
# 用法: docker compose -f docker-compose.dev.yml up -d

services:
  redis:
    image: redis:latest
    container_name: redis
    ports:
      - "6379:6379"
    volumes:
      - ./data/redis:/data

  postgres:
    image: postgres:15
    container_name: postgres
    environment:
      POSTGRES_USER: root
      POSTGRES_PASSWORD: 123456
      POSTGRES_DB: new-api
    ports:
      - "5432:5432"
    volumes:
      - ./data/postgres:/var/lib/postgresql/data
```

**Step 2: 验证文件语法**

Run: `docker compose -f docker-compose.dev.yml config --quiet`
Expected: 无输出，退出码 0

**Step 3: Commit**

```bash
git add docker-compose.dev.yml
git commit -m "feat: 新增开发环境 docker-compose.dev.yml（仅 PG+Redis）"
```

---

### Task 2: scripts/common.sh 新增常量

**Files:**
- Modify: `scripts/common.sh:11-25`（配置常量区域）

**Step 1: 在 `FRONTEND_PID_FILE` 行（第12行）之后、`LOG_DIR` 行（第13行）之前插入新常量**

在 `scripts/common.sh` 的配置常量区域，`MODE_FILE` 行（第25行）之后追加：

```bash
# --- Dev 模式：Panel / Docs ---
PANEL_DIR="./panel"
PANEL_BINARY="./panel/panel"
PANEL_PORT=9090
PANEL_PID_FILE="./panel.pid"
PANEL_FRONTEND_PID_FILE="./panel-frontend-dev.pid"
DOCS_DIR="./docs-site"
DOCS_PID_FILE="./docs-dev.pid"
DOCS_PORT=5175
DEV_COMPOSE_FILE="./docker-compose.dev.yml"
```

**Step 2: 验证脚本语法**

Run: `bash -n scripts/common.sh`
Expected: 无输出，退出码 0

**Step 3: Commit**

```bash
git add scripts/common.sh
git commit -m "feat: common.sh 新增 panel/docs/dev-compose 常量"
```

---

### Task 3: scripts/service.sh 新增基础设施管理函数

**Files:**
- Modify: `scripts/service.sh`（在 `# === dev 模式 ===` 区域，`dev_install_deps()` 之前插入）

**Step 1: 在第4行（`# === dev 模式 ===`）之后插入两个函数**

```bash
dev_ensure_infra() {
    if ! check_cmd docker; then
        print_error "docker 未安装，无法启动开发基础设施"
        return 1
    fi
    print_step "启动开发基础设施（PG + Redis）..."
    docker compose -f "$DEV_COMPOSE_FILE" up -d
    print_info "基础设施已就绪（PG: localhost:5432, Redis: localhost:6379）"
}

dev_stop_infra() {
    if ! check_cmd docker; then
        return 0
    fi
    # 仅当没有其他 dev 服务在运行时才关闭基础设施
    local running=0
    for pf in "$PID_FILE" "$PANEL_PID_FILE" "$DOCS_PID_FILE"; do
        if [[ -f "$pf" ]] && kill -0 "$(cat "$pf")" 2>/dev/null; then
            running=$((running + 1))
        fi
    done
    if (( running == 0 )); then
        print_step "关闭开发基础设施..."
        docker compose -f "$DEV_COMPOSE_FILE" down
        print_info "基础设施已关闭"
    else
        print_info "仍有 $running 个服务运行中，保留基础设施"
    fi
}
```

**Step 2: 验证脚本语法**

Run: `bash -n scripts/service.sh`
Expected: 无输出，退出码 0

**Step 3: Commit**

```bash
git add scripts/service.sh
git commit -m "feat: 新增 dev_ensure_infra/dev_stop_infra 基础设施管理"
```

---

### Task 4: scripts/service.sh 新增 panel dev 启停函数

**Files:**
- Modify: `scripts/service.sh`（在 `dev_stop_frontend_dev()` 函数之后、`dev_stop()` 之前插入）

**Step 1: 在 `dev_stop_frontend_dev()` 结束（第99行 `}`）之后插入 panel 相关函数**

```bash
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
    dev_ensure_infra
    ensure_dirs
    mkdir -p "$DATA_DIR/panel"

    if [[ -f "$PANEL_PID_FILE" ]] && kill -0 "$(cat "$PANEL_PID_FILE")" 2>/dev/null; then
        print_warn "panel 已在运行 (PID: $(cat "$PANEL_PID_FILE"))"
        return
    fi

    # 安装前端依赖
    if check_cmd bun; then
        (cd "$PANEL_DIR/web" && bun install)
    fi

    # 编译后端
    panel_dev_build || return 1

    # 启动后端
    print_step "启动 panel..."
    (cd "$PANEL_DIR" && \
        NEWAPI_DB_DSN="${NEWAPI_DB_DSN:-${SQL_DSN}}" \
        MONITOR_SQLITE_PATH="$SCRIPT_DIR/$DATA_DIR/panel/monitor.db" \
        nohup ./panel > "$SCRIPT_DIR/$LOG_DIR/panel-stdout.log" 2>&1 &
        echo $! > "$SCRIPT_DIR/$PANEL_PID_FILE")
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
    (cd "$PANEL_DIR/web" && nohup bun run dev --port 5174 > "$SCRIPT_DIR/$LOG_DIR/panel-frontend-dev.log" 2>&1 &
     echo $! > "$SCRIPT_DIR/$PANEL_FRONTEND_PID_FILE")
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
        print_warn "panel 未在运行"
    fi
    # 停止前端 dev server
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
}
```

**Step 2: 验证脚本语法**

Run: `bash -n scripts/service.sh`
Expected: 无输出，退出码 0

**Step 3: Commit**

```bash
git add scripts/service.sh
git commit -m "feat: 新增 panel dev 模式启停函数"
```

---

### Task 5: scripts/service.sh 新增 docs-site dev 启停函数

**Files:**
- Modify: `scripts/service.sh`（在 panel_dev_stop() 之后、dev_stop() 之前插入）

**Step 1: 在 panel_dev_stop() 结束后插入 docs 相关函数**

```bash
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
    (cd "$DOCS_DIR" && bun install && nohup bun run dev --port "$DOCS_PORT" > "$SCRIPT_DIR/$LOG_DIR/docs-dev.log" 2>&1 &
     echo $! > "$SCRIPT_DIR/$DOCS_PID_FILE")
    sleep 2
    if [[ -f "$DOCS_PID_FILE" ]] && kill -0 "$(cat "$DOCS_PID_FILE")" 2>/dev/null; then
        print_info "docs-site 已启动 (PID: $(cat "$DOCS_PID_FILE"))"
        print_info "文档站: http://localhost:${DOCS_PORT}"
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
        print_warn "docs-site 未在运行"
    fi
}
```

**Step 2: 验证脚本语法**

Run: `bash -n scripts/service.sh`
Expected: 无输出，退出码 0

**Step 3: Commit**

```bash
git add scripts/service.sh
git commit -m "feat: 新增 docs-site dev 模式启停函数"
```

---

### Task 6: 修改 dev_start / dev_stop / dev_restart / dev_status 支持 target 路由

**Files:**
- Modify: `scripts/service.sh:26-149`（现有 dev_start, dev_stop, dev_restart, dev_status 函数）

**Step 1: 重写 dev_start() 支持 target 参数**

将现有 `dev_start()` 函数（第26-61行）替换为：

```bash
dev_start() {
    local target="${1:-new-api}"

    case "$target" in
        new-api)
            dev_ensure_infra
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
            ;;
        panel)
            panel_dev_start
            ;;
        docs)
            docs_dev_start
            ;;
        all)
            dev_start new-api
            panel_dev_start
            docs_dev_start
            ;;
        *)
            print_error "未知目标: $target (可选: new-api, panel, docs, all)"
            return 1
            ;;
    esac
}
```

**Step 2: 重写 dev_stop() 支持 target 参数**

将现有 `dev_stop()` 函数（第101-122行）替换为：

```bash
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
```

**Step 3: 重写 dev_restart() 支持 target 参数**

将现有 `dev_restart()` 函数（第124-128行）替换为：

```bash
dev_restart() {
    local target="${1:-new-api}"
    dev_stop "$target"
    sleep 1
    dev_start "$target"
}
```

**Step 4: 重写 dev_status() 显示所有服务状态**

将现有 `dev_status()` 函数（第130-149行）替换为：

```bash
dev_status() {
    echo ""
    header "Dev 模式服务状态"

    # 基础设施状态
    if check_cmd docker && docker compose -f "$DEV_COMPOSE_FILE" ps --status running 2>/dev/null | grep -q 'postgres\|redis'; then
        print_info "基础设施（PG + Redis）运行中"
        docker compose -f "$DEV_COMPOSE_FILE" ps --format "table {{.Name}}\t{{.Status}}\t{{.Ports}}" 2>/dev/null
    else
        print_warn "基础设施未运行"
    fi
    echo ""

    # new-api 状态
    if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
        print_info "new-api 运行中 (PID: $(cat "$PID_FILE"), port: $APP_PORT)"
    else
        print_warn "new-api 未运行"
    fi
    if [[ -f "$FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$FRONTEND_PID_FILE")" 2>/dev/null; then
        print_info "new-api 前端 dev server 运行中 (PID: $(cat "$FRONTEND_PID_FILE"))"
    fi

    # panel 状态
    if [[ -f "$PANEL_PID_FILE" ]] && kill -0 "$(cat "$PANEL_PID_FILE")" 2>/dev/null; then
        print_info "panel 运行中 (PID: $(cat "$PANEL_PID_FILE"), port: $PANEL_PORT)"
    else
        print_warn "panel 未运行"
    fi
    if [[ -f "$PANEL_FRONTEND_PID_FILE" ]] && kill -0 "$(cat "$PANEL_FRONTEND_PID_FILE")" 2>/dev/null; then
        print_info "panel 前端 dev server 运行中 (PID: $(cat "$PANEL_FRONTEND_PID_FILE"))"
    fi

    # docs-site 状态
    if [[ -f "$DOCS_PID_FILE" ]] && kill -0 "$(cat "$DOCS_PID_FILE")" 2>/dev/null; then
        print_info "docs-site 运行中 (PID: $(cat "$DOCS_PID_FILE"), port: $DOCS_PORT)"
    else
        print_warn "docs-site 未运行"
    fi

    echo ""
    print_step "健康检查："
    if curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
        print_info "new-api API 健康检查通过"
    else
        print_warn "new-api API 健康检查失败（可能未启动）"
    fi
    if curl -sf "http://localhost:${PANEL_PORT}/api/health" >/dev/null 2>&1; then
        print_info "panel API 健康检查通过"
    else
        print_warn "panel API 健康检查失败（可能未启动）"
    fi
}
```

**Step 5: 验证脚本语法**

Run: `bash -n scripts/service.sh`
Expected: 无输出，退出码 0

**Step 6: Commit**

```bash
git add scripts/service.sh
git commit -m "feat: dev_start/stop/restart/status 支持 target 路由（new-api/panel/docs/all）"
```

---

### Task 7: 更新 manage.sh help 文本

**Files:**
- Modify: `manage.sh:29-31`（start/stop/restart 帮助行）

**Step 1: 更新 help 中的服务管理部分**

将 `manage.sh` 中第29-31行：

```bash
    echo "  start [target]     启动服务（docker 模式可指定 new-api|panel|docs|all）"
    echo "  stop [target]      停止服务（docker 模式可指定 new-api|panel|docs|all）"
    echo "  restart [target]   重启服务（docker/k3s 模式可指定 new-api|panel|docs|all）"
```

替换为：

```bash
    echo "  start [target]     启动服务（dev/docker 模式可指定 new-api|panel|docs|all）"
    echo "  stop [target]      停止服务（dev/docker 模式可指定 new-api|panel|docs|all）"
    echo "  restart [target]   重启服务（dev/docker/k3s 模式可指定 new-api|panel|docs|all）"
```

**Step 2: Commit**

```bash
git add manage.sh
git commit -m "docs: 更新 help 文本，dev 模式支持 target 参数"
```

---

### Task 8: 端到端验证

**Step 1: 验证所有脚本语法**

Run:
```bash
bash -n manage.sh
bash -n scripts/common.sh
bash -n scripts/service.sh
```
Expected: 全部无输出，退出码 0

**Step 2: 验证 dev compose 可以拉起**

Run:
```bash
./manage.sh --mode=dev start
./manage.sh --mode=dev status
```
Expected: PG 和 Redis 容器运行中，new-api 进程启动

**Step 3: 验证 panel 启动**

Run:
```bash
./manage.sh --mode=dev start panel
./manage.sh --mode=dev status
```
Expected: panel 进程运行中，端口 9090 可访问

**Step 4: 验证 docs 启动**

Run:
```bash
./manage.sh --mode=dev start docs
./manage.sh --mode=dev status
```
Expected: docs-site 进程运行中

**Step 5: 验证全部停止**

Run:
```bash
./manage.sh --mode=dev stop all
./manage.sh --mode=dev status
```
Expected: 所有服务和基础设施已停止

**Step 6: 最终 Commit**

```bash
git add -A
git commit -m "feat: 开发环境混合模式完成 — docker-compose.dev.yml + manage.sh dev target 路由"
```
