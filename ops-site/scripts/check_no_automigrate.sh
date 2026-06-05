#!/usr/bin/env bash
# 铁律 7：ops-site 生产路径禁止 GORM AutoMigrate。
# 命中即非 0 退出（被 build.sh / CI 用作前置检查）。
#
# 测试夹具用 SQLite in-memory + AutoMigrate 是合法做法（不属于生产路径），
# 通过 --exclude='*_test.go' 排除。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# 仅扫 ops-site/cmd 与 ops-site/internal；scripts/ docs/ web/ 不入扫描范围。
# 排除 *_test.go：测试夹具的 AutoMigrate 不算违规。
HITS="$(grep -rEn 'AutoMigrate\(' \
  --include='*.go' \
  --exclude='*_test.go' \
  "$ROOT/cmd" "$ROOT/internal" || true)"

if [ -n "$HITS" ]; then
  echo "[check_no_automigrate] FORBIDDEN AutoMigrate call(s):" >&2
  echo "$HITS" >&2
  exit 1
fi

echo "[check_no_automigrate] OK: no AutoMigrate in ops-site/{cmd,internal} (production code)"
