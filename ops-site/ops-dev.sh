#!/usr/bin/env bash
# ops-dev.sh — ops-site 开发脚本（P0 纯 Go 外壳，无前端/PG/Redis 依赖）
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PID_FILE="$SCRIPT_DIR/.ops-site.pid"
LOG_FILE="$SCRIPT_DIR/.ops-site.log"
BINARY="$SCRIPT_DIR/bin/ops-site"

cd "$SCRIPT_DIR"

_pid() { [ -f "$PID_FILE" ] && cat "$PID_FILE" || echo ""; }
_running() { local p; p=$(_pid); [ -n "$p" ] && kill -0 "$p" 2>/dev/null; }

_port() {
  local port; port=$(grep -E '^OPS_SITE_PORT=' .env 2>/dev/null | cut -d= -f2 | tr -d ' ')
  echo "${port:-3002}"
}

cmd_build() {
  echo "[ops-dev] go build -> bin/ops-site"
  mkdir -p bin
  go build -o "$BINARY" ./cmd/ops-site
  echo "[ops-dev] built: $BINARY"
}

cmd_start() {
  if _running; then
    echo "[ops-dev] already running (pid=$(_pid))"; return
  fi
  cmd_build
  local port; port=$(_port)
  local occupying; occupying=$(lsof -ti ":$port" 2>/dev/null || true)
  if [ -n "$occupying" ]; then
    echo "[ops-dev] killing process(es) on port $port: $occupying"
    echo "$occupying" | xargs kill -9 2>/dev/null || true
    sleep 1
  fi
  echo "[ops-dev] starting ops-site serve..."
  nohup "$BINARY" serve >> "$LOG_FILE" 2>&1 &
  echo $! > "$PID_FILE"
  sleep 1
  if _running; then
    echo "[ops-dev] started (pid=$(cat "$PID_FILE")) http://localhost:$port"
    echo "[ops-dev] log: $LOG_FILE"
  else
    echo "[ops-dev] FAILED to start, check $LOG_FILE"; tail -20 "$LOG_FILE"; exit 1
  fi
}

cmd_stop() {
  local p; p=$(_pid)
  if [ -z "$p" ] || ! kill -0 "$p" 2>/dev/null; then
    echo "[ops-dev] not running"; rm -f "$PID_FILE"; return
  fi
  echo "[ops-dev] stopping (pid=$p)..."
  kill -TERM "$p" 2>/dev/null || true
  for _ in $(seq 1 10); do kill -0 "$p" 2>/dev/null || break; sleep 0.5; done
  kill -9 "$p" 2>/dev/null || true
  rm -f "$PID_FILE"
  echo "[ops-dev] stopped"
}

cmd_restart() { cmd_stop; cmd_start; }

cmd_status() {
  if _running; then
    local port; port=$(_port)
    echo "[ops-dev] running (pid=$(_pid)) http://localhost:$port"
    curl -s -o /dev/null -w "[ops-dev] GET /login -> %{http_code}\n" "http://localhost:$port/login" || true
  else
    echo "[ops-dev] not running"
  fi
}

cmd_log() { tail -f "$LOG_FILE"; }

cmd_dev() {
  cmd_build
  echo "[ops-dev] foreground serve (Ctrl-C to stop)"
  exec "$BINARY" serve
}

cmd_test() {
  echo "[ops-dev] go test ./..."
  go test ./cmd/... ./internal/shell/...
}

cmd_smoke() {
  cmd_build
  local port=3199
  echo "[ops-dev] smoke on port $port"
  OPS_ADMIN_USER=ops OPS_ADMIN_PASSWORD=pw \
    OPS_SESSION_KEY=0123456789abcdef0123456789abcdef \
    OPS_SK_CN=sk-cn OPS_SK_US=sk-us OPS_SITE_PORT=$port \
    "$BINARY" serve --env /nonexistent.env --stations stations.yaml &
  local pid=$!
  sleep 1
  local ok=1
  curl -sf -o /dev/null "http://127.0.0.1:$port/login" && echo "  /login 200 OK" || { echo "  /login FAIL"; ok=0; }
  code=$(curl -s -o /dev/null -w "%{http_code}" "http://127.0.0.1:$port/"); [ "$code" = "302" ] && echo "  / -> 302 OK" || { echo "  / got $code FAIL"; ok=0; }
  curl -sf -o /dev/null "http://127.0.0.1:$port/static/shell.css" && echo "  /static/shell.css 200 OK" || { echo "  static FAIL"; ok=0; }
  kill -TERM "$pid" 2>/dev/null; wait "$pid" 2>/dev/null || true
  [ "$ok" = "1" ] && echo "[ops-dev] smoke PASS" || { echo "[ops-dev] smoke FAIL"; exit 1; }
}

_usage() {
  cat <<USAGE
用法: ops-dev.sh <command>

命令:
  build     编译 Go 二进制到 bin/ops-site
  start     编译并后台启动 serve（日志 -> .ops-site.log）
  stop      停止后台进程（SIGTERM 优雅退出）
  restart   重启
  status    查看运行状态 + 探测 /login
  log       实时查看日志（tail -f）
  dev       前台启动 serve
  test      go test ./cmd/... ./internal/shell/...
  smoke     启停冒烟（/login 200, / 302, static 200）
USAGE
}

case "${1:-}" in
  build)   cmd_build ;;
  start)   cmd_start ;;
  stop)    cmd_stop ;;
  restart) cmd_restart ;;
  status)  cmd_status ;;
  log)     cmd_log ;;
  dev)     cmd_dev ;;
  test)    cmd_test ;;
  smoke)   cmd_smoke ;;
  *)       _usage ;;
esac
