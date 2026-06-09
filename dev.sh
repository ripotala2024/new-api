#!/usr/bin/env bash
# dev.sh — New-API 开发环境管理脚本（前后端后台化）
set -uo pipefail

# 颜色定义
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

BACKEND_PID_FILE="$SCRIPT_DIR/.dev-backend.pid"
FRONTEND_PID_FILE="$SCRIPT_DIR/.dev-frontend.pid"
BACKEND_LOG="$SCRIPT_DIR/.dev-backend.log"
FRONTEND_LOG="$SCRIPT_DIR/.dev-frontend.log"
DEV_PORTS=(3000 3001 5173)

# ---- PID 工具 ----
_pid() { [ -f "$1" ] && cat "$1" || echo ""; }
_running() { local p; p=$(_pid "$1"); [ -n "$p" ] && kill -0 "$p" 2>/dev/null; }

# 杀死占用指定端口的进程
kill_port() {
    local port="$1" pids
    pids=$(lsof -tiTCP:"$port" -sTCP:LISTEN 2>/dev/null || true)
    if [ -n "$pids" ]; then
        echo -e "${YELLOW}  端口 $port 被占用 (PID: $pids)，正在清理...${NC}"
        echo "$pids" | xargs kill -9 2>/dev/null || true
        sleep 1
    fi
}

# ---- 环境检查与准备（start 复用）----
_check_env() {
    # Go
    command -v go &>/dev/null || { echo -e "${RED}✗ 未找到 go 命令${NC}"; exit 1; }
    command -v bun &>/dev/null || { echo -e "${RED}✗ 未找到 bun 命令${NC}"; exit 1; }

    # 数据库容器
    docker ps --filter "name=pg" --format "{{.Names}}" | grep -qE "(postgres|pg)" \
        || { echo -e "${RED}✗ PostgreSQL 容器未运行${NC} (docker compose -f docker-compose.infra.yml up -d postgres)"; exit 1; }
    docker ps --filter "name=redis" --format "{{.Names}}" | grep -q "redis" \
        || { echo -e "${RED}✗ Redis 容器未运行${NC} (docker compose -f docker-compose.infra.yml up -d redis)"; exit 1; }

    # 环境变量
    if [ -f ".env.local" ]; then
        set -a; source <(grep -v '^#' .env.local | grep '='); set +a
    else
        export SQL_DSN="postgresql://root:123456@localhost:5432/new-api"
        export REDIS_CONN_STRING="redis://:@localhost:6379"
        export SESSION_SECRET="local-dev-secret"
        export TZ="Asia/Shanghai"
    fi

    # 前端占位文件
    mkdir -p web/default/dist web/classic/dist
    [ -f "web/default/dist/index.html" ] || echo '<!doctype html><title>dev</title>use frontend dev server' > web/default/dist/index.html
    [ -f "web/classic/dist/index.html" ] || echo '<!doctype html><title>dev</title>use frontend dev server' > web/classic/dist/index.html
}

cmd_start() {
    local theme="${1:-${FRONTEND_THEME:-classic}}"
    if [ "$theme" != "default" ] && [ "$theme" != "classic" ]; then
        echo -e "${RED}✗ 无效主题: $theme (可选: default, classic)${NC}"; exit 1
    fi

    if _running "$BACKEND_PID_FILE" && _running "$FRONTEND_PID_FILE"; then
        echo -e "${YELLOW}[dev] 已在运行 (backend=$(_pid "$BACKEND_PID_FILE"), frontend=$(_pid "$FRONTEND_PID_FILE"))${NC}"
        return
    fi

    echo -e "${BLUE}== New-API 开发环境启动 (主题: $theme) ==${NC}"

    echo -e "${YELLOW}[1/5]${NC} 释放端口 ${DEV_PORTS[*]}..."
    for port in "${DEV_PORTS[@]}"; do kill_port "$port"; done

    echo -e "${YELLOW}[2/5]${NC} 环境检查..."
    _check_env

    echo -e "${YELLOW}[3/5]${NC} 编译后端..."
    if [ ! -f "new-api" ] || [ "main.go" -nt "new-api" ]; then
        go build -o new-api . || { echo -e "${RED}✗ 后端编译失败${NC}"; exit 1; }
    fi

    echo -e "${YELLOW}[4/5]${NC} 启动前端 ($theme)..."
    nohup bash -c "cd 'web/$theme' && exec bun run dev" >"$FRONTEND_LOG" 2>&1 &
    echo $! > "$FRONTEND_PID_FILE"
    sleep 3
    if ! _running "$FRONTEND_PID_FILE"; then
        echo -e "${RED}✗ 前端启动失败，查看 $FRONTEND_LOG${NC}"; tail -20 "$FRONTEND_LOG"; exit 1
    fi

    echo -e "${YELLOW}[5/5]${NC} 启动后端..."
    nohup ./new-api >"$BACKEND_LOG" 2>&1 &
    echo $! > "$BACKEND_PID_FILE"

    # 等待后端就绪（最多 30s）
    local i=0
    until curl -sf http://localhost:3000/api/status 2>/dev/null | grep -q '"success":true'; do
        i=$((i+1)); [ $i -ge 30 ] && { echo -e "${RED}✗ 后端启动超时，查看 $BACKEND_LOG${NC}"; tail -20 "$BACKEND_LOG"; exit 1; }
        sleep 1
    done

    echo ""
    echo -e "${GREEN}✓ 全部启动完成${NC}"
    cmd_status
}

cmd_stop() {
    local stopped=0
    for f in "$BACKEND_PID_FILE" "$FRONTEND_PID_FILE"; do
        local p; p=$(_pid "$f")
        if [ -n "$p" ] && kill -0 "$p" 2>/dev/null; then
            pkill -P "$p" 2>/dev/null || true
            kill "$p" 2>/dev/null || true
            stopped=1
        fi
        rm -f "$f"
    done
    # 兜底：清理可能残留的端口占用
    for port in "${DEV_PORTS[@]}"; do kill_port "$port"; done
    [ "$stopped" -eq 1 ] && echo -e "${GREEN}✓ 服务已停止${NC}" || echo -e "${YELLOW}[dev] 未在运行${NC}"
}

cmd_restart() { cmd_stop; sleep 1; cmd_start "$@"; }

cmd_status() {
    local be="停止" fe="停止"
    _running "$BACKEND_PID_FILE"  && be="运行中 (pid=$(_pid "$BACKEND_PID_FILE"))"
    _running "$FRONTEND_PID_FILE" && fe="运行中 (pid=$(_pid "$FRONTEND_PID_FILE"))"
    echo -e "${BLUE}----------------------------------------${NC}"
    echo -e "  后端:   ${BLUE}http://localhost:3000${NC}  [$be]"
    echo -e "  前端:   ${BLUE}http://localhost:5173${NC}  (classic) / ${BLUE}:3001${NC} (default)  [$fe]"
    echo -e "  日志:   后端 $BACKEND_LOG | 前端 $FRONTEND_LOG"
    echo -e "${BLUE}----------------------------------------${NC}"
}

cmd_log() {
    case "${1:-all}" in
        be|backend)  tail -f "$BACKEND_LOG" ;;
        fe|frontend) tail -f "$FRONTEND_LOG" ;;
        *)           tail -f "$BACKEND_LOG" "$FRONTEND_LOG" ;;
    esac
}

_usage() {
    cat <<EOF
用法: dev.sh <command> [theme]

命令:
  start [theme]    后台启动前后端（theme: classic[默认] | default），打印状态即返回
  stop             停止前后端
  restart [theme]  重启
  status           查看运行状态
  log [be|fe]      实时查看日志（默认前后端都看）

也可用环境变量 FRONTEND_THEME 指定主题。
EOF
}

case "${1:-}" in
    start)   shift; cmd_start "$@" ;;
    stop)    cmd_stop ;;
    restart) shift; cmd_restart "$@" ;;
    status)  cmd_status ;;
    log)     shift; cmd_log "$@" ;;
    classic|default)  cmd_start "$1" ;;   # 兼容旧用法 ./dev.sh classic
    "")      cmd_start ;;                  # 无参数默认 start
    *)       _usage ;;
esac
