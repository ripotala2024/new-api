#!/usr/bin/env bash
# Verify the subservice API contract survives the upstream merge.
#
# Why this exists: 6 subservices consume main-site custom APIs over REST and
# cmd/trace-uploader imports main-site Go symbols. Most do not exist upstream.
# If a merge conflict is resolved toward upstream, those entry points vanish
# while the main site's own tests stay green -- the subservices only break at
# runtime. This script is the gate that catches that.
#
# Ledger: docs/superpowers/verification/2026-11-04-upstream-sync-api-contract.md
#
# Usage:
#   scripts/verify-upstream-sync-contract.sh              # static checks only
#   BASE_URL=http://localhost:3000 TOKEN=sk-xxx \
#     scripts/verify-upstream-sync-contract.sh            # + live HTTP checks
#
# Static checks need no server and are the merge gate. Live checks are opt-in
# and additionally require an admin token.
set -uo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.." || exit 2
REPO_ROOT=$(pwd)
RESOLVER=".superpowers/sdd/2026-11-04-upstream-sync-classic-removal/resolve_routes.py"

pass=0 fail=0 skip=0
red=$'\033[31m'; grn=$'\033[32m'; ylw=$'\033[33m'; rst=$'\033[0m'
[ -t 1 ] || { red=""; grn=""; ylw=""; rst=""; }

ok()   { pass=$((pass+1)); printf '  %sPASS%s %s\n' "$grn" "$rst" "$1"; }
bad()  { fail=$((fail+1)); printf '  %sFAIL%s %s\n' "$red" "$rst" "$1"; }
warn() { skip=$((skip+1)); printf '  %sSKIP%s %s\n' "$ylw" "$rst" "$1"; }

# ---------------------------------------------------------------------------
# 1. MUST-KEEP routes still registered in the router tree
# ---------------------------------------------------------------------------
# Resolved statically: routes live across 9 files in router/ and use three
# registration forms (direct, grouped, table-driven via .Handle). A plain grep
# misses the latter two entirely.
# Asserted as METHOD+path pairs, not bare paths: a path can survive while the
# verb a subservice actually calls is dropped (e.g. /api/token/all keeps its
# PUT but loses its GET), and a path-only assertion would not notice.
MUST_KEEP_ROUTES=(
  "POST /api/sql/exec"
  "POST /api/sql/query"
  "GET /api/sql/templates"
  "POST /api/sql/templates"
  "GET /api/sql/templates/:name"
  "PUT /api/sql/templates/:name"
  "DELETE /api/sql/templates/:name"
  "PATCH /api/sql/templates/:name/toggle"
  "POST /api/log/batch"
  "GET /api/token/all"
  "GET /api/token/all/search"
  "GET /api/user/:id/groups"
  # ops-site DeleteLogs consumes this; see FINDING-2 in the ledger.
  "DELETE /api/log/"
)

echo "== MUST-KEEP routes (static route-tree resolution) =="
if [ ! -f "$RESOLVER" ]; then
  warn "resolver missing ($RESOLVER) -- cannot verify routes statically"
else
  resolved=$(python3 - "$REPO_ROOT" <<'PY' 2>/dev/null
import importlib.util as iu, glob, sys, os
root = sys.argv[1]
spec = iu.spec_from_file_location("rr", os.path.join(
    root, ".superpowers/sdd/2026-11-04-upstream-sync-classic-removal/resolve_routes.py"))
m = iu.module_from_spec(spec); spec.loader.exec_module(m)
routes = set()
for f in sorted(glob.glob(os.path.join(root, "router", "*.go"))):
    if f.endswith("_test.go"):
        continue
    with open(f, encoding="utf-8") as fh:
        routes |= m.parse(fh.read(), seed={"apiRouter": "/api", "router": ""})
for p, meth in sorted(routes):
    print(f"{meth} {p}")
PY
)
  if [ -z "$resolved" ]; then
    bad "route resolution produced no output (resolver or router/ broken)"
  else
    for r in "${MUST_KEEP_ROUTES[@]}"; do
      if grep -qxF "$r" <<<"$resolved"; then
        ok "route $r"
      else
        bad "route $r MISSING from router tree"
      fi
    done
  fi
fi

# ---------------------------------------------------------------------------
# 2. FINDING-1: /api/token/all must stay a literal segment
# ---------------------------------------------------------------------------
# Upstream has no literal /api/token/all but does have /api/token/:id. Gin
# prefers literal segments, so our route wins *while it exists*. If it is
# dropped, requests fall through to /api/token/:id and "all" gets parsed as an
# ID -- no 404, just wrong data. Health checks would pass.
echo
echo "== FINDING-1: /api/token/all not shadowed by /api/token/:id =="
if grep -qE 'tokenAdminRoute\.GET\("/all"' router/api-router.go 2>/dev/null; then
  ok "/api/token/all registered as a literal segment"
else
  bad "/api/token/all literal registration gone -- would be captured by /api/token/:id"
fi

# ---------------------------------------------------------------------------
# 3. MUST-KEEP Go symbols that cmd/trace-uploader imports
# ---------------------------------------------------------------------------
echo
echo "== MUST-KEEP Go symbols in common/ =="
MUST_KEEP_SYMBOLS=(
  "TraceRecord"
  "TraceDayObjectPrefix"
  "TraceSessionObjectKey"
  "TraceTokenObjectPrefix"
)
for s in "${MUST_KEEP_SYMBOLS[@]}"; do
  if grep -rqE "func ${s}\(|type ${s} |${s} +=" common/*.go 2>/dev/null; then
    ok "symbol common.$s"
  else
    bad "symbol common.$s MISSING (cmd/trace-uploader will not build)"
  fi
done

# ---------------------------------------------------------------------------
# 4. The consumers actually build
# ---------------------------------------------------------------------------
echo
echo "== consumer builds =="
if command -v go >/dev/null 2>&1; then
  # -o /dev/null: a bare `go build ./cmd/...` drops binaries in the repo root.
  # -mod=mod would rewrite go.mod/go.sum as a side effect, which can block a
  # subsequent `git merge`; -mod=readonly keeps the build read-only.
  if go build -mod=readonly -o /dev/null ./cmd/... 2>/tmp/vusc_go.err; then
    ok "go build ./cmd/... (trace-uploader symbol contract holds)"
  else
    bad "go build ./cmd/... failed:"; sed 's/^/      /' /tmp/vusc_go.err | head -15
  fi
  for svc in ops-site cctest-probe token-portal; do
    [ -f "$svc/go.mod" ] || { warn "$svc has no go.mod"; continue; }
    if (cd "$svc" && go build -mod=readonly -o /dev/null ./... 2>/tmp/vusc_$svc.err); then
      ok "go build ./... in $svc"
    else
      bad "go build failed in $svc:"; sed 's/^/      /' "/tmp/vusc_$svc.err" | head -10
    fi
  done
else
  warn "go not on PATH -- skipping build checks"
fi

# ---------------------------------------------------------------------------
# 5. Live HTTP assertions (opt-in)
# ---------------------------------------------------------------------------
echo
echo "== live HTTP checks =="
if [ -z "${BASE_URL:-}" ]; then
  warn "BASE_URL unset -- skipping (static checks above are the merge gate)"
else
  # 脚本跑在 set -u 下，空数组的 "${hdr[@]}" 会直接报 unbound variable，
  # 于是鉴权头一个都发不出去、所有受保护端点都返回 401。先给个无害占位元素。
  hdr=(-sS)
  [ -n "${TOKEN:-}" ] && hdr+=(-H "Authorization: Bearer ${TOKEN}")
  check_live() { # path, description
    code=$(curl -s -o /tmp/vusc_body -w '%{http_code}' -m 10 \
             "${hdr[@]}" "${BASE_URL}$1" 2>/dev/null)
    case "$code" in
      404) bad "GET $1 -> 404 (route gone)" ;;
      000) bad "GET $1 -> unreachable" ;;
      *)   ok  "GET $1 -> $code" ;;
    esac
  }
  for p in /api/sql/templates /api/log/stat /api/pricing /api/status; do
    check_live "$p"
  done
  # FINDING-1 is a structural check, not a status-code check: /api/token/all
  # returns 200 either way. Assert the payload is a list, not a single token.
  #
  # 该端点走 AdminAuth，没有 TOKEN 时必然 401 —— 此时拿不到 payload，判不了结构，
  # 只能跳过。把 401 当成「被 /api/token/:id 遮蔽」是错的结论：真被遮蔽时
  # 响应是单个令牌对象而非鉴权错误。静态段的字面量注册检查已独立覆盖 FINDING-1。
  code=$(curl -s -o /tmp/vusc_tok -w '%{http_code}' -m 10 \
           "${hdr[@]}" "${BASE_URL}/api/token/all?p=1&page_size=1" 2>/dev/null)
  if [ "$code" = "404" ] || [ "$code" = "000" ]; then
    bad "GET /api/token/all -> $code"
  elif [ "$code" = "401" ] || [ "$code" = "403" ]; then
    warn "GET /api/token/all -> $code (admin auth required; set TOKEN to assert the payload shape)"
  elif grep -qE '"data"[[:space:]]*:[[:space:]]*(\[|\{[[:space:]]*"items")' /tmp/vusc_tok 2>/dev/null; then
    ok "GET /api/token/all -> $code, payload is a collection"
  else
    bad "GET /api/token/all -> $code but payload is not a collection (likely captured by /api/token/:id)"
  fi
fi

# ---------------------------------------------------------------------------
echo
printf '%s\n' "----------------------------------------"
printf 'pass=%d fail=%d skip=%d\n' "$pass" "$fail" "$skip"
if [ "$fail" -gt 0 ]; then
  printf '%sCONTRACT VIOLATED%s -- see ledger: docs/superpowers/verification/2026-11-04-upstream-sync-api-contract.md\n' "$red" "$rst"
  exit 1
fi
printf '%sCONTRACT HOLDS%s\n' "$grn" "$rst"
exit 0
