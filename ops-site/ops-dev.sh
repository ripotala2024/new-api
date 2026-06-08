#!/usr/bin/env bash
# ops-dev.sh — ops-site 开发环境管理脚本
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
MAIN_DIR="$SCRIPT_DIR/.."
PID_FILE="$SCRIPT_DIR/.ops-site.pid"
LOG_FILE="$SCRIPT_DIR/.ops-site.log"
BINARY="$SCRIPT_DIR/bin/ops-site"
WEB_DIR="$SCRIPT_DIR/web"

cd "$SCRIPT_DIR"

_pid() { [ -f "$PID_FILE" ] && cat "$PID_FILE" || echo ""; }
_running() { local p; p=$(_pid); [ -n "$p" ] && kill -0 "$p" 2>/dev/null; }

cmd_start() {
  if _running; then
    echo "[ops-dev] already running (pid=$(_pid))"; return
  fi

  # 启动基础设施（PG + Redis）
  echo "[ops-dev] starting infrastructure (PG + Redis)..."
  docker compose -f "$MAIN_DIR/docker-compose.infra.yml" up -d

  # 等待 PostgreSQL 就绪（最多 60s）
  echo "[ops-dev] waiting for PostgreSQL..."
  local i=0
  until docker compose -f "$MAIN_DIR/docker-compose.infra.yml" exec -T postgres pg_isready -q 2>/dev/null; do
    i=$((i+1)); [ $i -ge 60 ] && echo "[ops-dev] PostgreSQL timeout" && exit 1
    sleep 1
  done

  # 检查主站是否运行，未运行则启动
  if ! curl -sf http://localhost:3000/api/status 2>/dev/null | grep -q '"success":true'; then
    echo "[ops-dev] starting main-station (new-api)..."
    (cd "$MAIN_DIR" && bash ./dev.sh) &
  else
    echo "[ops-dev] main-station already running"
  fi

  # 等待主站就绪（最多 60s）
  echo "[ops-dev] waiting for main-station..."
  i=0
  until curl -sf http://localhost:3000/api/status 2>/dev/null | grep -q '"success":true'; do
    i=$((i+1)); [ $i -ge 60 ] && echo "[ops-dev] main-station timeout" && exit 1
    sleep 1
  done

  # 杀掉占用端口的进程
  local port; port=$(grep OPS_SITE_PORT .env 2>/dev/null | cut -d= -f2 | tr -d ' ')
  port="${port:-3002}"
  local occupying; occupying=$(lsof -ti ":$port" 2>/dev/null || true)
  if [ -n "$occupying" ]; then
    echo "[ops-dev] killing process(es) on port $port: $occupying"
    echo "$occupying" | xargs kill -9 2>/dev/null || true
    sleep 1
  fi

  _build_fe
  _sync_dist
  _build_go
  echo "[ops-dev] starting ops-site (backend + embedded frontend)..."
  nohup "$BINARY" serve >> "$LOG_FILE" 2>&1 &
  echo $! > "$PID_FILE"
  sleep 1
  if _running; then
    echo "[ops-dev] started (pid=$(cat "$PID_FILE"))"
    echo "[ops-dev] backend: http://localhost:3002"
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
  kill "$p" && rm -f "$PID_FILE"
  echo "[ops-dev] stopped (pid=$p)"
}

cmd_restart() { cmd_stop; sleep 1; cmd_start; }

cmd_status() {
  if _running; then
    echo "[ops-dev] running (pid=$(_pid))"
    curl -sf http://localhost:3002/health | python3 -m json.tool 2>/dev/null || true
  else
    echo "[ops-dev] stopped"
  fi
}

cmd_log() { tail -f "$LOG_FILE"; }

cmd_build() {
  _build_fe
  _sync_dist
  _build_go
  echo "[ops-dev] build complete → $BINARY"
}

cmd_dev() {
  # 后端热重载（需 air）+ 前端 dev server 并行
  if command -v air &>/dev/null; then
    echo "[ops-dev] starting backend with air (hot reload)..."
    (cd "$SCRIPT_DIR" && air -c .air.toml 2>/dev/null || air) &
  else
    echo "[ops-dev] air not found, using go run..."
    (cd "$SCRIPT_DIR" && go run ./cmd/ops-site serve) &
  fi
  echo "[ops-dev] starting frontend dev server..."
  (cd "$WEB_DIR" && bun run dev)
}

cmd_fe() {
  echo "[ops-dev] starting frontend dev server only..."
  cd "$WEB_DIR" && bun run dev
}

cmd_build_fe() {
  _build_fe
  _sync_dist
}

cmd_db() {
  local db; db=$(grep OPS_SITE_DB_PATH .env 2>/dev/null | cut -d= -f2 | tr -d ' ' || echo "./data/ops.db")
  [ -z "$db" ] && db="./data/ops.db"
  echo "[ops-dev] opening $db"
  sqlite3 "$db" "${@:-.tables}"
}

_pg_exec() {
  docker exec -i new-api-dev-pg psql -U root -d new-api -tA -c "$1"
}

cmd_refresh_token() {
  echo "[refresh-token] step 1/4: reading admin token from PG..."
  local token
  token=$(_pg_exec "SELECT access_token FROM users WHERE id=1;")
  if [ -z "$token" ]; then
    echo "[refresh-token] ERROR: no admin token in PG users.id=1"
    exit 1
  fi
  echo "[refresh-token] got token (len=${#token})"

  echo "[refresh-token] step 2/4: updating .env..."
  local ts; ts=$(date +%s)
  cp .env ".env.bak.$ts"
  perl -i -pe "s|^OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=.*|OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=$token|" .env
  # 确保 uid 在场
  if ! grep -q "^OPS_SITE_ADMIN_USER_ID=" .env; then
    echo "OPS_SITE_ADMIN_USER_ID=1" >> .env
  fi

  echo "[refresh-token] step 3/4: running bootstrap-secret-store..."
  [ ! -x "$BINARY" ] && _build_go
  "$BINARY" bootstrap-secret-store

  echo "[refresh-token] step 4/4: restarting ops-site..."
  cmd_restart

  echo "[refresh-token] done. backup at .env.bak.$ts"
}

cmd_refresh_token_rotate() {
  echo "[refresh-token-rotate] WARNING: will ROTATE main station admin access_token"
  echo "[refresh-token-rotate] downstream sessions (browser/scripts) will break!"
  echo "[refresh-token-rotate] press Ctrl+C to cancel, or wait 3s to continue..."
  sleep 3

  echo "[refresh-token-rotate] step 1/5: reading current token from .env..."
  local old_tok; old_tok=$(grep "^OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=" .env | cut -d= -f2)
  local uid; uid=$(grep "^OPS_SITE_ADMIN_USER_ID=" .env | cut -d= -f2)
  if [ -z "$old_tok" ] || [ -z "$uid" ]; then
    echo "[refresh-token-rotate] ERROR: .env missing admin credentials"
    exit 1
  fi

  echo "[refresh-token-rotate] step 2/5: calling main station GET /api/user/token..."
  local resp
  resp=$(curl -fsS -H "Authorization: Bearer $old_tok" -H "New-Api-User: $uid" \
    http://localhost:3000/api/user/token 2>&1)
  if [ $? -ne 0 ]; then
    echo "[refresh-token-rotate] ERROR: curl failed: $resp"
    exit 1
  fi

  local new_tok
  new_tok=$(echo "$resp" | grep -o '"data":"[^"]*"' | cut -d'"' -f4)
  if [ -z "$new_tok" ]; then
    echo "[refresh-token-rotate] ERROR: cannot parse new token from response"
    exit 1
  fi
  echo "[refresh-token-rotate] got new token (len=${#new_tok})"

  echo "[refresh-token-rotate] step 3/5: updating .env..."
  local ts; ts=$(date +%s)
  cp .env ".env.bak.$ts"
  perl -i -pe "s|^OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=.*|OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=$new_tok|" .env

  echo "[refresh-token-rotate] step 4/5: running bootstrap-secret-store..."
  [ ! -x "$BINARY" ] && _build_go
  "$BINARY" bootstrap-secret-store

  echo "[refresh-token-rotate] step 5/5: restarting ops-site..."
  cmd_restart

  echo "[refresh-token-rotate] done. backup at .env.bak.$ts"
  echo "[refresh-token-rotate] NOTE: old browser sessions are now INVALID"
}

cmd_smoke() {
  echo "[ops-dev] running smoke tests..."
  bash scripts/w0-smoke-test.sh
}

_build_go() {
  echo "[ops-dev] building Go binary..."
  mkdir -p bin
  go build -o "$BINARY" ./cmd/ops-site
}

_build_fe() {
  echo "[ops-dev] building frontend..."
  cd "$WEB_DIR" && bun run build
  cd "$SCRIPT_DIR"
}

_sync_dist() {
  echo "[ops-dev] syncing dist → internal/server/web_dist/..."
  rm -rf internal/server/web_dist/*
  cp -r web/dist/* internal/server/web_dist/
  touch internal/server/web_dist/.gitkeep
}

_usage() {
  cat <<EOF
用法: ops-dev.sh <command>

命令:
  start       编译并后台启动 ops-site（输出到 .ops-site.log）
  stop        停止后台进程
  restart     重启
  status      查看运行状态 + /health
  log         实时查看日志（tail -f）
  build       编译 Go 二进制 + 前端
  build-fe    仅编译前端并同步到 web_dist/
  dev         后端（air 热重载 或 go run）+ 前端 dev server 并行
  fe          仅启动前端 dev server
  db [SQL]    打开 SQLite，可接 SQL 语句（默认 .tables）
  smoke       运行 W0 冒烟测试
  refresh-token            从 PG 读 admin token 并同步到 secret_store（不轮换）
  refresh-token-rotate     主站生成新 token 并同步到 secret_store（会轮换）
EOF
}

case "${1:-}" in
  start)    cmd_start ;;
  stop)     cmd_stop ;;
  restart)  cmd_restart ;;
  status)   cmd_status ;;
  log)      cmd_log ;;
  build)    cmd_build ;;
  build-fe) cmd_build_fe ;;
  dev)      cmd_dev ;;
  fe)       cmd_fe ;;
  db)       shift; cmd_db "$@" ;;
  smoke)    cmd_smoke ;;
  refresh-token)        cmd_refresh_token ;;
  refresh-token-rotate) cmd_refresh_token_rotate ;;
  *)        _usage ;;
esac
