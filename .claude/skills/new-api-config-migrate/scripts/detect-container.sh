#!/usr/bin/env bash
# Detect / select a postgres container (docker) or pod (kubectl) for use by
# export-*.sh / import-*.sh.
# Prints exactly the chosen target name on stdout, nothing else.
# All progress / prompts go to stderr so callers can `name=$(detect-container.sh)`.
# Compatible with bash 3.2 (macOS default).

set -eu

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=_lib.sh
. "$SCRIPT_DIR/_lib.sh"

require_runtime

# ---- kubectl 运行时:直接用 MIGRATE_K8S_POD,或在 namespace 内按名称探测 ----
if [ "$MIGRATE_RUNTIME" = "kubectl" ]; then
  if [ -n "$MIGRATE_K8S_POD" ]; then
    log "使用 pod: $MIGRATE_K8S_POD (namespace=$MIGRATE_K8S_NS)"
    printf '%s\n' "$MIGRATE_K8S_POD"
    exit 0
  fi
  pods_str=$(
    $MIGRATE_KUBECTL -n "$MIGRATE_K8S_NS" get pods \
      --field-selector=status.phase=Running \
      -o 'jsonpath={range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null \
      | awk 'BEGIN{IGNORECASE=1} /postgres|pg/ {print}'
  )
  [ -n "$pods_str" ] || die "namespace=$MIGRATE_K8S_NS 内未找到运行中的 postgres pod;请用 --container <pod> 或设 MIGRATE_K8S_POD"
  n=$(printf '%s\n' "$pods_str" | wc -l | tr -d ' ')
  if [ "$n" -eq 1 ]; then
    log "使用 pod: $pods_str (namespace=$MIGRATE_K8S_NS)"
    printf '%s\n' "$pods_str"
    exit 0
  fi
  log "在 namespace=$MIGRATE_K8S_NS 内发现多个候选 pod:"
  i=1
  while IFS= read -r name; do
    log "  [$i] $name"
    i=$((i+1))
  done <<EOF
$pods_str
EOF
  printf '请选择 [1-%d]: ' "$n" >&2
  if ! try_read_tty choice; then
    die "非交互式 shell(无法读取 /dev/tty);请显式传 --container <pod> 或设 MIGRATE_K8S_POD"
  fi
  case "$choice" in
    ''|*[!0-9]*) die "无效选择: $choice" ;;
  esac
  if [ "$choice" -lt 1 ] || [ "$choice" -gt "$n" ]; then
    die "选择超出范围: $choice"
  fi
  printf '%s\n' "$pods_str" | sed -n "${choice}p"
  exit 0
fi

# ---- docker 运行时(默认) ----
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
