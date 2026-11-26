#!/usr/bin/env bash
# ============================================================
# new-api PG 数据库清理工具 - 生成主站
#   禁用 id=39 (sknie@baai.ac.cn) 用户及其令牌
#   生成「灵妙AI」主站数据库
#   支持 docker/k3s 后端，--dry-run，中文向导式交互
# ============================================================
set -euo pipefail

readonly TARGET_USER_ID=39
readonly SITE_NAME="灵妙AI"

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
K8S_POD=""
DRY_RUN=0

C_RED=$'\033[31m'; C_YEL=$'\033[33m'; C_GRN=$'\033[32m'; C_RST=$'\033[0m'
info() { echo "${C_GRN}[信息]${C_RST} $*"; }
warn() { echo "${C_YEL}[警告]${C_RST} $*" >&2; }
die()  { echo "${C_RED}[错误]${C_RST} $*" >&2; exit 1; }

readonly USERS_TABLE="users"
readonly TOKENS_TABLE="tokens"

# 清空表(渠道后续单独导入)
readonly TRUNCATE_TABLES=(channels abilities)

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

# 统一 psql 执行
psql_exec() {
  local sql="$1"
  case "$PG_BACKEND" in
    docker) docker exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -c "$sql";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" -c "$sql";;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND";;
  esac
}

psql_tuples() {
  local sql="$1"
  case "$PG_BACKEND" in
    docker) docker exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -tAc "$sql";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" -tAc "$sql";;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND";;
  esac
}

check_deps() {
  resolve_backend
  psql_tuples "SELECT 1" </dev/null >/dev/null 2>&1 || die "无法连接数据库(后端=$PG_BACKEND 库=$PG_DB)"
  info "连接正常(后端=$PG_BACKEND)"
}

# 统计待禁用行数
count_target_rows() {
  local t="$1"
  if [[ "$t" == "$USERS_TABLE" ]]; then
    psql_tuples "SELECT count(*) FROM public.\"$t\" WHERE id = $TARGET_USER_ID AND status <> 2"
  elif [[ "$t" == "$TOKENS_TABLE" ]]; then
    psql_tuples "SELECT count(*) FROM public.\"$t\" WHERE user_id = $TARGET_USER_ID AND status <> 2"
  fi
}

# 二次确认
confirm_or_abort() {
  local msg="$1" ans
  [[ "$DRY_RUN" == 1 ]] && return 0
  read -r -p "$msg [y/N] " ans
  [[ "$ans" == "y" || "$ans" == "Y" ]] || die "已取消"
}

# 执行清理
execute_cleanup() {
  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 清理预览(不实际修改):"
    local user_cnt token_cnt
    user_cnt="$(count_target_rows "$USERS_TABLE")"
    token_cnt="$(count_target_rows "$TOKENS_TABLE")"
    echo "  users 表: 禁用 id=$TARGET_USER_ID, 预估 $user_cnt 行"
    echo "  tokens 表: 禁用 user_id=$TARGET_USER_ID, 预估 $token_cnt 行"
    info "  channels/abilities: TRUNCATE(清空)"
    return
  fi

  warn "即将禁用 id=$TARGET_USER_ID (sknie@baai.ac.cn) 用户及其令牌,生成「${SITE_NAME}」数据库!"
  warn "历史数据保留(不删除),仅设置 status=2(禁用)"
  confirm_or_abort "确认执行清理?"

  info "开始清理..."

  # 禁用用户
  local user_cnt; user_cnt="$(psql_tuples "SELECT count(*) FROM public.\"$USERS_TABLE\" WHERE id = $TARGET_USER_ID AND status <> 2")"
  if [[ "$user_cnt" -gt 0 ]]; then
    info "禁用 users 表 id=$TARGET_USER_ID ($user_cnt 行)..."
    psql_exec "UPDATE public.\"$USERS_TABLE\" SET status = 2 WHERE id = $TARGET_USER_ID;"
  else
    info "users 表 id=$TARGET_USER_ID 已是禁用状态，跳过"
  fi

  # 禁用令牌
  local token_cnt; token_cnt="$(psql_tuples "SELECT count(*) FROM public.\"$TOKENS_TABLE\" WHERE user_id = $TARGET_USER_ID AND status <> 2")"
  if [[ "$token_cnt" -gt 0 ]]; then
    info "禁用 tokens 表 user_id=$TARGET_USER_ID ($token_cnt 行)..."
    psql_exec "UPDATE public.\"$TOKENS_TABLE\" SET status = 2 WHERE user_id = $TARGET_USER_ID;"
  else
    info "tokens 表 user_id=$TARGET_USER_ID 已全部禁用，跳过"
  fi

  # 清空 channels/abilities
  for t in "${TRUNCATE_TABLES[@]}"; do
    info "清空 $t 表..."
    psql_exec "TRUNCATE public.\"$t\" RESTART IDENTITY CASCADE;"
  done

  info "清理完成! 数据库已配置为「${SITE_NAME}」(id=$TARGET_USER_ID 用户和令牌已禁用,历史数据保留)"
}

usage() {
  cat <<'EOF'
用法: scripts/maintenance/pg-cleanup-drop-zy.sh [--dry-run] [--help]

PG 数据库清理工具:禁用 id=39(sknie@baai.ac.cn) 用户和令牌,生成「灵妙AI」主站。

操作内容:
  1. 禁用 users 表 id=39 用户 (status=2)
  2. 禁用 tokens 表该用户的所有令牌 (status=2)
  3. 清空 channels/abilities 表(后续单独导入)
  4. 历史数据(logs/quota_data等)全部保留,不删除

环境变量:
  PG_BACKEND=docker|k3s         连接后端(默认自动检测)
  PG_CONTAINER=new-api-dev-pg   docker 容器名
  NAMESPACE=newapi-master       k3s 命名空间
  POD_SELECTOR=app=postgres     k3s postgres pod selector
  PG_USER=root PG_DB=new-api    数据库用户和库名

示例:
  # 本地 docker 测试
  ./scripts/maintenance/pg-cleanup-drop-zy.sh --dry-run

  # k3s 生产环境
  ./scripts/maintenance/pg-cleanup-drop-zy.sh
EOF
}

wizard() {
  echo "====== new-api PG 清理工具 - 生成「${SITE_NAME}」主站 ======"
  [[ "$DRY_RUN" == 1 ]] && warn "当前为 dry-run 预览模式,不实际修改数据"
  check_deps
  execute_cleanup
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
