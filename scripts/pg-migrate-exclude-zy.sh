#!/usr/bin/env bash
# ============================================================
# new-api PG 用户数据剔除导出/导入工具
#   剔除 id=39 (sknie@baai.ac.cn) 用户相关数据后导出/导入
#   四模式:1 提取全部 2 仅提取日志 3 导入全部 4 导入增量日志
#   全模式支持 --dry-run,中文向导式交互
#   连接后端:docker(本机 compose) / k3s(生产) / native(远程 psql)
# ============================================================
set -euo pipefail

readonly EXCLUDE_USER_ID=39
readonly EXCLUDE_GROUPS=("default" "VIP1" "repro")

PG_BACKEND="${PG_BACKEND:-}"          # docker | k3s | native,空则向导询问
PG_CONTAINER="${PG_CONTAINER:-new-api-dev-pg}"
NAMESPACE="${NAMESPACE:-newapi-master}"
POD_SELECTOR="${POD_SELECTOR:-app=postgres}"
KUBECTL="${KUBECTL:-kubectl}"
PG_HOST="${PG_HOST:-}"
PG_PORT="${PG_PORT:-5432}"
PG_USER="${PG_USER:-root}"
PG_DB="${PG_DB:-new-api}"
K8S_POD=""
DRY_RUN="${DRY_RUN:-0}"

C_RED=$'\033[31m'; C_YEL=$'\033[33m'; C_GRN=$'\033[32m'; C_RST=$'\033[0m'
info() { echo "${C_GRN}[信息]${C_RST} $*"; }
warn() { echo "${C_YEL}[警告]${C_RST} $*" >&2; }
die()  { echo "${C_RED}[错误]${C_RST} $*" >&2; exit 1; }

# 解析后端;k3s 时动态取 Running pod 名
resolve_backend() {
  case "$PG_BACKEND" in
    docker)
      command -v docker >/dev/null || die "未找到 docker"
      ;;
    k3s)
      command -v "$KUBECTL" >/dev/null || die "未找到 kubectl"
      if ! K8S_POD="$("$KUBECTL" -n "$NAMESPACE" get pod -l "$POD_SELECTOR" \
        -o jsonpath='{.items[?(@.status.phase=="Running")].metadata.name}' 2>&1 | awk '{print $1}')"; then
        die "kubectl 查询 postgres pod 失败: $K8S_POD"
      fi
      [[ -n "$K8S_POD" ]] || die "未找到 Running 的 postgres pod (ns=$NAMESPACE selector=$POD_SELECTOR)"
      info "k3s 目标 pod: $K8S_POD"
      ;;
    native)
      command -v psql >/dev/null || die "未找到 psql"
      [[ -n "$PG_HOST" ]] || die "native 后端需设置 PG_HOST"
      ;;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND(应为 docker/k3s/native)";;
  esac
}

# 统一 psql 执行:$1=psql flag(-c/-tAc), $2=sql;stdin 透传(供 COPY FROM 导入)
_psql() {
  local flag="$1" sql="$2"
  case "$PG_BACKEND" in
    docker) docker exec -i "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" "$flag" "$sql";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec -i "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" "$flag" "$sql";;
    native)
      if [[ -n "${PGPASSWORD:-}" ]]; then
        PGPASSWORD="$PGPASSWORD" psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" "$flag" "$sql"
      else
        psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" "$flag" "$sql"
      fi
      ;;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND";;
  esac
}
psql_exec()   { _psql -c   "$1"; }
psql_tuples() { _psql -tAc "$1"; }

check_deps() {
  command -v gzip >/dev/null || die "未找到 gzip"
  resolve_backend
  psql_tuples "SELECT 1" >/dev/null 2>&1 || die "无法连接数据库(后端=$PG_BACKEND 库=$PG_DB)"
  info "连接正常(后端=$PG_BACKEND)"
}

# ============================================================
# 表清单常量:行级过滤、全量保留、跳过表
# ============================================================

# 行级过滤:WHERE user_id != EXCLUDE_USER_ID
readonly USER_FILTER_TABLES=(
  logs tokens quota_data token_depts login_logs redemptions
  two_fas two_fa_backup_codes checkins midjourneys passkey_credentials
  tasks top_ups user_oauth_bindings user_subscriptions
  subscription_orders subscription_pre_consume_records
)

readonly USERS_TABLE="users"   # WHERE id != EXCLUDE_USER_ID

# 全量保留(无 WHERE)
readonly GLOBAL_TABLES=(
  options models authz_roles casbin_rule custom_oauth_providers
  prefill_groups sql_exec_logs sql_templates subscription_plans
  system_instances system_task_locks system_tasks perf_metrics vendors setups
)

# 不导出:重建渠道时用占位替代
readonly SKIP_TABLES=(channels abilities)

# ============================================================
# 表全集校验函数
# ============================================================

assert_table_coverage() {
  local registered actual unregistered missing

  # 生成已登记表的有序列表
  registered=$(printf '%s\n' "${USER_FILTER_TABLES[@]}" "$USERS_TABLE" \
    "${GLOBAL_TABLES[@]}" "${SKIP_TABLES[@]}" | sort -u)

  # 查询实际库表(过滤杂散空行)
  actual=$(psql_tuples "SELECT tablename FROM pg_tables WHERE schemaname='public'" | grep -v '^$' | sort -u)

  # 找出未登记的表(实际有、登记中没有)——漏导风险
  unregistered=$(comm -13 <(echo "$registered") <(echo "$actual"))
  if [[ -n "$unregistered" ]]; then
    warn "发现未登记的表(可能漏导),请更新脚本表清单:"
    echo "$unregistered" >&2
    die "表清单不完整,已中止"
  fi

  # 找出登记了但库中不存在的表(表名手误/表已删除)
  missing=$(comm -23 <(echo "$registered") <(echo "$actual"))
  if [[ -n "$missing" ]]; then
    warn "登记的表在库中不存在(表名可能手误或表已删除):"
    echo "$missing" >&2
    die "表清单与实际库不符,已中止"
  fi

  info "表清单校验通过($(echo "$actual" | wc -l | tr -d ' ') 张表)"
}

# ============================================================
# 导出核心函数:where_clause / count_rows / emit_copy / collect_groups
# ============================================================

where_clause() {
  local t="$1"
  if [[ "$t" == "$USERS_TABLE" ]]; then
    echo "WHERE id <> $EXCLUDE_USER_ID"; return
  fi
  local ft
  for ft in "${USER_FILTER_TABLES[@]}"; do
    [[ "$ft" == "$t" ]] && { echo "WHERE user_id <> $EXCLUDE_USER_ID"; return; }
  done
  echo ""   # 全局表无过滤
}
count_rows() {
  local t="$1"
  psql_tuples "SELECT count(*) FROM public.\"$t\" $(where_clause "$t")"
}

# 输出可被 psql 直接执行的 COPY 数据块。用服务端 COPY (SELECT..) TO STDOUT。
emit_copy() {
  local t="$1" wc; wc="$(where_clause "$t")"
  echo "COPY public.\"$t\" FROM stdin;"
  _psql -tAc "\copy (SELECT * FROM public.\"$t\" $wc) TO STDOUT"
  echo "\\."
  echo ""
}

# 输出分组清单(每行一个),排除 EXCLUDE_GROUPS
collect_groups() {
  local notin; notin=$(printf "'%s'," "${EXCLUDE_GROUPS[@]}"); notin="${notin%,}"
  psql_tuples "SELECT DISTINCT \"group\" FROM abilities WHERE \"group\" NOT IN ($notin) ORDER BY \"group\""
}

# logs 专用:输出幂等 INSERT 格式(临时表 + ON CONFLICT DO NOTHING)
emit_logs_insert() {
  local wc; wc="$(where_clause logs)"
  echo "CREATE TEMP TABLE _logs_stage (LIKE public.logs INCLUDING DEFAULTS) ON COMMIT DROP;"
  echo "COPY _logs_stage FROM stdin;"
  _psql -tAc "\copy (SELECT * FROM public.logs $wc) TO STDOUT"
  echo "\\."
  echo "INSERT INTO public.logs SELECT * FROM _logs_stage ON CONFLICT (id) DO NOTHING;"
  echo ""
}

# 模式 1:全量包导出(全局表 + users + 过滤表 + logs 增量格式 + 分组清单)
mode_export_full() {
  local outfile="$1" t
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 全量导出预览(不写文件):"
    for t in "${GLOBAL_TABLES[@]}" "$USERS_TABLE" "${USER_FILTER_TABLES[@]}"; do
      printf "  %-36s 过滤后行数=%s\n" "$t" "$(count_rows "$t")"
    done
    info "  占位分组数=$(collect_groups | grep -c .)"
    return
  fi
  {
    echo "-- NEWAPI_EXPORT: full"
    echo "-- 生成时间: $(date '+%F %T')  排除用户 id=$EXCLUDE_USER_ID"
    echo "BEGIN;"
    echo "SET session_replication_role = replica;"
    # 全局表 + users + 过滤表(logs 用 INSERT,其余 COPY);TRUNCATE 由导入侧做
    for t in "${GLOBAL_TABLES[@]}" "$USERS_TABLE"; do emit_copy "$t"; done
    for t in "${USER_FILTER_TABLES[@]}"; do
      [[ "$t" == "logs" ]] && emit_logs_insert || emit_copy "$t"
    done
    echo "-- __groups__"
    collect_groups | while IFS= read -r g; do echo "-- GROUP: $g"; done
    echo "SET session_replication_role = origin;"
    echo "COMMIT;"
  } | gzip > "$outfile"
  info "全量包已生成: $outfile ($(du -h "$outfile" | cut -f1))"
}

mode_export_logs_only() {
  local outfile="$1"
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 仅日志导出预览: logs 过滤后行数=$(count_rows logs)"
    return
  fi
  {
    echo "-- NEWAPI_EXPORT: logs_only"
    echo "-- 生成时间: $(date '+%F %T')  排除用户 id=$EXCLUDE_USER_ID"
    echo "BEGIN;"
    echo "SET session_replication_role = replica;"
    emit_logs_insert
    echo "SET session_replication_role = origin;"
    echo "COMMIT;"
  } | gzip > "$outfile"
  info "日志包已生成: $outfile ($(du -h "$outfile" | cut -f1))"
}
