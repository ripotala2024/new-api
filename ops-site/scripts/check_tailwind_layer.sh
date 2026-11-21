#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

missing=0
while IFS= read -r file; do
  if [[ "$file" == *.test.html ]]; then
    continue
  fi
  if ! rg -q '/static/tailwind\.css' "$file"; then
    echo "Tailwind layer missing: $file" >&2
    missing=1
  fi
  if rg -q '<style|/f/[^"]+\.css' "$file"; then
    echo "Page-local stylesheet remains: $file" >&2
    missing=1
  fi
done < <(rg -l '<body' internal/feature internal/shell --glob '*.html' --glob '*.go' --glob '!**/*_test.go' --glob '!**/static/app/**' | sort -u)

if (( missing != 0 )); then
  exit 1
fi

if [[ ! -s internal/shell/server/static/tailwind.css ]]; then
  echo "Embedded Tailwind stylesheet missing: internal/shell/server/static/tailwind.css" >&2
  exit 1
fi

echo "Tailwind layer check passed"
