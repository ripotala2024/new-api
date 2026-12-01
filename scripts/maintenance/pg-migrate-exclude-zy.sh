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

# 环境自动检测:优先 k3s(生产)，回退 docker(本地)，空则向导询问
if [[ -z "${PG_BACKEND:-}" ]]; then
  if command -v kubectl >/dev/null 2>&1 && kubectl cluster-info >/dev/null 2>&1; then
    PG_BACKEND="k3s"
  elif command -v docker >/dev/null 2>&1 && docker ps >/dev/null 2>&1; then
    PG_BACKEND="docker"
  else
    PG_BACKEND=""  # 触发向导询问
  fi
fi

PG_CONTAINER="${PG_CONTAINER:-new-api-dev-pg}"
NAMESPACE="${NAMESPACE:-newapi-master}"
POD_SELECTOR="${POD_SELECTOR:-app=postgres}"
KUBECTL="${KUBECTL:-kubectl}"
PG_HOST="${PG_HOST:-}"
PG_PORT="${PG_PORT:-5432}"
PG_USER="${PG_USER:-root}"
PG_DB="${PG_DB:-new-api}"
K8S_POD=""
DRY_RUN=0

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
      local pod_output
      if ! pod_output="$("$KUBECTL" -n "$NAMESPACE" get pod -l "$POD_SELECTOR" \
        -o jsonpath='{.items[?(@.status.phase=="Running")].metadata.name}' 2>&1)"; then
        die "kubectl 查询 postgres pod 失败: $pod_output"
      fi
      K8S_POD="$(printf '%s\n' "$pod_output" | awk '{print $1}')"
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
  psql_tuples "SELECT 1" </dev/null >/dev/null 2>&1 || die "无法连接数据库(后端=$PG_BACKEND 库=$PG_DB)"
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

  # 查询实际库表(过滤杂散空行和 zz_ 前缀测试表)
  actual=$(psql_tuples "SELECT tablename FROM pg_tables WHERE schemaname='public' AND tablename NOT LIKE 'zz\\_%'" </dev/null | grep -v '^$' | sort -u)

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
  echo "-- id 重映射避免与目标库现有日志冲突"
  echo "DO \$\$"
  echo "DECLARE"
  echo "  max_id BIGINT;"
  echo "BEGIN"
  echo "  SELECT COALESCE(MAX(id), 0) INTO max_id FROM public.logs;"
  echo "  INSERT INTO public.logs (id, user_id, created_at, type, content, username, token_name, model_name,"
  echo "                           quota, prompt_tokens, completion_tokens, use_time, is_stream, channel_id,"
  echo "                           channel_name, token_id, \"group\", ip, request_id, other, upstream_request_id, site)"
  echo "    SELECT id + max_id, user_id, created_at, type, content, username, token_name, model_name,"
  echo "           quota, prompt_tokens, completion_tokens, use_time, is_stream, channel_id,"
  echo "           channel_name, token_id, \"group\", ip, request_id, other, upstream_request_id, site"
  echo "    FROM _logs_stage"
  echo "    ON CONFLICT (id) DO NOTHING;"
  echo "END \$\$;"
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

mode_export_logs() {
  local outfile="$1"
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 仅日志导出预览: logs 过滤后行数=$(count_rows logs)"
    return
  fi
  {
    echo "-- NEWAPI_EXPORT: logs"
    echo "-- 生成时间: $(date '+%F %T')  排除用户 id=$EXCLUDE_USER_ID"
    echo "BEGIN;"
    echo "SET session_replication_role = replica;"
    emit_logs_insert
    echo "SET session_replication_role = origin;"
    echo "COMMIT;"
  } | gzip > "$outfile"
  info "日志包已生成: $outfile ($(du -h "$outfile" | cut -f1))"
}

pg_stdin() {
  case "$PG_BACKEND" in
    docker) docker exec -i "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -q -f - ;;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec -i "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" -q -f - ;;
    native)
      if [[ -n "${PGPASSWORD:-}" ]]; then
        PGPASSWORD="$PGPASSWORD" psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" -q -f -
      else
        psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" -q -f -
      fi
      ;;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND";;
  esac
}

sql_quote() {
  local s="${1//\'/\'\'}"
  printf "'%s'" "$s"
}

read_pkg_type() {
  local pkgfile="$1" first=""
  [[ -f "$pkgfile" ]] || die "文件不存在: $pkgfile"
  gzip -t "$pkgfile" 2>/dev/null || die "压缩包损坏或不是 gzip: $pkgfile"
  first="$(gzip -dc "$pkgfile" | { IFS= read -r line || true; printf '%s\n' "$line"; cat >/dev/null; })"
  sed -n 's/^-- NEWAPI_EXPORT: //p' <<<"$first"
}

gen_truncate_sql() {
  local t
  for t in "${GLOBAL_TABLES[@]}" "$USERS_TABLE" "${USER_FILTER_TABLES[@]}"; do
    printf 'TRUNCATE public."%s" RESTART IDENTITY CASCADE;\n' "$t"
  done
}

gen_placeholder_channels() {
  local prefix="$1" pkgfile="$2" now g name
  now="$(date +%s)"
  gzip -dc "$pkgfile" | sed -n 's/^-- GROUP: //p' | while IFS= read -r g; do
    [[ -n "$g" ]] || continue
    name="${prefix}-${g}"
    printf 'INSERT INTO public.channels (type, key, status, name, "group", created_time, base_url, models, priority, weight, auto_ban) SELECT 1, %s, 2, %s, %s, %s, %s, %s, 0, 0, 1 WHERE NOT EXISTS (SELECT 1 FROM public.channels WHERE name = %s);\n' \
      "$(sql_quote PLACEHOLDER)" "$(sql_quote "$name")" "$(sql_quote "$g")" "$now" "$(sql_quote '')" "$(sql_quote '')" "$(sql_quote "$name")"
  done
}

confirm_or_abort() {
  local msg="$1" ans
  [[ "$DRY_RUN" == 1 ]] && return 0
  read -r -p "$msg [y/N] " ans
  [[ "$ans" == "y" || "$ans" == "Y" ]] || die "已取消"
}

mode_import_full() {
  local pkgfile="$1" prefix="$2" typ truncate_sql
  typ="$(read_pkg_type "$pkgfile")"
  [[ "$typ" == "full" ]] || die "包类型不匹配:期望 full,实际 '${typ:-未知}'"
  truncate_sql="$(gen_truncate_sql)"
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 全量导入预览(不落库):"
    echo "$truncate_sql" | sed 's/^/  /'
    info "将导入包: $pkgfile"
    info "将创建占位渠道数=$(gen_placeholder_channels "$prefix" "$pkgfile" | grep -c '^INSERT')"
    return
  fi
  warn "全量导入将 TRUNCATE 业务表并清空目标库现有数据(channels/abilities 除外),不可恢复!"
  warn "日志 id 将重新分配以避免与目标库现有日志冲突(业务逻辑不受影响,查询仍走 request_id)"
  confirm_or_abort "确认执行全量导入?"
  psql_exec "SET session_replication_role=replica; $truncate_sql SET session_replication_role=origin;"
  gzip -dc "$pkgfile" | pg_stdin
  gen_placeholder_channels "$prefix" "$pkgfile" | pg_stdin
  info "全量导入完成,占位渠道已生成(前缀=$prefix)"
}

mode_import_logs() {
  local pkgfile="$1" typ
  typ="$(read_pkg_type "$pkgfile")"
  [[ "$typ" == "logs" ]] || die "包类型不匹配:期望 logs,实际 '${typ:-未知}'"
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 增量日志导入预览:当前 logs 行数=$(psql_tuples "SELECT count(*) FROM public.logs")"
    info "日志 id 将自动重映射(原 id + 目标库 MAX(id)),避免与现有日志冲突"
    return
  fi
  info "开始导入增量日志(id 自动重映射以避免冲突)..."
  gzip -dc "$pkgfile" | pg_stdin
  info "增量日志导入完成"
}

choose_backend() {
  [[ -n "$PG_BACKEND" ]] && return
  echo "请选择数据库连接后端:"
  echo "  1) docker  — 本机 compose (容器=$PG_CONTAINER)"
  echo "  2) k3s     — 生产 k3s (ns=$NAMESPACE pod=$POD_SELECTOR)"
  echo "  3) native  — 远程 psql (需 PG_HOST)"
  local c
  read -r -p "输入序号 [1]: " c
  case "${c:-1}" in
    1) PG_BACKEND=docker;;
    2) PG_BACKEND=k3s;;
    3) PG_BACKEND=native;;
    *) die "无效连接后端选择";;
  esac
}

usage() {
  cat <<'EOF'
用法: scripts/maintenance/pg-migrate-exclude-zy.sh [--dry-run] [--help]

向导式 PG 数据迁移工具:导出/导入时排除 id=39(sknie@baai.ac.cn) 用户相关数据。

环境变量:
  PG_BACKEND=docker|k3s|native  连接后端;不设置则向导询问
  PG_CONTAINER=new-api-dev-pg   docker 后端容器名
  NAMESPACE=newapi-master       k3s 命名空间
  POD_SELECTOR=app=postgres     k3s postgres pod selector
  PG_HOST/PG_PORT               native 后端连接信息
  PG_USER=root PG_DB=new-api    数据库用户和库名
EOF
}

wizard() {
  local mode ts outfile pkg prefix
  echo "====== new-api PG 用户数据剔除工具(排除 id=$EXCLUDE_USER_ID) ======"
  [[ "$DRY_RUN" == 1 ]] && warn "当前为 dry-run 预览模式,不写文件/不落库"
  choose_backend
  check_deps
  echo "请选择操作模式:"
  echo "  1) 提取所有数据(生成全量包)"
  echo "  2) 只提取日志数据(生成日志包)"
  echo "  3) 导入所有数据(消费全量包,TRUNCATE 重建 + 建占位渠道)"
  echo "  4) 导入增量日志(消费日志包,ON CONFLICT 去重)"
  read -r -p "输入序号: " mode
  ts="$(date +%Y%m%d_%H%M%S)"
  case "$mode" in
    1)
      assert_table_coverage
      outfile="full_${ts}.sql.gz"
      mode_export_full "$outfile"
      ;;
    2)
      outfile="logs_${ts}.sql.gz"
      mode_export_logs "$outfile"
      ;;
    3)
      read -r -p "全量包路径: " pkg
      read -r -p "业务站前缀 [灵妙业务站]: " prefix
      mode_import_full "$pkg" "${prefix:-灵妙业务站}"
      ;;
    4)
      read -r -p "日志包路径: " pkg
      mode_import_logs "$pkg"
      ;;
    *) die "无效模式";;
  esac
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

[[ "${BASH_SOURCE[0]}" == "${0}" ]] && main "$@"
