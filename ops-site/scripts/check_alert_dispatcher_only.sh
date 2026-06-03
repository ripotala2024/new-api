#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

FAIL=0

# 检查 1：internal/alert/ 外不得 import "net/smtp"
result=$(grep -rn '"net/smtp"' --include="*.go" . \
    --exclude-dir=vendor \
    | grep -v "internal/alert/" || true)
if [ -n "$result" ]; then
    echo "ERROR: direct import net/smtp outside internal/alert/:"
    echo "$result"
    FAIL=1
fi

# 检查 2：不得 hardcode oapi.dingtalk.com（除 channel_dingtalk.go）
result=$(grep -rn "oapi\.dingtalk\.com" --include="*.go" . \
    --exclude-dir=vendor \
    | grep -v "internal/alert/channel_dingtalk" || true)
if [ -n "$result" ]; then
    echo "ERROR: hardcoded oapi.dingtalk.com outside channel_dingtalk:"
    echo "$result"
    FAIL=1
fi

# 检查 3：除 channel_webhook.go 外不得有拼接 alert/webhook 的 http.Post
result=$(grep -rn 'http\.Post.*alert\|http\.Post.*webhook' --include="*.go" . \
    --exclude-dir=vendor \
    | grep -v "internal/alert/channel_webhook" || true)
if [ -n "$result" ]; then
    echo "ERROR: raw http.Post to alert/webhook URL outside channel_webhook:"
    echo "$result"
    FAIL=1
fi

if [ $FAIL -ne 0 ]; then
    exit 1
fi
echo "check_alert_dispatcher_only: OK"
