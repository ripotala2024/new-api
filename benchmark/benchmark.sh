#!/usr/bin/env bash
# benchmark.sh — 启停 benchmark token 压测服务
# 用法：./benchmark/benchmark.sh {start|stop|restart|status|logs|build} [extra args...]
#
# 环境变量（可选覆盖）：
#   BENCH_BIN       二进制路径，默认 ./benchmark/bin/benchmark
#   BENCH_ENV       .env 路径，默认 ./benchmark/.env
#   BENCH_CFG       config.yaml 路径，默认 ./benchmark/config.yaml
#   BENCH_PORT      监听端口，默认 8765（仅 status / 端口探活用）
#   BENCH_PID_FILE  pid 文件，默认 ./benchmark/data/benchmark.pid
#   BENCH_LOG_FILE  日志文件，默认 ./benchmark/data/benchmark.log
#   BENCH_AUTOSTART 设 1 时 start 自动跑所有 model groups（等价 --auto-start）
#   BENCH_SKIP_BUILD 设 1 时 start/restart 跳过自动 rebuild（默认每次都 rebuild）

set -eo pipefail

# 锁定到仓库根（脚本所在 benchmark/ 的上一级）
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$ROOT_DIR"

BENCH_BIN="${BENCH_BIN:-./benchmark/bin/benchmark}"
BENCH_ENV="${BENCH_ENV:-./benchmark/.env}"
BENCH_CFG="${BENCH_CFG:-./benchmark/config.yaml}"
BENCH_PORT="${BENCH_PORT:-8765}"
BENCH_PID_FILE="${BENCH_PID_FILE:-./benchmark/data/benchmark.pid}"
BENCH_LOG_FILE="${BENCH_LOG_FILE:-./benchmark/data/benchmark.log}"
BENCH_AUTOSTART="${BENCH_AUTOSTART:-0}"
BENCH_SKIP_BUILD="${BENCH_SKIP_BUILD:-0}"

c_red()   { printf '\033[31m%s\033[0m' "$*"; }
c_green() { printf '\033[32m%s\033[0m' "$*"; }
c_yel()   { printf '\033[33m%s\033[0m' "$*"; }
log()     { printf '[benchmark.sh] %s\n' "$*" >&2; }
die()     { log "$(c_red ERR) $*"; exit 1; }

ensure_data_dir() { mkdir -p "$(dirname "$BENCH_PID_FILE")"; }

ensure_env() {
  [[ -f "$BENCH_ENV" ]] || die ".env 不存在: $BENCH_ENV (cp benchmark/.env.example benchmark/.env 并填 BENCHMARK_API_KEY)"
  if ! grep -qE '^BENCHMARK_API_KEY=' "$BENCH_ENV"; then
    die "$BENCH_ENV 里未设置 BENCHMARK_API_KEY"
  fi
}

ensure_config() {
  [[ -f "$BENCH_CFG" ]] || die "config 不存在: $BENCH_CFG (从仓库默认 benchmark/config.yaml 复制并按需修改)"
}

ensure_bin() {
  if [[ ! -x "$BENCH_BIN" ]]; then
    log "$(c_yel WARN) 未发现 $BENCH_BIN，自动 build"
    do_build
  fi
}

do_build() {
  command -v go >/dev/null || die "未安装 go"
  mkdir -p "$(dirname "$BENCH_BIN")"
  go build -o "$BENCH_BIN" ./benchmark/cmd/benchmark
  log "$(c_green OK) built $BENCH_BIN"
}

read_pid() {
  [[ -f "$BENCH_PID_FILE" ]] || return 1
  local p
  p="$(cat "$BENCH_PID_FILE" 2>/dev/null || true)"
  [[ -n "$p" ]] || return 1
  kill -0 "$p" 2>/dev/null || return 1
  printf '%s' "$p"
}

port_in_use() {
  if command -v lsof >/dev/null; then
    lsof -nP -iTCP:"$BENCH_PORT" -sTCP:LISTEN >/dev/null 2>&1
  else
    return 1  # lsof 不在就放行
  fi
}

do_start() {
  ensure_data_dir
  ensure_env
  ensure_config

  # 默认每次启动都重新编译，确保 embed 资源（HTML/CSS/JS）是最新的；
  # 如需跳过（紧急排障 / 二进制是别处构建的），用 BENCH_SKIP_BUILD=1。
  if [[ "$BENCH_SKIP_BUILD" == "1" ]]; then
    ensure_bin
    log "$(c_yel SKIP) BENCH_SKIP_BUILD=1，跳过 rebuild"
  else
    do_build
  fi

  if pid="$(read_pid)"; then
    log "$(c_yel WARN) 已在运行，pid=$pid (file: $BENCH_PID_FILE)"
    exit 0
  fi
  rm -f "$BENCH_PID_FILE"

  if port_in_use; then
    die "端口 :$BENCH_PORT 已被占用，先停掉或改 BENCH_PORT"
  fi

  local args=(run --config "$BENCH_CFG" --env "$BENCH_ENV")
  if [[ "$BENCH_AUTOSTART" == "1" ]]; then args+=(--auto-start); fi
  args+=("$@")

  log "starting: $BENCH_BIN ${args[*]}"
  # 关键：nohup + setsid 让进程脱离当前 shell
  nohup "$BENCH_BIN" "${args[@]}" >>"$BENCH_LOG_FILE" 2>&1 &
  local pid=$!
  echo "$pid" >"$BENCH_PID_FILE"

  # 等 1.5s 看是否还活着 + 端口监听
  sleep 1.5
  if ! kill -0 "$pid" 2>/dev/null; then
    log "$(c_red FAIL) 进程已退出，最近日志:"
    tail -n 30 "$BENCH_LOG_FILE" >&2 || true
    rm -f "$BENCH_PID_FILE"
    exit 1
  fi
  log "$(c_green OK) 启动成功 pid=$pid"
  log "  UI:   http://localhost:$BENCH_PORT"
  log "  日志: $BENCH_LOG_FILE  (./benchmark/benchmark.sh logs)"
}

do_stop() {
  local pid
  if ! pid="$(read_pid)"; then
    log "$(c_yel WARN) 未在运行"
    rm -f "$BENCH_PID_FILE"
    exit 0
  fi
  log "stopping pid=$pid (SIGTERM)"
  kill -TERM "$pid" 2>/dev/null || true
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    sleep 0.5
    kill -0 "$pid" 2>/dev/null || break
  done
  if kill -0 "$pid" 2>/dev/null; then
    log "$(c_yel WARN) 5s 内未退出，发送 SIGKILL"
    kill -KILL "$pid" 2>/dev/null || true
    sleep 0.3
  fi
  rm -f "$BENCH_PID_FILE"
  log "$(c_green OK) 已停止"
}

do_status() {
  if pid="$(read_pid)"; then
    log "$(c_green RUNNING) pid=$pid"
    log "  UI:   http://localhost:$BENCH_PORT"
    if command -v curl >/dev/null; then
      local body
      if body="$(curl -fsS --max-time 2 "http://localhost:$BENCH_PORT/api/config" 2>/dev/null)"; then
        local n
        n="$(printf '%s' "$body" | grep -oE '"name":"[^"]*"' | wc -l | awk '{print $1}')"
        log "  health: $(c_green OK)  models=$n"
      else
        log "  health: $(c_yel TIMEOUT)  /api/config 无响应"
      fi
    fi
    exit 0
  fi
  log "$(c_red STOPPED)"
  exit 1
}

do_logs() {
  [[ -f "$BENCH_LOG_FILE" ]] || die "日志文件不存在: $BENCH_LOG_FILE"
  exec tail -n 200 -f "$BENCH_LOG_FILE"
}

usage() {
  cat <<EOF
用法: $0 <command> [extra args]

命令:
  start [args...]   后台启动（默认每次先 go build 一次，保证 embed 资源最新）；
                    extra args 会原样传给 benchmark run
                    例: $0 start --auto-start
                        BENCH_AUTOSTART=1 $0 start
                        BENCH_SKIP_BUILD=1 $0 start   # 跳过 rebuild
  stop              SIGTERM 优雅停止，5s 超时后 SIGKILL
  restart [args...] = stop && start（同样会 rebuild）
  status            显示进程 + 健康检查（curl /api/config）
  logs              tail -f 日志
  build             仅重新编译二进制（不启动）
  help              本帮助

环境变量见脚本头注释。
EOF
}

cmd="${1:-help}"; shift || true
case "$cmd" in
  start)   do_start "$@" ;;
  stop)    do_stop ;;
  restart) do_stop; do_start "$@" ;;
  status)  do_status ;;
  logs)    do_logs ;;
  build)   do_build ;;
  help|-h|--help) usage ;;
  *) usage; exit 2 ;;
esac
