#!/usr/bin/env bash
set -euo pipefail

# 铁律 §11.1: adminclient 写动作调用点前 30 行必须有 audit.Write 或 auditor.Write
echo "[check] scanning for bare adminclient calls without preceding audit.Write..."

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

VIOLATIONS=$(grep -rEn 'adminclient\.(DisableChannel|RestoreChannel|DisableToken)' \
    --include='*.go' \
    "$ROOT/cmd" "$ROOT/internal" \
    | grep -v '_test\.go' \
    | grep -v 'internal/upstream/adminclient/' \
    | while IFS=: read -r file lineno rest; do
        # 取前 30 行检查是否有 audit.Write / auditor.Write
        start=$(( lineno - 30 ))
        [ "$start" -lt 1 ] && start=1
        if ! awk "NR>=$start && NR<$lineno" "$file" | grep -qE 'audit\.Write|auditor\.Write'; then
            echo "$file:$lineno BARE CALL (no audit.Write in preceding 30 lines)"
        fi
    done || true)

if [ -n "$VIOLATIONS" ]; then
    echo "[FAIL] audit-first 强约束 §11.1 违反:"
    echo "$VIOLATIONS"
    exit 1
fi
echo "[OK] No bare adminclient calls found."
