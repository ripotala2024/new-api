#!/usr/bin/env bash
# ============================================================
# new-api PG 数据清理工具 - 彻底删除 id=39 (智源/sknie@baai.ac.cn)
#
#   稳定性优先(生产环境,客户在线使用中):
#     · 日志分批小事务删除(每批独立提交),短锁、短事务、WAL 可持续回收
#     · 批间 sleep,给 checkpoint / autovacuum 喘息
#     · 每批前检查磁盘水位与 pg_wal 体积,超阈值自动暂停等待恢复
#     · 可随时 Ctrl-C 中断,已删除批次不回滚,重跑自动续删
#     · 绝不使用 VACUUM FULL / TRUNCATE / 单条大事务
#
#   操作内容(不动渠道):
#     1. 分批删除 logs 表 user_id=39 的全部使用日志(约 412 万行)
#     2. 删除 tokens 表 user_id=39 的全部令牌
#     3. 删除 users 表 id=39 的用户
#
#   支持 docker / k3s 后端,--dry-run 预览,中文向导式交互
# ============================================================
set -euo pipefail

readonly TARGET_USER_ID=39
readonly TARGET_USER_HINT="智源 / sknie@baai.ac.cn"

# ---- 可调参数(默认取「稳健」档) ----
BATCH_SIZE="${BATCH_SIZE:-2000}"          # 每批删除日志行数
SLEEP_BETWEEN="${SLEEP_BETWEEN:-0.3}"     # 批间停顿(秒)
DISK_PAUSE_PCT="${DISK_PAUSE_PCT:-75}"    # 数据盘使用率达到该百分比则暂停
WAL_PAUSE_MB="${WAL_PAUSE_MB:-3072}"      # pg_wal 目录超过该 MB 则暂停
GUARD_WAIT="${GUARD_WAIT:-10}"            # 超阈值后每轮等待秒数

# 环境自动检测:优先 k3s(生产)，回退 docker(本地)
if [[ -z "${PG_BACKEND:-}" ]]; then
  if command -v kubectl >/dev/null 2>&1 && kubectl cluster-info >/dev/null 2>&1; then
    PG_BACKEND="k3s"
  else
    PG_BACKEND="docker"
  fi
fi

PG_CONTAINER="${PG_CONTAINER:-new-api-dev-pg}"
NAMESPACE="${NAMESPACE:-newapi-master}"
POD_SELECTOR="${POD_SELECTOR:-app=postgres}"
KUBECTL="${KUBECTL:-kubectl}"
PG_USER="${PG_USER:-root}"
PG_DB="${PG_DB:-new-api}"
DATA_MOUNT="${DATA_MOUNT:-/var/lib/postgresql/data}"  # df 监控的数据盘挂载点
K8S_POD=""
DRY_RUN=0

C_RED=$'\033[31m'; C_YEL=$'\033[33m'; C_GRN=$'\033[32m'; C_RST=$'\033[0m'
info() { echo "${C_GRN}[信息]${C_RST} $*"; }
warn() { echo "${C_YEL}[警告]${C_RST} $*" >&2; }
die()  { echo "${C_RED}[错误]${C_RST} $*" >&2; exit 1; }

readonly USERS_TABLE="users"
readonly TOKENS_TABLE="tokens"
readonly LOGS_TABLE="logs"

# 解析后端，docker 时检查容器，k3s 时动态查找 Running pod
resolve_backend() {
  case "$PG_BACKEND" in
    docker)
      command -v docker >/dev/null || die "未找到 docker"
      docker ps --filter name="$PG_CONTAINER" --filter status=running --format "{{.Names}}" | grep -q "$PG_CONTAINER" || \
        die "容器 $PG_CONTAINER 未运行"
      info "docker 目标容器: $PG_CONTAINER"
      ;;
    k3s)
      command -v "$KUBECTL" >/dev/null || die "未找到 kubectl"
      local pod_output
      if ! pod_output="$("$KUBECTL" -n "$NAMESPACE" get pod -l "$POD_SELECTOR" \
        -o jsonpath='{.items[?(@.status.phase=="Running")].metadata.name}' 2>&1)"; then
        die "kubectl 查询 postgres pod 失败: $pod_output"
      fi
      K8S_POD="$(printf '%s\n' "$pod_output" | awk '{print $1}')"
      [[ -n "$K8S_POD" ]] || die "未找到 Running 的 postgres pod (ns=$NAMESPACE selector=$POD_SELECTOR)"
      info "k3s 目标 pod: $K8S_POD"
      ;;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND(应为 docker/k3s)";;
  esac
}

# psql -c(带表头输出)
psql_exec() {
  local sql="$1"
  case "$PG_BACKEND" in
    docker) docker exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -c "$sql";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" -c "$sql";;
  esac
}

# psql -tAc(纯值输出)
psql_tuples() {
  local sql="$1"
  case "$PG_BACKEND" in
    docker) docker exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -tAc "$sql";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" -tAc "$sql";;
  esac
}

# 在 pg 容器内执行 shell(用于 df / du 监控)
pg_shell() {
  local cmd="$1"
  case "$PG_BACKEND" in
    docker) docker exec "$PG_CONTAINER" bash -c "$cmd";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec "$K8S_POD" -- bash -c "$cmd";;
  esac
}

check_deps() {
  resolve_backend
  psql_tuples "SELECT 1" </dev/null >/dev/null 2>&1 || die "无法连接数据库(后端=$PG_BACKEND 库=$PG_DB)"
  info "连接正常(后端=$PG_BACKEND)"
}

# 读取数据盘使用率(百分比整数)
disk_pct() {
  pg_shell "df --output=pcent '$DATA_MOUNT' 2>/dev/null | tail -1 | tr -dc '0-9'" 2>/dev/null || echo 0
}

# 读取 pg_wal 目录大小(MB)
wal_mb() {
  pg_shell 'du -sm "$PGDATA/pg_wal" 2>/dev/null | cut -f1' 2>/dev/null || echo 0
}

# 水位兜底:磁盘或 WAL 超阈值时暂停等待,直到恢复
guard_wait() {
  while true; do
    local d w
    d="$(disk_pct)"; d="${d:-0}"
    w="$(wal_mb)";  w="${w:-0}"
    if [[ "$d" -lt "$DISK_PAUSE_PCT" && "$w" -lt "$WAL_PAUSE_MB" ]]; then
      return 0
    fi
    warn "水位超阈值(磁盘=${d}% 阈值${DISK_PAUSE_PCT}% | WAL=${w}MB 阈值${WAL_PAUSE_MB}MB),暂停 ${GUARD_WAIT}s 等待 checkpoint 回收..."
    sleep "$GUARD_WAIT"
  done
}

# 统计各表待删行数
count_logs()   { psql_tuples "SELECT count(*) FROM public.\"$LOGS_TABLE\"   WHERE user_id = $TARGET_USER_ID"; }
count_tokens() { psql_tuples "SELECT count(*) FROM public.\"$TOKENS_TABLE\" WHERE user_id = $TARGET_USER_ID"; }
count_user()   { psql_tuples "SELECT count(*) FROM public.\"$USERS_TABLE\"  WHERE id      = $TARGET_USER_ID"; }

confirm_or_abort() {
  local msg="$1" ans
  [[ "$DRY_RUN" == 1 ]] && return 0
  read -r -p "$msg [y/N] " ans
  [[ "$ans" == "y" || "$ans" == "Y" ]] || die "已取消"
}

# 分批删除日志(核心稳定性逻辑)
delete_logs_batched() {
  local total start_ts elapsed rate remain eta
  total="$(count_logs)"; total="${total:-0}"
  if [[ "$total" -eq 0 ]]; then
    info "logs 表 user_id=$TARGET_USER_ID 已无数据,跳过"
    return
  fi
  info "开始分批删除 logs(共 $total 行,每批 $BATCH_SIZE,批间 ${SLEEP_BETWEEN}s)..."
  local deleted=0 batch_no=0
  start_ts="$(date +%s)"
  while true; do
    guard_wait   # 删除前先确认水位安全
    local n
    n="$(psql_tuples "WITH del AS (
      DELETE FROM public.\"$LOGS_TABLE\"
      WHERE id IN (
        SELECT id FROM public.\"$LOGS_TABLE\"
        WHERE user_id = $TARGET_USER_ID
        ORDER BY id
        LIMIT $BATCH_SIZE
      )
      RETURNING 1
    ) SELECT count(*) FROM del;")"
    n="${n:-0}"
    [[ "$n" -eq 0 ]] && break
    deleted=$((deleted + n))
    batch_no=$((batch_no + 1))
    elapsed=$(( $(date +%s) - start_ts )); [[ "$elapsed" -eq 0 ]] && elapsed=1
    rate=$(( deleted / elapsed ))
    remain=$(( total - deleted )); [[ "$remain" -lt 0 ]] && remain=0
    if [[ "$rate" -gt 0 ]]; then eta=$(( remain / rate )); else eta=0; fi
    printf "  批#%d 已删 %d/%d (%.1f%%) 速率 %d 行/s 预计剩余 %ds\n" \
      "$batch_no" "$deleted" "$total" \
      "$(awk "BEGIN{printf \"%.1f\", $deleted*100/$total}")" "$rate" "$eta"
    sleep "$SLEEP_BETWEEN"
  done
  info "logs 删除完成,累计 $deleted 行"
}

execute_purge() {
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 删除预览(不实际修改):"
    echo "  logs   表 user_id=$TARGET_USER_ID : $(count_logs) 行 (分批删除)"
    echo "  tokens 表 user_id=$TARGET_USER_ID : $(count_tokens) 行"
    echo "  users  表 id=$TARGET_USER_ID      : $(count_user) 行"
    echo "  当前数据盘使用率: $(disk_pct)%  pg_wal: $(wal_mb)MB"
    info "  渠道(channels/abilities)不受影响"
    return
  fi

  warn "即将【彻底删除】id=$TARGET_USER_ID ($TARGET_USER_HINT) 的日志、令牌、用户账号!"
  warn "此操作不可恢复。渠道不受影响。"
  warn "日志约 $(count_logs) 行,将分批小事务删除以保障线上稳定。"
  confirm_or_abort "确认执行删除?"

  # 1. 先删日志(量最大,风险最高)
  delete_logs_batched

  # 2. 删令牌(量小,单事务足够)
  local tok; tok="$(count_tokens)"; tok="${tok:-0}"
  if [[ "$tok" -gt 0 ]]; then
    guard_wait
    info "删除 tokens 表 user_id=$TARGET_USER_ID ($tok 行)..."
    psql_exec "DELETE FROM public.\"$TOKENS_TABLE\" WHERE user_id = $TARGET_USER_ID;"
  else
    info "tokens 表 user_id=$TARGET_USER_ID 无数据,跳过"
  fi

  # 3. 删用户
  local usr; usr="$(count_user)"; usr="${usr:-0}"
  if [[ "$usr" -gt 0 ]]; then
    guard_wait
    info "删除 users 表 id=$TARGET_USER_ID ($usr 行)..."
    psql_exec "DELETE FROM public.\"$USERS_TABLE\" WHERE id = $TARGET_USER_ID;"
  else
    info "users 表 id=$TARGET_USER_ID 无数据,跳过"
  fi

  info "删除完成! id=$TARGET_USER_ID 的日志/令牌/账号已清除,渠道未改动。"
  info "提示:删除产生的死元组由 autovacuum 自动回收,空间将被后续写入复用;"
  info "      如需立即回收磁盘空间,可在低峰期手动执行普通 VACUUM(勿用 VACUUM FULL)。"
}

usage() {
  cat <<'EOF'
用法: scripts/maintenance/pg-purge-user39.sh [--dry-run] [--help]

彻底删除 id=39(智源/sknie@baai.ac.cn)的日志、令牌、用户账号(不动渠道)。
生产环境稳定性优先:日志分批小事务删除 + 水位兜底 + 可中断续跑。

操作内容:
  1. 分批删除 logs 表 user_id=39 的全部使用日志(约 412 万行)
  2. 删除 tokens 表 user_id=39 的全部令牌
  3. 删除 users 表 id=39 的用户账号
  · 渠道(channels/abilities)不受影响

可调参数(环境变量):
  BATCH_SIZE=2000        每批删除日志行数
  SLEEP_BETWEEN=0.3      批间停顿秒数
  DISK_PAUSE_PCT=75      数据盘使用率达此值则暂停等待
  WAL_PAUSE_MB=3072      pg_wal 目录超此 MB 则暂停等待
  GUARD_WAIT=10          超阈值后每轮等待秒数

连接参数(环境变量):
  PG_BACKEND=docker|k3s         连接后端(默认自动检测)
  PG_CONTAINER=new-api-dev-pg   docker 容器名
  NAMESPACE=newapi-master       k3s 命名空间
  POD_SELECTOR=app=postgres     k3s postgres pod selector
  PG_USER=root PG_DB=new-api    数据库用户和库名
  DATA_MOUNT=/var/lib/postgresql/data   df 监控的数据盘挂载点

示例:
  # 预览(强烈建议先跑)
  ./scripts/maintenance/pg-purge-user39.sh --dry-run

  # 正式执行(k3s 生产自动检测)
  ./scripts/maintenance/pg-purge-user39.sh

  # 更保守的节奏
  BATCH_SIZE=1000 SLEEP_BETWEEN=0.5 ./scripts/maintenance/pg-purge-user39.sh

中断与续跑:
  执行中可随时 Ctrl-C,已提交批次不回滚;重跑脚本会自动从剩余数据继续。
EOF
}

wizard() {
  echo "====== new-api PG 清理工具 - 彻底删除 id=$TARGET_USER_ID ($TARGET_USER_HINT) ======"
  [[ "$DRY_RUN" == 1 ]] && warn "当前为 dry-run 预览模式,不实际修改数据"
  check_deps
  info "节奏: 每批 $BATCH_SIZE 行 / 批间 ${SLEEP_BETWEEN}s | 兜底: 磁盘≥${DISK_PAUSE_PCT}% 或 WAL≥${WAL_PAUSE_MB}MB 暂停"
  execute_purge
}

main() {
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --dry-run) DRY_RUN=1;;
      -h|--help) usage; exit 0;;
      *) die "未知参数: $1";;
    esac
    shift
  done
  wizard
}

main "$@"
