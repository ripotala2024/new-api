#!/usr/bin/env bash
# Shared helpers for new-api-config-migrate scripts.
# Sourced by detect-container.sh, export-pricing.sh, import-pricing.sh. Compatible with bash 3.2.

log() { printf '%s\n' "$*" >&2; }
die() { log "错误: $*"; exit 1; }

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

# detect_pg_user <container>
# Echo POSTGRES_USER env from the container, or empty if not set / probe failed.
detect_pg_user() {
  local c="$1"
  docker exec "$c" sh -c 'printf "%s" "${POSTGRES_USER:-}"' 2>/dev/null || true
}

# preflight <container> <db> <user>
# Verify we can connect; on failure dump diagnostics (env + roles) then exit 1.
preflight() {
  local c="$1" d="$2" u="$3"
  if docker exec -i "$c" psql -U "$u" -d "$d" -tAc 'SELECT 1' >/dev/null 2>&1; then
    return 0
  fi
  log ""
  log "错误: 无法以 用户=$u 库=$d 连接容器=$c"
  log ""
  log "容器 POSTGRES_* 环境变量(密码已隐去):"
  docker exec "$c" sh -c 'env | grep -E "^POSTGRES_" | sed "s/\(PASSWORD=\).*/\1***/"' >&2 2>/dev/null || true
  log ""
  local probe_user
  probe_user=$(detect_pg_user "$c")
  [ -z "$probe_user" ] && probe_user="postgres"
  log "可用角色(以 用户=$probe_user 探测):"
  docker exec "$c" psql -U "$probe_user" -tAc '\du' >&2 2>/dev/null \
    || log "  (无法列出角色;可尝试: docker exec -it $c psql -U <用户> -c '\\du')"
  log ""
  log "提示: 显式传 --user <正确用户>,或在容器环境设置 POSTGRES_USER"
  exit 1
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
