#!/usr/bin/env bash
# ============================================================
# new-api PG 渠道数据导出工具
#   导出 channels/abilities 表为 SQL
#   支持 docker/k3s 后端，中文向导式交互
# ============================================================
set -euo pipefail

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

C_RED=$'\033[31m'; C_YEL=$'\033[33m'; C_GRN=$'\033[32m'; C_RST=$'\033[0m'
info() { echo "${C_GRN}[信息]${C_RST} $*"; }
warn() { echo "${C_YEL}[警告]${C_RST} $*" >&2; }
die()  { echo "${C_RED}[错误]${C_RST} $*" >&2; exit 1; }

# 解析后端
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
psql_tuples() {
  local sql="$1"
  case "$PG_BACKEND" in
    docker) docker exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -tAc "$sql";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" -tAc "$sql";;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND";;
  esac
}

_psql() {
  local flag="$1" sql="$2"
  case "$PG_BACKEND" in
    docker) docker exec "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" "$flag" "$sql";;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" "$flag" "$sql";;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND";;
  esac
}

check_deps() {
  command -v gzip >/dev/null || die "未找到 gzip"
  resolve_backend
  psql_tuples "SELECT 1" </dev/null >/dev/null 2>&1 || die "无法连接数据库(后端=$PG_BACKEND 库=$PG_DB)"
  info "连接正常(后端=$PG_BACKEND)"
}

# 导出渠道数据
export_channels() {
  local outfile="$1"
  local channels_cnt abilities_cnt

  channels_cnt="$(psql_tuples "SELECT count(*) FROM public.channels")"
  abilities_cnt="$(psql_tuples "SELECT count(*) FROM public.abilities")"

  [[ "$channels_cnt" -eq 0 ]] && die "channels 表为空，无数据可导出"

  info "准备导出: channels $channels_cnt 行, abilities $abilities_cnt 行"

  {
    echo "-- new-api 渠道数据导出"
    echo "-- 生成时间: $(date '+%F %T')"
    echo "-- channels: $channels_cnt 行, abilities: $abilities_cnt 行"
    echo ""
    echo "BEGIN;"
    echo ""
    echo "-- 清空现有数据"
    echo "TRUNCATE public.channels RESTART IDENTITY CASCADE;"
    echo "TRUNCATE public.abilities RESTART IDENTITY CASCADE;"
    echo ""
    echo "-- 导入 channels"
    echo "COPY public.channels FROM stdin;"
    _psql -tAc "\copy (SELECT * FROM public.channels ORDER BY id) TO STDOUT"
    echo "\\."
    echo ""
    echo "-- 导入 abilities"
    echo "COPY public.abilities FROM stdin;"
    _psql -tAc "\copy (SELECT * FROM public.abilities ORDER BY \"group\", model, channel_id) TO STDOUT"
    echo "\\."
    echo ""
    echo "COMMIT;"
  } | gzip > "$outfile"

  info "导出完成: $outfile ($(du -h "$outfile" | cut -f1))"
}

usage() {
  cat <<'EOF'
用法: scripts/database/pg-channel-export.sh [outfile] [--help]

渠道数据导出工具: 导出 channels/abilities 表为 SQL.gz 压缩包

参数:
  outfile                       输出文件路径(默认 data/channels-export-<时间戳>.sql.gz)

环境变量:
  PG_BACKEND=docker|k3s         连接后端(默认 docker)
  PG_CONTAINER=new-api-dev-pg   docker 容器名
  NAMESPACE=newapi-master       k3s 命名空间
  POD_SELECTOR=app=postgres     k3s postgres pod selector
  PG_USER=root PG_DB=new-api    数据库用户和库名

示例:
  # 本地 docker 导出
  ./scripts/database/pg-channel-export.sh data/channels-lingmiao-edited.sql.gz

  # k3s 生产环境导出
  PG_BACKEND=k3s ./scripts/database/pg-channel-export.sh data/channels-prod.sql.gz
EOF
}

main() {
  local outfile=""

  while [[ $# -gt 0 ]]; do
    case "$1" in
      -h|--help) usage; exit 0;;
      -*) die "未知参数: $1";;
      *) outfile="$1";;
    esac
    shift
  done

  [[ -z "$outfile" ]] && outfile="data/channels-export-$(date +%Y%m%d_%H%M%S).sql.gz"

  echo "====== new-api PG 渠道数据导出工具 ======"
  check_deps
  export_channels "$outfile"
}

main "$@"
