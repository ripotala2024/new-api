#!/usr/bin/env bash
# Shared helpers for new-api-config-migrate scripts.
# Sourced by detect-container.sh, export-pricing.sh, import-pricing.sh. Compatible with bash 3.2.

log() { printf '%s\n' "$*" >&2; }
die() { log "错误: $*"; exit 1; }

# ============================================================
# 运行时抽象层 — 在容器编排后端之间切换执行 psql/sh。
#
# 默认后端是 docker(向后兼容);设置 MIGRATE_RUNTIME=kubectl 可改走 k8s。
# 各脚本一律通过 rt_exec / rt_exec_i 进入容器,不再直接调用 docker。
#
# 环境变量:
#   MIGRATE_RUNTIME   docker(默认) | kubectl
#   MIGRATE_K8S_NS    kubectl 模式下的 namespace(默认 default)
#   MIGRATE_K8S_POD   kubectl 模式下的目标 pod。若设置,可作为 detect 的默认值。
#   MIGRATE_KUBECTL   kubectl 可执行文件(默认 kubectl;可设为 "k3s kubectl")
#
# 约定:这两个函数的第一个参数 <target> 是「容器名(docker)」或「pod 名
# (kubectl)」,与 --container 参数、detect-container.sh 的输出保持一致,
# 这样上层脚本无需关心运行时差异。
# ============================================================

MIGRATE_RUNTIME="${MIGRATE_RUNTIME:-docker}"
MIGRATE_K8S_NS="${MIGRATE_K8S_NS:-default}"
MIGRATE_K8S_POD="${MIGRATE_K8S_POD:-}"
MIGRATE_KUBECTL="${MIGRATE_KUBECTL:-kubectl}"
# 导出,使顶层编排脚本(export-all/import-all/migrate)以子进程方式调用各
# section 脚本时,运行时选择能自动透传,无需逐个加参数。
export MIGRATE_RUNTIME MIGRATE_K8S_NS MIGRATE_K8S_POD MIGRATE_KUBECTL

# rt_cli — 当前运行时所需的命令名(用于 require_cmd 检查)。
# kubectl 模式下若 MIGRATE_KUBECTL 形如 "k3s kubectl",取第一个词。
rt_cli() {
  case "$MIGRATE_RUNTIME" in
    kubectl) printf '%s' "${MIGRATE_KUBECTL%% *}" ;;
    *)       printf 'docker' ;;
  esac
}

# rt_exec <target> <cmd...>
# 在目标容器/pod 内执行命令(无 stdin 透传)。
rt_exec() {
  local target="$1"; shift
  case "$MIGRATE_RUNTIME" in
    kubectl) $MIGRATE_KUBECTL -n "$MIGRATE_K8S_NS" exec "$target" -- "$@" ;;
    *)       docker exec "$target" "$@" ;;
  esac
}

# rt_exec_i <target> <cmd...>
# 同上,但透传 stdin(用于 psql 从 heredoc / 文件读 SQL)。
rt_exec_i() {
  local target="$1"; shift
  case "$MIGRATE_RUNTIME" in
    kubectl) $MIGRATE_KUBECTL -n "$MIGRATE_K8S_NS" exec -i "$target" -- "$@" ;;
    *)       docker exec -i "$target" "$@" ;;
  esac
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 && return 0
  log "错误: 未在 PATH 中找到所需命令 '$1'。"
  case "$(uname -s 2>/dev/null)" in
    Linux*)
      if [ -r /etc/os-release ]; then
        # shellcheck disable=SC1091
        . /etc/os-release
        case "${ID:-}${ID_LIKE:+ }${ID_LIKE:-}" in
          *ubuntu*|*debian*) log "  安装: sudo apt-get install -y $1" ;;
          *centos*|*rhel*|*tencentos*|*fedora*|*rocky*|*almalinux*)
            log "  安装: sudo yum install -y $1" ;;
          *alpine*) log "  安装: apk add $1" ;;
          *arch*)   log "  安装: sudo pacman -S $1" ;;
          *)        log "  安装: 请用你的发行版包管理器安装 $1" ;;
        esac
      else
        log "  安装: 请用你的发行版包管理器安装 $1"
      fi
      ;;
    Darwin*) log "  安装: brew install $1" ;;
    *)       log "  安装: 请手动安装 '$1'" ;;
  esac
  exit 1
}

# require_runtime — 检查当前运行时后端所需的 CLI 是否就绪。
# docker 模式查 docker;kubectl 模式查 kubectl(或 MIGRATE_KUBECTL 的第一个词)。
require_runtime() {
  require_cmd "$(rt_cli)"
}

# detect_pg_user <target>
# Echo POSTGRES_USER env from the container/pod, or empty if not set / probe failed.
detect_pg_user() {
  local c="$1"
  rt_exec "$c" sh -c 'printf "%s" "${POSTGRES_USER:-}"' 2>/dev/null || true
}

# preflight <target> <db> <user>
# Verify we can connect; on failure dump diagnostics (env + roles) then exit 1.
preflight() {
  local c="$1" d="$2" u="$3"
  if rt_exec_i "$c" psql -U "$u" -d "$d" -tAc 'SELECT 1' >/dev/null 2>&1; then
    return 0
  fi
  log ""
  log "错误: 无法以 用户=$u 库=$d 连接 $MIGRATE_RUNTIME 目标=$c"
  log ""
  log "目标 POSTGRES_* 环境变量(密码已隐去):"
  rt_exec "$c" sh -c 'env | grep -E "^POSTGRES_" | sed "s/\(PASSWORD=\).*/\1***/"' >&2 2>/dev/null || true
  log ""
  local probe_user
  probe_user=$(detect_pg_user "$c")
  [ -z "$probe_user" ] && probe_user="postgres"
  log "可用角色(以 用户=$probe_user 探测):"
  rt_exec "$c" psql -U "$probe_user" -tAc '\du' >&2 2>/dev/null \
    || log "  (无法列出角色;可尝试: 进入目标后执行 psql -U <用户> -c '\\du')"
  log ""
  log "提示: 显式传 --user <正确用户>,或在容器/pod 环境设置 POSTGRES_USER"
  exit 1
}

# detect_cch_k8s_addr
# 探测本机 cch 是否运行在 k8s 中,若是则回显其业务 Service 的集群内地址
# <svc>.<ns>.svc.cluster.local:<port> 到 stdout;否则回显空串。
#
# 纯只读探测(kubectl get):任何一步失败/无 kubectl/无候选都静默返回空,
# 绝不报错或中断调用方。诊断信息走 stderr。
# 用于导入渠道时把内网地址(OLD_HOST)建议替换为集群内可达地址。
#
# 探测规则:
#   1) 找名字含 'cch' 的 namespace(不区分大小写,取第一个)。
#   2) 该 ns 内列 service,排除基础设施(postgres/redis/mysql/...)。
#   3) 剩余里优先名字含 app/cch/web/api/gateway,否则取第一个。
#   4) 取该 service 的首个端口,拼成集群内 DNS 地址。
detect_cch_k8s_addr() {
  local kc="" ns svc port svcs
  # kubectl 可执行优先用 MIGRATE_KUBECTL 的第一个词;否则探 kubectl / k3s。
  if command -v "${MIGRATE_KUBECTL%% *}" >/dev/null 2>&1; then
    kc="$MIGRATE_KUBECTL"
  elif command -v kubectl >/dev/null 2>&1; then
    kc="kubectl"
  elif command -v k3s >/dev/null 2>&1; then
    kc="k3s kubectl"
  else
    return 0
  fi

  ns=$($kc get ns -o 'jsonpath={range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null \
        | awk 'BEGIN{IGNORECASE=1} /cch/ {print; exit}')
  [ -n "$ns" ] || return 0

  svcs=$($kc -n "$ns" get svc -o 'jsonpath={range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null \
        | grep -vEi 'postgres|redis|mysql|mariadb|mongo|memcache|rabbit|kafka|(^|-)db($|-)|(^|-)cache($|-)')
  [ -n "$svcs" ] || return 0

  svc=$(printf '%s\n' "$svcs" | grep -iE 'app|cch|web|api|gateway' | head -1)
  [ -n "$svc" ] || svc=$(printf '%s\n' "$svcs" | head -1)
  [ -n "$svc" ] || return 0

  port=$($kc -n "$ns" get svc "$svc" -o 'jsonpath={.spec.ports[0].port}' 2>/dev/null)
  [ -n "$port" ] || return 0

  printf '%s.%s.svc.cluster.local:%s' "$svc" "$ns" "$port"
}

# try_read_tty <varname>
# Attempt to read a line from /dev/tty into the named variable. Return 0 on success.
# Treats /dev/tty existing but unreadable (sandboxes, non-interactive shells) as failure.
# stderr of the whole group is redirected so bash's "No such device" complaint stays quiet.
try_read_tty() {
  local __varname="$1"
  local __ans
  if { read -r __ans </dev/tty; } 2>/dev/null; then
    eval "$__varname=\$__ans"
    return 0
  fi
  return 1
}
