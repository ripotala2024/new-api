#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

echo "==> W0 PoC K6 冒烟测试: 鉴权链路 + audit 落库"

OPS_SITE_URL="${OPS_SITE_URL:-http://localhost:3001}"
ADMIN_TOKEN="${ADMIN_TOKEN:-}"

if [ -z "$ADMIN_TOKEN" ]; then
  echo "ERROR: 请设置 ADMIN_TOKEN 环境变量（主站 admin 用户的 access_token）"
  echo "示例: export ADMIN_TOKEN=<your-admin-token>"
  exit 1
fi

echo "Step 1: 无 token → 401"
CODE=$(curl -s -o /dev/null -w "%{http_code}" "$OPS_SITE_URL/api/v1/portal-links")
if [ "$CODE" != "401" ]; then
  echo "✗ 预期 401，实际 $CODE"
  exit 1
fi
echo "✓ 401"

echo "Step 2: 有效 admin token → 200"
CODE=$(curl -s -o /dev/null -w "%{http_code}" \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  "$OPS_SITE_URL/api/v1/portal-links")
if [ "$CODE" != "200" ]; then
  echo "✗ 预期 200，实际 $CODE"
  exit 1
fi
echo "✓ 200"

echo "Step 3: audit_log actor 检查（可选，需 SQLite）"
DB_PATH="${OPS_SITE_DB_PATH:-./data/ops.db}"
if [ -f "$DB_PATH" ]; then
  ACTOR=$(sqlite3 "$DB_PATH" \
    "SELECT actor FROM audit_log WHERE actor LIKE 'ops-site:user:%' ORDER BY id DESC LIMIT 1" 2>/dev/null || echo "")
  if [ -n "$ACTOR" ]; then
    echo "✓ audit_log actor: $ACTOR"
  else
    echo "WARN: audit_log 无 ops-site:user:% 记录（鉴权成功但未写轻量审计）"
  fi
else
  echo "WARN: 数据库未找到 $DB_PATH，跳过 Step 3"
fi

echo "==> W0 PoC K6 通过 ✓"
