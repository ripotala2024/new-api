#!/usr/bin/env bash
# 铁律 7：ops-site 生产路径禁止 GORM AutoMigrate。
# 命中即非 0 退出（被 build.sh / CI 用作前置检查）。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# 仅扫 ops-site/cmd 与 ops-site/internal；scripts/ docs/ web/ 不入扫描范围。
HITS="$(grep -rEn 'AutoMigrate\(' \
  --include='*.go' \
  "$ROOT/cmd" "$ROOT/internal" || true)"

if [ -n "$HITS" ]; then
  echo "[check_no_automigrate] FORBIDDEN AutoMigrate call(s):" >&2
  echo "$HITS" >&2
  exit 1
fi

echo "[check_no_automigrate] OK: no AutoMigrate in ops-site/{cmd,internal}"
