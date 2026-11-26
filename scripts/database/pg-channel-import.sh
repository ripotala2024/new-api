#!/usr/bin/env bash
# ============================================================
# new-api PG 渠道数据导入工具
#   导入 channels/abilities SQL 到数据库
#   支持 docker/k3s 后端，--dry-run，中文向导式交互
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
DRY_RUN=0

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

pg_stdin() {
  case "$PG_BACKEND" in
    docker) docker exec -i "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -q -f - ;;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec -i "$K8S_POD" -- psql -U "$PG_USER" -d "$PG_DB" -q -f - ;;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND";;
  esac
}

check_deps() {
  command -v gzip >/dev/null || die "未找到 gzip"
  resolve_backend
  psql_tuples "SELECT 1" </dev/null >/dev/null 2>&1 || die "无法连接数据库(后端=$PG_BACKEND 库=$PG_DB)"
  info "连接正常(后端=$PG_BACKEND)"
}

# 二次确认
confirm_or_abort() {
  local msg="$1" ans
  [[ "$DRY_RUN" == 1 ]] && return 0
  read -r -p "$msg [y/N] " ans
  [[ "$ans" == "y" || "$ans" == "Y" ]] || die "已取消"
}

# 读取包类型
read_pkg_type() {
  local pkgfile="$1" first=""
  [[ -f "$pkgfile" ]] || die "文件不存在: $pkgfile"

  if [[ "$pkgfile" =~ \.gz$ ]]; then
    gzip -t "$pkgfile" 2>/dev/null || die "压缩包损坏或不是 gzip: $pkgfile"
    first="$(gzip -dc "$pkgfile" | { IFS= read -r line || true; printf '%s\n' "$line"; cat >/dev/null; })"
  else
    first="$(head -1 "$pkgfile")"
  fi

  if grep -q "渠道数据导出\|channels\|渠道配置\|灵妙AI" <<<"$first"; then
    echo "channels"
  else
    echo "unknown"
  fi
}

# 导入渠道数据
import_channels() {
  local pkgfile="$1" typ

  typ="$(read_pkg_type "$pkgfile")"
  [[ "$typ" == "channels" ]] || die "不是有效的渠道数据导出包: $pkgfile"

  local old_channels old_abilities
  old_channels="$(psql_tuples "SELECT count(*) FROM public.channels")"
  old_abilities="$(psql_tuples "SELECT count(*) FROM public.abilities")"

  if [[ "$DRY_RUN" == 1 ]]; then
    info "[dry-run] 导入预览(不落库):"
    echo "  当前 channels: $old_channels 行, abilities: $old_abilities 行"
    echo "  将执行 TRUNCATE 清空并导入新数据"
    echo "  导入包: $pkgfile"
    return
  fi

  warn "导入将清空 channels/abilities 并替换为导入包数据,不可恢复!"
  warn "当前库: channels $old_channels 行, abilities $old_abilities 行"
  confirm_or_abort "确认执行导入?"

  info "开始导入..."

  if [[ "$pkgfile" =~ \.gz$ ]]; then
    gzip -dc "$pkgfile" | pg_stdin
  else
    pg_stdin < "$pkgfile"
  fi

  local new_channels new_abilities
  new_channels="$(psql_tuples "SELECT count(*) FROM public.channels")"
  new_abilities="$(psql_tuples "SELECT count(*) FROM public.abilities")"

  info "导入完成! channels: $new_channels 行, abilities: $new_abilities 行"
}

usage() {
  cat <<'EOF'
用法: scripts/database/pg-channel-import.sh <sqlfile> [--dry-run] [--help]

渠道数据导入工具: 导入 channels/abilities SQL 到数据库

参数:
  sqlfile                       SQL 文件路径(.sql 或 .sql.gz)
  --dry-run                     预览模式,不实际导入

环境变量:
  PG_BACKEND=docker|k3s         连接后端(默认 docker)
  PG_CONTAINER=new-api-dev-pg   docker 容器名
  NAMESPACE=newapi-master       k3s 命名空间
  POD_SELECTOR=app=postgres     k3s postgres pod selector
  PG_USER=root PG_DB=new-api    数据库用户和库名

示例:
  # 本地 docker 测试
  ./scripts/database/pg-channel-import.sh data/channels-lingmiao.sql --dry-run

  # k3s 生产环境导入
  PG_BACKEND=k3s ./scripts/database/pg-channel-import.sh data/channels-lingmiao-edited.sql.gz
EOF
}

main() {
  local sqlfile=""

  while [[ $# -gt 0 ]]; do
    case "$1" in
      --dry-run) DRY_RUN=1;;
      -h|--help) usage; exit 0;;
      -*) die "未知参数: $1";;
      *) sqlfile="$1";;
    esac
    shift
  done

  [[ -z "$sqlfile" ]] && die "请指定 SQL 文件路径"

  echo "====== new-api PG 渠道数据导入工具 ======"
  [[ "$DRY_RUN" == 1 ]] && warn "当前为 dry-run 预览模式,不实际导入"
  check_deps
  import_channels "$sqlfile"
}

main "$@"
