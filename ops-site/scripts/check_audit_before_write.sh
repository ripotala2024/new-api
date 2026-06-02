#!/usr/bin/env bash
# 铁律 4：写主站前必先 audit。
# 检查项：internal/upstream/adminclient 中所有 client 公共方法都必须经 writeWithAudit；
# 即不允许在 adminclient 包外的代码直接 import "net/http" 调主站，且 adminclient 包
# 内的 c.putJSON 必须由 writeWithAudit 间接调用。
#
# 启发式实现：
#   1) ops-site 中除 adminclient/sqlexecclient/providerclient 外，禁止 import "net/http" 后做 client.Do
#   2) adminclient/*.go 中 putJSON 调用必须出现在 write_with_audit.go（保证唯一入口）
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# 1) ops-site 业务代码不准裸用 net/http 调主站（铁律 2）
#    白名单：internal/upstream/{adminclient,sqlexecclient,providerclient}
HITS=$(grep -rEn 'http\.Client\{|http\.NewRequest|http\.Post|http\.Get' \
  --include='*.go' \
  "$ROOT/cmd" "$ROOT/internal" || true)

FILTERED=""
while IFS= read -r line; do
  [ -z "$line" ] && continue
  if echo "$line" | grep -qE '/(adminclient|sqlexecclient|providerclient)/'; then
    continue
  fi
  # 跳过 _test.go（测试可起 httptest server）
  if echo "$line" | grep -qE '_test\.go:'; then
    continue
  fi
  FILTERED="${FILTERED}${line}"$'\n'
done <<< "$HITS"

if [ -n "$FILTERED" ]; then
  echo "[check_audit_before_write] FORBIDDEN raw net/http outside upstream/* clients:" >&2
  echo -n "$FILTERED" >&2
  exit 1
fi

# 2) putJSON 调用唯一入口：write_with_audit.go
PUTJSON_CALLERS=$(grep -rln 'c\.putJSON' \
  --include='*.go' \
  "$ROOT/internal/upstream/adminclient" || true)

UNEXPECTED=""
while IFS= read -r f; do
  [ -z "$f" ] && continue
  base="$(basename "$f")"
  if [ "$base" != "write_with_audit.go" ] && [ "$base" != "retry.go" ]; then
    UNEXPECTED="${UNEXPECTED}${f}"$'\n'
  fi
done <<< "$PUTJSON_CALLERS"

if [ -n "$UNEXPECTED" ]; then
  echo "[check_audit_before_write] putJSON called outside write_with_audit.go (must be sole entry):" >&2
  echo -n "$UNEXPECTED" >&2
  exit 1
fi

echo "[check_audit_before_write] OK: writes go through writeWithAudit and net/http stays in upstream/*"
