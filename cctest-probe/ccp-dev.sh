#!/usr/bin/env bash
# cctest-probe 本地开发入口。
#
# 一条命令起全栈：加载 .env → 建数据目录 → 起后端 → 起前端 dev server。
# 不要手工 go build + 拼环境变量——那样容易漏变量、漏建目录，
# 失败信息还很难看懂。
#
#   ./ccp-dev.sh up      起前后端
#   ./ccp-dev.sh down    停掉
#   ./ccp-dev.sh logs    跟踪日志
#   ./ccp-dev.sh status  看运行状态

set -euo pipefail

cd "$(dirname "$0")"

RUN_DIR=".ccp-dev"
BACKEND_PID="$RUN_DIR/backend.pid"
FRONTEND_PID="$RUN_DIR/frontend.pid"
BACKEND_LOG="$RUN_DIR/backend.log"
FRONTEND_LOG="$RUN_DIR/frontend.log"

mkdir -p "$RUN_DIR"

# ---------- 工具 ----------

die() {
  echo "✗ $*" >&2
  exit 1
}

info() { echo "· $*"; }

alive() {
  local pidfile=$1
  [[ -f "$pidfile" ]] && kill -0 "$(cat "$pidfile")" 2>/dev/null
}

# ---------- 环境准备 ----------

load_env() {
  [[ -f .env ]] || die "缺少 .env。先 cp .env.example .env 并填入密钥。"

  set -a
  # shellcheck disable=SC1091
  . ./.env
  set +a

  # 这几个变量缺任何一个，服务都会启动失败或静默不检测。
  # 在这里拦住比看 Go 的启动报错更直接。
  local missing=()
  [[ -n "${CCP_ADMIN_PASSWORD:-}" ]] || missing+=("CCP_ADMIN_PASSWORD")
  [[ -n "${CCP_CCTEST_KEY:-}" ]] || missing+=("CCP_CCTEST_KEY")
  if ! grep -Eq '^quality_by_group:[[:space:]]*true([[:space:]]|$)' "${CCP_CONFIG:-probe.yaml}"; then
    [[ -n "${CCP_SK_TIER1:-}" ]] || missing+=("CCP_SK_TIER1")
    [[ -n "${CCP_SK_TIER2:-}" ]] || missing+=("CCP_SK_TIER2")
    [[ -n "${CCP_SK_TIER3:-}" ]] || missing+=("CCP_SK_TIER3")
    [[ -n "${CCP_TARGET_URL:-}" ]] || missing+=("CCP_TARGET_URL")
  fi
  # 两个目标站。不列 CCP_AVAIL_BASE_URL 的话，漏配的表现是 Go 侧
  # 启动报错，而本地常见的场景恰是刚 git pull 完 .env 还没补。
  [[ -n "${CCP_AVAIL_BASE_URL:-}" ]] || missing+=("CCP_AVAIL_BASE_URL")

  if ((${#missing[@]} > 0)); then
    die ".env 缺少必填项：${missing[*]}"
  fi

  export CCP_PORT="${CCP_PORT:-3100}"
  export CCP_DB_PATH="${CCP_DB_PATH:-./data/probe.db}"

  # 纯 Go sqlite 不自建父目录（Go 侧也会建，这里提前建一遍让报错更早）
  mkdir -p "$(dirname "$CCP_DB_PATH")"
}

ensure_frontend_deps() {
  if [[ ! -d web/node_modules ]]; then
    info "安装前端依赖（首次较慢）"
    (cd web && bun install)
  fi
}

# ---------- 子命令 ----------

cmd_up() {
  load_env

  if alive "$BACKEND_PID"; then
    die "后端已在运行（PID $(cat "$BACKEND_PID")）。先 ./ccp-dev.sh down"
  fi

  info "编译后端"
  go build -o "$RUN_DIR/cctest-probe" ./cmd/cctest-probe

  info "启动后端 :$CCP_PORT"
  "$RUN_DIR/cctest-probe" >"$BACKEND_LOG" 2>&1 &
  echo $! >"$BACKEND_PID"

  sleep 1
  if ! alive "$BACKEND_PID"; then
    echo "--- 后端日志 ---" >&2
    cat "$BACKEND_LOG" >&2
    die "后端启动失败"
  fi

  ensure_frontend_deps

  # 变量名要用 ${} 包住：紧跟中文全角括号时，bash 会把括号当成变量名的一部分
  info "启动前端 dev server :5273（代理 /api → :${CCP_PORT}）"
  # 在 web/ 里直接起 bun，不套子 shell：套了之后 $! 拿到的是子 shell 的
  # PID，脚本退出时真正的 vite 进程会被孤立，down 也就杀不掉它。
  (
    cd web || exit 1
    exec bun run dev
  ) >"$FRONTEND_LOG" 2>&1 &
  echo $! >"$FRONTEND_PID"

  sleep 3
  if ! alive "$FRONTEND_PID"; then
    echo "--- 前端日志 ---" >&2
    cat "$FRONTEND_LOG" >&2
    die "前端启动失败"
  fi
  echo
  echo "  前端  http://localhost:5273"
  echo "  后端  http://localhost:$CCP_PORT"
  echo
  echo "  日志  ./ccp-dev.sh logs"
  echo "  停止  ./ccp-dev.sh down"
}

cmd_down() {
  local stopped=0
  for pidfile in "$FRONTEND_PID" "$BACKEND_PID"; do
    if alive "$pidfile"; then
      local pid
      pid=$(cat "$pidfile")
      # 前端 dev server 会派生子进程，杀进程组才能收干净
      kill -- "-$(ps -o pgid= "$pid" | tr -d ' ')" 2>/dev/null || kill "$pid" 2>/dev/null || true
      stopped=1
    fi
    rm -f "$pidfile"
  done
  ((stopped == 1)) && info "已停止" || info "没有在运行的进程"
}

cmd_logs() {
  local files=()
  [[ -f "$BACKEND_LOG" ]] && files+=("$BACKEND_LOG")
  [[ -f "$FRONTEND_LOG" ]] && files+=("$FRONTEND_LOG")
  ((${#files[@]} > 0)) || die "暂无日志"
  tail -f "${files[@]}"
}

cmd_status() {
  if alive "$BACKEND_PID"; then
    echo "后端  运行中（PID $(cat "$BACKEND_PID")）"
  else
    echo "后端  未运行"
  fi
  if alive "$FRONTEND_PID"; then
    echo "前端  运行中（PID $(cat "$FRONTEND_PID")）"
  else
    echo "前端  未运行"
  fi
}

case "${1:-up}" in
up) cmd_up ;;
down) cmd_down ;;
logs) cmd_logs ;;
status) cmd_status ;;
*) die "用法：$0 {up|down|logs|status}" ;;
esac
