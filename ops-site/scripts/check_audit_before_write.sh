#!/usr/bin/env bash
# 铁律 4：写主站前必先 audit。
#
# 核心保护：
#   adminclient.writeWithAudit 是唯一允许"写主站"的入口。
#   adminclient.c.putJSON 是 writeWithAudit/retry 内部细节，外部不得直调。
#
# 实现策略（结构化白名单 + putJSON 入口检查）：
#   1) 列出所有合法使用 net/http 的目录，其它代码命中即违规。
#      grep 无法判断 "target 是不是主站"，所以用结构化白名单。
#   2) c.putJSON 调用必须只出现在 adminclient/write_with_audit.go (或 retry.go)。
#
# 白名单分类（每条都要写明意图，新增 net/http 用法时必须先评审进白名单）：
#   - upstream/adminclient        → 主站写（带 audit，铁律 4 的唯一合法入口）
#   - upstream/sqlexecclient      → 主站 sqlexec（独立通道）
#   - upstream/providerclient     → 主站 provider 操作
#   - upstream/modeltestclient    → 上游 LLM（OpenAI/Claude/Gemini，非主站）
#   - alert/channel_*.go          → 外部告警通道（DingTalk/Email SMTP/Webhook，非主站）
#   - cron/probe/prober.go        → 渠道上游探活（非主站）
#   - server/middleware/auth.go   → 验 token 只读拉主站 self（读不写，不需 audit）
#   - alert/bootstrap.go          → alert 子系统初始化（http.Client 工厂，转给 channel_* 使用）
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# ------------------------------------------------------------------------
# 1) 白名单：必须用 net/http 的合法路径
#    用 path-prefix 匹配，避免 grep 字符串拼凑出错
# ------------------------------------------------------------------------
ALLOWED_PREFIXES=(
  "internal/upstream/adminclient/"
  "internal/upstream/sqlexecclient/"
  "internal/upstream/providerclient/"
  "internal/upstream/modeltestclient/"
  "internal/alert/"
  "internal/cron/probe/"
  "internal/server/middleware/auth.go"
)

is_allowed() {
  local path="$1"
  for p in "${ALLOWED_PREFIXES[@]}"; do
    case "$path" in
      *"$p"*) return 0 ;;
    esac
  done
  return 1
}

HITS=$(grep -rEn 'http\.Client\{|http\.NewRequest|http\.Post|http\.Get' \
  --include='*.go' \
  --exclude='*_test.go' \
  "$ROOT/cmd" "$ROOT/internal" || true)

VIOLATIONS=""
while IFS= read -r line; do
  [ -z "$line" ] && continue
  file="${line%%:*}"
  if is_allowed "$file"; then
    continue
  fi
  VIOLATIONS="${VIOLATIONS}${line}"$'\n'
done <<< "$HITS"

if [ -n "$VIOLATIONS" ]; then
  {
    echo "[check_audit_before_write] FORBIDDEN raw net/http outside whitelisted paths:"
    echo -n "$VIOLATIONS"
    echo
    echo "Whitelisted paths (新加 net/http 用法须先扩这里 + 写明意图)："
    printf '  - %s\n' "${ALLOWED_PREFIXES[@]}"
  } >&2
  exit 1
fi

# ------------------------------------------------------------------------
# 2) putJSON 调用唯一入口：write_with_audit.go 或 retry.go
# ------------------------------------------------------------------------
PUTJSON_CALLERS=$(grep -rln 'c\.putJSON' \
  --include='*.go' \
  --exclude='*_test.go' \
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

echo "[check_audit_before_write] OK: writes go through writeWithAudit; net/http stays in whitelisted paths"
