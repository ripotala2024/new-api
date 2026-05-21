#!/usr/bin/env bash
# Detect / select a postgres container for use by export.sh / import.sh.
# Prints exactly the chosen container name on stdout, nothing else.
# All progress / prompts go to stderr so callers can `name=$(detect-container.sh)`.
# Compatible with bash 3.2 (macOS default).

set -eu

log() { printf '%s\n' "$*" >&2; }
die() { log "ERROR: $*"; exit 1; }

command -v docker >/dev/null 2>&1 || die "docker not found in PATH"

# Find candidates: container name OR image name contains 'postgres' (case-insensitive).
names_str=$(
  docker ps --format '{{.Names}}\t{{.Image}}' \
    | awk 'BEGIN{IGNORECASE=1} /postgres/ {print $1}'
)

if [ -z "$names_str" ]; then
  die "no running postgres container found (looked for 'postgres' in name or image)"
fi

n=$(printf '%s\n' "$names_str" | wc -l | tr -d ' ')

if [ "$n" -eq 1 ]; then
  log "using container: $names_str"
  printf '%s\n' "$names_str"
  exit 0
fi

log "multiple postgres containers found:"
i=1
while IFS= read -r name; do
  img=$(docker inspect --format '{{.Config.Image}}' "$name" 2>/dev/null || echo '?')
  log "  [$i] $name  ($img)"
  i=$((i+1))
done <<EOF
$names_str
EOF

if [ -t 0 ] || [ -e /dev/tty ]; then
  printf 'select [1-%d]: ' "$n" >&2
  read -r choice </dev/tty
else
  die "non-interactive shell; pass --container <name> explicitly"
fi

case "$choice" in
  ''|*[!0-9]*) die "invalid selection: $choice" ;;
esac
if [ "$choice" -lt 1 ] || [ "$choice" -gt "$n" ]; then
  die "selection out of range: $choice"
fi

# Pick the Nth line.
printf '%s\n' "$names_str" | sed -n "${choice}p"
