#!/usr/bin/env bash
set -euo pipefail

# 铁律 3：禁止在 cron 包外使用 time.NewTicker / time.Tick
# 所有周期任务必须通过 cron.RegisterJob 注册
echo "[check] scanning for forbidden time.NewTicker / time.Tick usage..."

RESULT=$(grep -rEn 'time\.NewTicker|time\.Tick\(' \
    --include='*.go' \
    cmd \
    internal \
    | grep -v '_test\.go' \
    | grep -v 'internal/cron/' \
    || true)

if [ -n "$RESULT" ]; then
    echo "[FAIL] Found forbidden ticker usage:"
    echo "$RESULT"
    exit 1
fi

echo "[OK] No forbidden ticker usage found."
