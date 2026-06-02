#!/usr/bin/env bash
# W0 PoC 冒烟脚本 — 验证 SqlExec 客户端 + schemaassert 集成
# 前置条件：
#   1. ops-site 服务已启动（默认 http://localhost:3001）
#   2. main station 已启动并配置 OPS_SITE_MAIN_STATION_URL
#   3. 已设置 OPS_SITE_ADMIN_TOKEN_BOOTSTRAP 或通过 Auth0 获取 token

set -euo pipefail

OPSSITE_URL="${OPSSITE_URL:-http://localhost:3001}"
ADMIN_TOKEN="${ADMIN_TOKEN:-}"

if [[ -z "$ADMIN_TOKEN" ]]; then
  echo "❌ 需要 ADMIN_TOKEN 环境变量（从 .env 或 bootstrap token）"
  exit 1
fi

echo "🚀 W0 PoC 冒烟测试开始"
echo "   目标: $OPSSITE_URL"
echo ""

# Test 1: bootstrap-sql-templates 验证
echo "📋 Test 1: bootstrap-sql-templates 输出验证"
./bin/ops-site bootstrap-sql-templates > /tmp/sqlexec-templates.json
TEMPLATE_COUNT=$(jq '. | length' /tmp/sqlexec-templates.json)
if [[ "$TEMPLATE_COUNT" -ne 6 ]]; then
  echo "❌ 期望 6 个模板，实际 $TEMPLATE_COUNT"
  exit 1
fi
echo "✅ 6 个 SQL 模板已加载"
echo ""

# Test 2: 调用 GET /api/sql-templates（需认证）
echo "🔍 Test 2: GET /api/sql-templates（认证路由）"
HTTP_CODE=$(curl -s -o /tmp/templates-resp.json -w "%{http_code}" \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  "$OPSSITE_URL/api/sql-templates")

if [[ "$HTTP_CODE" != "200" ]]; then
  echo "❌ HTTP $HTTP_CODE，期望 200"
  cat /tmp/templates-resp.json
  exit 1
fi

API_COUNT=$(jq '.data | length' /tmp/templates-resp.json)
if [[ "$API_COUNT" -ne 6 ]]; then
  echo "❌ API 返回 $API_COUNT 个模板，期望 6"
  exit 1
fi
echo "✅ API 返回 6 个模板"
echo ""

# Test 3: 调用 POST /api/sql-exec 执行 list_channels（只读安全）
echo "🔧 Test 3: POST /api/sql-exec（list_channels 模板）"
EXEC_PAYLOAD=$(jq -n '{
  "template_id": "list_channels",
  "params": {"limit": "5"}
}')

HTTP_CODE=$(curl -s -o /tmp/exec-resp.json -w "%{http_code}" \
  -X POST \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d "$EXEC_PAYLOAD" \
  "$OPSSITE_URL/api/sql-exec")

if [[ "$HTTP_CODE" != "200" ]]; then
  echo "❌ HTTP $HTTP_CODE，期望 200"
  cat /tmp/exec-resp.json
  exit 1
fi

ROWS_COUNT=$(jq '.data.rows | length' /tmp/exec-resp.json)
echo "✅ SQL 执行成功，返回 $ROWS_COUNT 行"
echo ""

# Test 4: schemaassert 集成验证（通过 GET /healthz/schema-assert）
echo "🔒 Test 4: GET /healthz/schema-assert（schemaassert 集成）"
HTTP_CODE=$(curl -s -o /tmp/schema-resp.json -w "%{http_code}" \
  "$OPSSITE_URL/healthz/schema-assert")

if [[ "$HTTP_CODE" != "200" ]]; then
  echo "❌ HTTP $HTTP_CODE，期望 200"
  cat /tmp/schema-resp.json
  exit 1
fi

ASSERT_STATUS=$(jq -r '.status' /tmp/schema-resp.json)
if [[ "$ASSERT_STATUS" != "ok" ]]; then
  echo "❌ schemaassert 状态 $ASSERT_STATUS，期望 ok"
  exit 1
fi
echo "✅ schemaassert 集成正常"
echo ""

echo "🎉 W0 PoC 冒烟测试全部通过"
echo ""
echo "📊 覆盖范围："
echo "  - sqlexecclient.Client 实例化 + 6 模板加载"
echo "  - GET /api/sql-templates 路由 + 认证"
echo "  - POST /api/sql-exec 执行只读 SQL"
echo "  - schemaassert.SqlExecutor 接口适配"
echo "  - NFR-1: 并发限制 + 超时（需压测验证）"
