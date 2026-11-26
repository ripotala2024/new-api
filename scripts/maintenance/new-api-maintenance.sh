#!/usr/bin/env bash
#
# scripts/maintenance/new-api-maintenance.sh
# 一个不依赖 Web 服务的 Kubernetes/PostgreSQL 交互式维护脚本。
#
# 默认只连接当前 kubectl context 下的指定 namespace；不会读取 Secret 内容，
# 不提供任意 shell/SQL 执行入口。需要改配置的动作都会先备份 Deployment、
# 显示目标并要求确认。
#
# 依赖：bash、kubectl；部分检查需要 psql 在 PostgreSQL Pod 内可用。
#
# 示例：
#   chmod +x scripts/maintenance/new-api-maintenance.sh
#   ./scripts/maintenance/scripts/maintenance/new-api-maintenance.sh
#   ./scripts/maintenance/scripts/maintenance/new-api-maintenance.sh --namespace newapi-master --dry-run
#
set -Eeuo pipefail
IFS=$'\n\t'

VERSION="0.1.0"
NAMESPACE="${NEWAPI_NAMESPACE:-newapi-master}"
PG_DEPLOY="${NEWAPI_PG_DEPLOY:-postgres}"
APP_DEPLOY="${NEWAPI_APP_DEPLOY:-new-api}"
DB_NAME="${NEWAPI_DB_NAME:-new-api}"
DB_USER="${NEWAPI_DB_USER:-root}"
REPORT_DIR="${NEWAPI_REPORT_DIR:-./new-api-maintenance-reports}"
KUBECTL="${KUBECTL_BIN:-kubectl}"
DRY_RUN=0
PGPOD=""
REPORT_FILE=""

if [[ -t 1 ]]; then
  C_RESET=$'\033[0m'
  C_BOLD=$'\033[1m'
  C_BLUE=$'\033[34m'
  C_CYAN=$'\033[36m'
  C_GREEN=$'\033[32m'
  C_YELLOW=$'\033[33m'
  C_RED=$'\033[31m'
else
  C_RESET=""; C_BOLD=""; C_BLUE=""; C_CYAN=""; C_GREEN=""; C_YELLOW=""; C_RED=""
fi

usage() {
  cat <<'EOF'
scripts/maintenance/new-api-maintenance.sh - new-api Kubernetes/PostgreSQL 交互式维护工具

用法：
  ./scripts/maintenance/scripts/maintenance/new-api-maintenance.sh [选项]

选项：
  -n, --namespace NAME       Kubernetes namespace，默认 newapi-master
      --pg-deploy NAME       PostgreSQL Deployment，默认 postgres
      --app-deploy NAME      new-api Deployment，默认 new-api
      --db-name NAME         PostgreSQL database，默认 new-api
      --db-user NAME         PostgreSQL user，默认 root
      --report-dir DIR       报告目录，默认 ./new-api-maintenance-reports
      --dry-run              不执行变更，只展示检查和变更计划
  -h, --help                 显示帮助

环境变量也可以覆盖默认值：
  NEWAPI_NAMESPACE NEWAPI_PG_DEPLOY NEWAPI_APP_DEPLOY NEWAPI_DB_NAME
  NEWAPI_DB_USER NEWAPI_REPORT_DIR KUBECTL_BIN
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -n|--namespace) NAMESPACE="$2"; shift 2 ;;
    --pg-deploy) PG_DEPLOY="$2"; shift 2 ;;
    --app-deploy) APP_DEPLOY="$2"; shift 2 ;;
    --db-name) DB_NAME="$2"; shift 2 ;;
    --db-user) DB_USER="$2"; shift 2 ;;
    --report-dir) REPORT_DIR="$2"; shift 2 ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知选项：$1" >&2; usage >&2; exit 2 ;;
  esac
done

die() { echo "${C_RED}错误：$*${C_RESET}" >&2; exit 1; }
info() { echo "${C_CYAN}·${C_RESET} $*"; }
ok() { echo "${C_GREEN}✓${C_RESET} $*"; }
warn() { echo "${C_YELLOW}!${C_RESET} $*"; }
title() { echo; echo "${C_BOLD}${C_BLUE}=== $* ===${C_RESET}"; }

need_command() {
  command -v "$1" >/dev/null 2>&1 || die "缺少命令：$1"
}

confirm() {
  local prompt="$1" answer
  [[ "$DRY_RUN" -eq 1 ]] && { warn "dry-run：跳过变更：$prompt"; return 1; }
  read -r -p "$prompt [y/N] " answer
  [[ "$answer" == "y" || "$answer" == "Y" ]]
}

timestamp() { date '+%Y%m%d-%H%M%S'; }

start_report() {
  mkdir -p "$REPORT_DIR"
  REPORT_FILE="$REPORT_DIR/new-api-maintenance-$(timestamp).md"
  cat >"$REPORT_FILE" <<EOF
# new-api 维护报告

- 生成时间：$(date '+%Y-%m-%d %H:%M:%S %z')
- 脚本版本：$VERSION
- Kubernetes namespace：$NAMESPACE
- PostgreSQL Deployment：$PG_DEPLOY
- new-api Deployment：$APP_DEPLOY
- dry-run：$DRY_RUN

> 本报告只记录脱敏后的检查结果。请不要把 Secret、密码或完整 DSN 粘贴到报告中。

EOF
}

report_heading() {
  local heading="$1"
  echo -e "\n${C_BOLD}${heading}${C_RESET}"
  printf '\n## %s\n\n' "$heading" >>"$REPORT_FILE"
}

run_capture() {
  local label="$1"; shift
  echo -e "\n${C_BOLD}${label}${C_RESET}"
  printf '\n### %s\n\n```text\n' "$label" >>"$REPORT_FILE"
  set +e
  "$@" 2>&1 | tee -a "$REPORT_FILE"
  local status=${PIPESTATUS[0]}
  set -e
  printf '```\n\n' >>"$REPORT_FILE"
  return "$status"
}

run_sql() {
  local label="$1"; shift
  local sql="$1"
  find_pg_pod || return 1
  run_capture "$label" "$KUBECTL" -n "$NAMESPACE" exec "$PGPOD" -- \
    psql -U "$DB_USER" -d "$DB_NAME" -X -v ON_ERROR_STOP=1 -c "$sql"
}

run_sql_quiet() {
  local sql="$1"
  find_pg_pod || return 1
  "$KUBECTL" -n "$NAMESPACE" exec "$PGPOD" -- \
    psql -U "$DB_USER" -d "$DB_NAME" -X -v ON_ERROR_STOP=1 -At -c "$sql"
}

find_pg_pod() {
  if [[ -n "$PGPOD" ]]; then return 0; fi
  PGPOD="$($KUBECTL -n "$NAMESPACE" get pod -l "app=$PG_DEPLOY" \
    -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)"
  if [[ -z "$PGPOD" ]]; then
    PGPOD="$($KUBECTL -n "$NAMESPACE" get pod -o name 2>/dev/null \
      | sed -n "s#pod/\(${PG_DEPLOY}-[^ ]*\)#\1#p" | head -n 1 || true)"
  fi
  [[ -n "$PGPOD" ]] || { warn "找不到 PostgreSQL Pod（label app=$PG_DEPLOY）"; return 1; }
  return 0
}

find_app_pod() {
  local pod
  pod="$($KUBECTL -n "$NAMESPACE" get pod -l "app=$APP_DEPLOY" \
    -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)"
  if [[ -z "$pod" ]]; then
    pod="$($KUBECTL -n "$NAMESPACE" get pod -o name 2>/dev/null \
      | sed -n "s#pod/\(${APP_DEPLOY}-[^ ]*\)#\1#p" | head -n 1 || true)"
  fi
  [[ -n "$pod" ]] || { warn "找不到 new-api Pod（label app=$APP_DEPLOY）"; return 1; }
  printf '%s' "$pod"
}

check_kubernetes() {
  report_heading "Kubernetes 资源与运行状态"
  run_capture "当前 context" "$KUBECTL" config current-context || true
  run_capture "站点资源" "$KUBECTL" -n "$NAMESPACE" get deploy,pod,svc,pvc -o wide || true
  run_capture "Pod 资源使用" "$KUBECTL" -n "$NAMESPACE" top pod || true
  run_capture "最近事件" "$KUBECTL" -n "$NAMESPACE" get events --sort-by=.lastTimestamp | tail -n 40 || true
  run_capture "PostgreSQL Deployment 资源配置" "$KUBECTL" -n "$NAMESPACE" \
    get deploy "$PG_DEPLOY" -o jsonpath='{range .spec.template.spec.containers[*]}container={.name}{"\n"}resources={.resources}{"\n"}volumeMounts={.volumeMounts}{"\n"}{end}' || true
  run_capture "PostgreSQL /dev/shm" "$KUBECTL" -n "$NAMESPACE" exec "$PGPOD" -- df -h /dev/shm || true
}

check_app_config() {
  report_heading "new-api 连接池与应用配置"
  local pod
  pod="$(find_app_pod || true)"
  if [[ -z "$pod" ]]; then
    warn "跳过应用环境变量检查"
    return 0
  fi
  # 只显示非敏感变量；LOG_SQL_DSN 只显示是否设置。
  run_capture "应用安全配置变量" "$KUBECTL" -n "$NAMESPACE" exec "$pod" -- sh -c \
    'env | while IFS= read -r line; do case "$line" in
       SQL_MAX_OPEN_CONNS=*|SQL_MAX_IDLE_CONNS=*|SQL_MAX_LIFETIME=*|RANKING_QUERY_TIMEOUT=*|RANKING_MAX_CONCURRENT=*|RANKING_MAX_ROWS=*) echo "$line";;
       LOG_SQL_DSN=*) echo "LOG_SQL_DSN=<已设置，内容已隐藏>";;
     esac; done' || true
  echo "建议关注：SQL_MAX_OPEN_CONNS 不应远大于 PostgreSQL max_connections。" | tee -a "$REPORT_FILE"
}

check_pg() {
  report_heading "PostgreSQL 实际参数与连接状态"
  run_sql "PostgreSQL 参数" "SHOW server_version;
SHOW shared_buffers;
SHOW effective_cache_size;
SHOW work_mem;
SHOW maintenance_work_mem;
SHOW max_connections;
SHOW max_parallel_workers;
SHOW max_parallel_workers_per_gather;
SHOW random_page_cost;
SHOW effective_io_concurrency;
SHOW autovacuum;
SHOW track_io_timing;
SHOW shared_preload_libraries;" || true
  run_sql "连接与等待事件" "SELECT state, wait_event_type, wait_event, count(*)
FROM pg_stat_activity
WHERE datname = current_database()
GROUP BY 1,2,3
ORDER BY 4 DESC;" || true
}

check_logs() {
  report_heading "logs 表、维护状态与索引"
  run_sql "logs 表规模与时间范围" "SELECT count(*) AS rows,
       to_timestamp(min(created_at)) AS oldest,
       to_timestamp(max(created_at)) AS newest,
       pg_size_pretty(pg_relation_size('logs')) AS table_size,
       pg_size_pretty(pg_indexes_size('logs')) AS indexes_size,
       pg_size_pretty(pg_total_relation_size('logs')) AS total_size
FROM logs;" || true
  run_sql "logs 维护统计" "SELECT relname, n_live_tup, n_dead_tup,
       last_vacuum, last_autovacuum, last_analyze, last_autoanalyze,
       vacuum_count, autovacuum_count, analyze_count, autoanalyze_count
FROM pg_stat_user_tables
WHERE relname = 'logs';

SELECT relname, relpages, relallvisible,
       round(100.0 * relallvisible / nullif(relpages, 0), 1) AS visible_pct
FROM pg_class
WHERE relname = 'logs';" || true
  run_sql "logs 实际索引" "SELECT indexname, indexdef
FROM pg_indexes
WHERE tablename = 'logs'
ORDER BY indexname;" || true
  run_sql "索引使用情况" "SELECT indexrelname, idx_scan, idx_tup_read, idx_tup_fetch,
       pg_size_pretty(pg_relation_size(indexrelid)) AS index_size
FROM pg_stat_user_indexes
WHERE relname = 'logs'
ORDER BY idx_scan DESC;" || true
}

check_pgss() {
  report_heading "pg_stat_statements Top SQL"
  run_sql "Top SQL（query 文本只保留短摘要）" "SELECT queryid, calls,
       round(total_exec_time::numeric, 1) AS total_ms,
       round(mean_exec_time::numeric, 1) AS mean_ms,
       rows, shared_blks_hit, shared_blks_read,
       temp_blks_read, temp_blks_written,
       left(regexp_replace(query, '[[:space:]]+', ' ', 'g'), 180) AS query_summary
FROM pg_stat_statements
ORDER BY total_exec_time DESC
LIMIT 20;" || true
}

check_query_baseline() {
  report_heading "代表性查询基线"
  local sql
  sql="BEGIN;
SET LOCAL statement_timeout = '90s';
EXPLAIN (ANALYZE, BUFFERS, SETTINGS, VERBOSE, TIMING OFF)
SELECT count(*) FROM logs
WHERE created_at >= extract(epoch from now() - interval '7 days');
ROLLBACK;"
  run_sql "7 天 logs count 执行计划" "$sql" || true
  sql="BEGIN;
SET LOCAL statement_timeout = '90s';
EXPLAIN (ANALYZE, BUFFERS, SETTINGS, VERBOSE, TIMING OFF)
SELECT count(*) FROM logs
WHERE created_at >= extract(epoch from now() - interval '30 days');
ROLLBACK;"
  run_sql "30 天 logs count 执行计划" "$sql" || true
}

full_check() {
  find_pg_pod || true
  check_kubernetes
  check_app_config
  check_pg
  check_logs
  check_pgss
  check_query_baseline
  ok "完整检查完成，报告：$REPORT_FILE"
}

action_vacuum() {
  report_heading "执行 VACUUM (ANALYZE) logs"
  echo "该操作不删除业务数据，但会产生明显磁盘 I/O。"
  if confirm "确认执行 VACUUM (ANALYZE) logs？"; then
    run_sql "VACUUM 执行过程" "VACUUM (ANALYZE) logs;" || true
    check_logs
  fi
}

action_autovacuum() {
  report_heading "设置 logs 表维护阈值"
  cat <<'EOF'
建议值：
  autovacuum_vacuum_scale_factor  = 0.02
  autovacuum_analyze_scale_factor = 0.01

这是表级持久化设置，后续会影响自动维护频率。
EOF
  if confirm "确认应用 logs 表级 autovacuum/analyze 参数？"; then
    run_sql "设置 logs 表维护参数" "ALTER TABLE logs SET (
  autovacuum_vacuum_scale_factor = 0.02,
  autovacuum_analyze_scale_factor = 0.01
);" || true
    run_sql "验证 logs 表维护参数" "SELECT relname, reloptions
FROM pg_class
WHERE relname = 'logs';" || true
  fi
}

action_reset_pgss() {
  report_heading "重置 pg_stat_statements"
  if confirm "确认清空当前 pg_stat_statements 统计？"; then
    run_sql "重置 pg_stat_statements" "SELECT pg_stat_statements_reset();" || true
  fi
}

backup_deployment() {
  local deploy="$1"; local file="$REPORT_DIR/${deploy}-$(timestamp).yaml"
  "$KUBECTL" -n "$NAMESPACE" get deploy "$deploy" -o yaml >"$file"
  info "已备份 $deploy Deployment：$file"
  printf '\n配置备份：`%s`\n' "$file" >>"$REPORT_FILE"
}

action_pool() {
  report_heading "收敛 new-api 连接池"
  cat <<'EOF'
建议起始值：
  SQL_MAX_OPEN_CONNS=30
  SQL_MAX_IDLE_CONNS=10

该操作会修改 Deployment 并触发 new-api 滚动发布。
EOF
  if confirm "确认把 new-api 连接池设置为 30/10？"; then
    backup_deployment "$APP_DEPLOY"
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "kubectl -n $NAMESPACE set env deployment/$APP_DEPLOY SQL_MAX_OPEN_CONNS=30 SQL_MAX_IDLE_CONNS=10" | tee -a "$REPORT_FILE"
      return 0
    fi
    run_capture "设置连接池" "$KUBECTL" -n "$NAMESPACE" set env "deployment/$APP_DEPLOY" \
      SQL_MAX_OPEN_CONNS=30 SQL_MAX_IDLE_CONNS=10 || true
    run_capture "等待 new-api 滚动发布" "$KUBECTL" -n "$NAMESPACE" \
      rollout status "deployment/$APP_DEPLOY" --timeout=180s || true
    check_app_config
  fi
}

action_shm() {
  report_heading "将 PostgreSQL /dev/shm 调整为 1Gi"
  local container patch
  container="$($KUBECTL -n "$NAMESPACE" get deploy "$PG_DEPLOY" \
    -o jsonpath='{.spec.template.spec.containers[0].name}' 2>/dev/null || true)"
  [[ -n "$container" ]] || { warn "无法识别 PostgreSQL 容器名"; return 0; }
  echo "目标容器：$container"
  echo "将添加 emptyDir{medium=Memory,sizeLimit=1Gi} 并挂载到 /dev/shm。"
  if confirm "确认修改 PostgreSQL Deployment 并滚动重启？"; then
    backup_deployment "$PG_DEPLOY"
    patch="$(cat <<EOF
{"spec":{"template":{"spec":{"volumes":[{"name":"newapi-maintenance-dshm","emptyDir":{"medium":"Memory","sizeLimit":"1Gi"}}],"containers":[{"name":"$container","volumeMounts":[{"name":"newapi-maintenance-dshm","mountPath":"/dev/shm"}]}]}}}}
EOF
)"
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "$KUBECTL -n $NAMESPACE patch deploy $PG_DEPLOY --type=strategic -p '<dshm patch>'" | tee -a "$REPORT_FILE"
      return 0
    fi
    run_capture "应用 /dev/shm patch" "$KUBECTL" -n "$NAMESPACE" patch deploy "$PG_DEPLOY" \
      --type=strategic -p "$patch" || true
    run_capture "等待 PostgreSQL 滚动发布" "$KUBECTL" -n "$NAMESPACE" \
      rollout status "deployment/$PG_DEPLOY" --timeout=180s || true
    PGPOD=""
    find_pg_pod || true
    run_capture "验证 /dev/shm" "$KUBECTL" -n "$NAMESPACE" exec "$PGPOD" -- df -h /dev/shm || true
  fi
}

show_plan() {
  report_heading "建议但未自动执行的改造"
  cat <<'EOF' | tee -a "$REPORT_FILE"

- 代码：修复 period=all 的无界 count，改进 keyset 分页，避免列表读取 content/other。
- 统计：合并 stat 扫描，五个排行维度共享窗口或 snapshot。
- 数据：物化 FRT/token/error 字段，按小时/天预聚合。
- 分析层：30 天以上和全历史排行转 DuckDB/独立分析层。
- 索引：没有真实执行计划证据前，不新增大索引。
- 资源：CPU、内存、shared_buffers 需逐项基准验证，不直接全局放大 work_mem。
- 高风险：暂不自动执行 VACUUM FULL、分区迁移、删除数据和无审批的结构变更。
EOF
}

menu() {
  while true; do
    echo
    echo "${C_BOLD}new-api 维护工具 v$VERSION${C_RESET}"
    echo "context: $($KUBECTL config current-context 2>/dev/null || echo '<unknown>')"
    echo "namespace: $NAMESPACE    pg: $PG_DEPLOY    app: $APP_DEPLOY"
    [[ "$DRY_RUN" -eq 1 ]] && echo "${C_YELLOW}模式：dry-run，不执行变更${C_RESET}"
    cat <<'EOF'

  1) 完整检查
  2) 检查 Kubernetes 资源
  3) 检查 PostgreSQL 参数与连接
  4) 检查 logs 表、维护状态和索引
  5) 检查 new-api 连接池
  6) 检查 pg_stat_statements Top SQL
  7) 执行 7 天/30 天查询基线
  8) 执行 VACUUM (ANALYZE) logs
  9) 设置 logs 表 autovacuum/analyze 阈值
 10) 收敛 new-api 连接池到 30/10
 11) 将 PostgreSQL /dev/shm 调整为 1Gi
 12) 重置 pg_stat_statements
 13) 查看未自动执行的改造建议
  0) 退出并保存报告
EOF
    local choice
    read -r -p "请选择操作 [0-13]: " choice
    case "$choice" in
      1) full_check ;;
      2) find_pg_pod || true; check_kubernetes ;;
      3) find_pg_pod || true; check_pg ;;
      4) find_pg_pod || true; check_logs ;;
      5) check_app_config ;;
      6) find_pg_pod || true; check_pgss ;;
      7) find_pg_pod || true; check_query_baseline ;;
      8) find_pg_pod || true; action_vacuum ;;
      9) find_pg_pod || true; action_autovacuum ;;
      10) action_pool ;;
      11) find_pg_pod || true; action_shm ;;
      12) find_pg_pod || true; action_reset_pgss ;;
      13) show_plan ;;
      0) echo; ok "报告已保存：$REPORT_FILE"; return 0 ;;
      *) warn "无效选项：$choice" ;;
    esac
  done
}

main() {
  need_command "$KUBECTL"
  start_report
  title "new-api Kubernetes/PostgreSQL 维护工具"
  info "报告文件：$REPORT_FILE"
  info "不会读取 Secret 内容；变更操作需要逐项确认。"
  if ! "$KUBECTL" version --client >/dev/null 2>&1; then
    die "kubectl 不可用，请检查 KUBECONFIG 和当前权限"
  fi
  menu
}

main "$@"
