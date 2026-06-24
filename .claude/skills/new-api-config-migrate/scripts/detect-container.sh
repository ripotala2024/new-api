#!/usr/bin/env bash
# Detect / select a postgres container for use by export-pricing.sh / import-pricing.sh.
# Prints exactly the chosen container name on stdout, nothing else.
# All progress / prompts go to stderr so callers can `name=$(detect-container.sh)`.
# Compatible with bash 3.2 (macOS default).

set -eu

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=_lib.sh
. "$SCRIPT_DIR/_lib.sh"

require_cmd docker

# Find candidates: container name OR image name contains 'postgres' (case-insensitive).
names_str=$(
  docker ps --format '{{.Names}}\t{{.Image}}' \
    | awk 'BEGIN{IGNORECASE=1} /postgres/ {print $1}'
)

if [ -z "$names_str" ]; then
  die "未找到运行中的 postgres 容器(按名称或镜像里的 'postgres' 查找)"
fi

n=$(printf '%s\n' "$names_str" | wc -l | tr -d ' ')

if [ "$n" -eq 1 ]; then
  log "使用容器: $names_str"
  printf '%s\n' "$names_str"
  exit 0
fi

log "发现多个 postgres 容器:"
i=1
while IFS= read -r name; do
  img=$(docker inspect --format '{{.Config.Image}}' "$name" 2>/dev/null || echo '?')
  log "  [$i] $name  ($img)"
  i=$((i+1))
done <<EOF
$names_str
EOF

printf '请选择 [1-%d]: ' "$n" >&2
if ! try_read_tty choice; then
  die "非交互式 shell(无法读取 /dev/tty);请显式传 --container <名称>"
fi

case "$choice" in
  ''|*[!0-9]*) die "无效选择: $choice" ;;
esac
if [ "$choice" -lt 1 ] || [ "$choice" -gt "$n" ]; then
  die "选择超出范围: $choice"
fi

# Pick the Nth line.
printf '%s\n' "$names_str" | sed -n "${choice}p"
