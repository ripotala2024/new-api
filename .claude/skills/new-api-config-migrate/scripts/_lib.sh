#!/usr/bin/env bash
# Shared helpers for new-api-config-migrate scripts.
# Sourced by detect-container.sh, export-pricing.sh, import-pricing.sh. Compatible with bash 3.2.

log() { printf '%s\n' "$*" >&2; }
die() { log "ERROR: $*"; exit 1; }

require_cmd() {
  command -v "$1" >/dev/null 2>&1 && return 0
  log "ERROR: required command '$1' not found in PATH."
  case "$(uname -s 2>/dev/null)" in
    Linux*)
      if [ -r /etc/os-release ]; then
        # shellcheck disable=SC1091
        . /etc/os-release
        case "${ID:-}${ID_LIKE:+ }${ID_LIKE:-}" in
          *ubuntu*|*debian*) log "  install: sudo apt-get install -y $1" ;;
          *centos*|*rhel*|*tencentos*|*fedora*|*rocky*|*almalinux*)
            log "  install: sudo yum install -y $1" ;;
          *alpine*) log "  install: apk add $1" ;;
          *arch*)   log "  install: sudo pacman -S $1" ;;
          *)        log "  install: use your distro's package manager to install $1" ;;
        esac
      else
        log "  install: use your distro's package manager to install $1"
      fi
      ;;
    Darwin*) log "  install: brew install $1" ;;
    *)       log "  install: please install '$1' manually" ;;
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
  log "ERROR: cannot connect to container=$c as user=$u db=$d"
  log ""
  log "container POSTGRES_* env (passwords redacted):"
  docker exec "$c" sh -c 'env | grep -E "^POSTGRES_" | sed "s/\(PASSWORD=\).*/\1***/"' >&2 2>/dev/null || true
  log ""
  local probe_user
  probe_user=$(detect_pg_user "$c")
  [ -z "$probe_user" ] && probe_user="postgres"
  log "available roles (probed via user=$probe_user):"
  docker exec "$c" psql -U "$probe_user" -tAc '\du' >&2 2>/dev/null \
    || log "  (could not list roles; try: docker exec -it $c psql -U <user> -c '\\du')"
  log ""
  log "hint: pass --user <correct-user> explicitly, or set POSTGRES_USER in container env"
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
