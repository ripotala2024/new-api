#!/bin/bash
# ops-site/scripts/check-no-mainstation-write.sh
# AC-4: 验证不存在直接写主站 PG 的代码路径

set -e

echo "Checking for direct mainstation PG writes in ops-site..."

# 检查 channels 表写操作
if grep -rn "UPDATE channels\|INSERT INTO channels\|DELETE FROM channels" \
    internal/ 2>/dev/null | grep -v "^internal/schemaassert/"; then
    echo "ERROR: Found direct writes to mainstation channels table"
    exit 1
fi

# 检查 tokens 表写操作
if grep -rn "UPDATE tokens\|INSERT INTO tokens\|DELETE FROM tokens" \
    internal/ 2>/dev/null | grep -v "^internal/schemaassert/"; then
    echo "ERROR: Found direct writes to mainstation tokens table"
    exit 1
fi

# 检查其他主站表写操作（users, abilities, redemptions 等）
MAINSTATION_TABLES="users|abilities|redemptions|logs|options|channels|tokens"
if grep -rn "UPDATE \($MAINSTATION_TABLES\)\|INSERT INTO \($MAINSTATION_TABLES\)\|DELETE FROM \($MAINSTATION_TABLES\)" \
    internal/ 2>/dev/null | grep -v "^internal/schemaassert/" | grep -v "^internal/upstream/"; then
    echo "ERROR: Found direct writes to mainstation tables"
    exit 1
fi

echo "✓ No direct mainstation writes found"
exit 0
