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
#   BASE_URL=http://localhost:3000 TOKEN=... TOKEN_USER_ID=1 \
#     scripts/verify-upstream-sync-contract.sh            # + live HTTP checks
#
# Local route registration/build checks need Go and no running server. Live checks
# are opt-in and require a scoped admin credential for the isolated instance.
set -uo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.." || exit 2
export GOWORK=off
umask 077
scratch=$(mktemp -d) || exit 2
trap 'rm -rf -- "$scratch"' EXIT

pass=0 fail=0 skip=0
red=$'\033[31m'; grn=$'\033[32m'; ylw=$'\033[33m'; rst=$'\033[0m'
[ -t 1 ] || { red=""; grn=""; ylw=""; rst=""; }

ok()   { pass=$((pass+1)); printf '  %sPASS%s %s\n' "$grn" "$rst" "$1"; }
bad()  { fail=$((fail+1)); printf '  %sFAIL%s %s\n' "$red" "$rst" "$1"; }
warn() { skip=$((skip+1)); printf '  %sSKIP%s %s\n' "$ylw" "$rst" "$1"; }

# ---------------------------------------------------------------------------
# 1. MUST-KEEP routes registered by the real Gin router
# ---------------------------------------------------------------------------
echo "== MUST-KEEP routes (Gin route registry) =="
if ! command -v go >/dev/null 2>&1; then
  bad "Go is required for the route registration contract"
elif go test -mod=readonly -count=1 -v ./router -run '^TestUpstreamPrivateRouteContract$' | tee "$scratch/route-test.log" &&
     grep -q '^--- PASS: TestUpstreamPrivateRouteContract ' "$scratch/route-test.log"; then
  ok "Gin route registration contract"
else
  bad "Gin route registration contract failed"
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
  # A directory (not /dev/null) supports multiple main packages.
  mkdir -p "$scratch/root" || exit 2
  if go build -mod=readonly -o "$scratch/root/" ./cmd/...; then
    ok "go build ./cmd/..."
  else
    bad "go build ./cmd/... failed"
  fi
  for svc in ops-site analytics-site cctest-probe token-portal; do
    [ -f "$svc/go.mod" ] || { bad "$svc has no go.mod"; continue; }
    mkdir -p "$scratch/$svc" || exit 2
    if (cd "$svc" && go build -mod=readonly -o "$scratch/$svc/" ./...); then
      ok "go build ./... in $svc"
    else
      bad "go build failed in $svc"
    fi
  done
else
  bad "Go is required for consumer builds"
fi

# ---------------------------------------------------------------------------
# 5. Live HTTP assertions (opt-in, isolated environment only)
# ---------------------------------------------------------------------------
echo
echo "== live HTTP checks =="
if [ -z "${BASE_URL:-}" ]; then
  warn "BASE_URL unset -- live checks not executed"
elif [ -z "${TOKEN:-}" ] || ! [[ "${TOKEN_USER_ID:-}" =~ ^[1-9][0-9]*$ ]]; then
  bad "live checks require TOKEN and TOKEN_USER_ID for an isolated admin account"
elif ! command -v curl >/dev/null || ! command -v python3 >/dev/null; then
  bad "live checks require curl and python3"
else
  check_live() { # path, expected payload kind
    local path="$1" kind="$2" code
    # Do not follow redirects or print response bodies/credentials.
    # Read credential headers from stdin rather than putting them in argv.
    if ! code=$(printf 'Authorization: Bearer %s\nNew-Api-User: %s\n' "$TOKEN" "$TOKEN_USER_ID" |
        curl --disable --silent --show-error --max-time 10 --header @- \
          --output "$scratch/body" --write-out '%{http_code}' "${BASE_URL%/}$path"); then
      bad "GET $path -> transport failure"
      return
    fi
    if [ "$code" != 200 ]; then
      bad "GET $path -> HTTP $code"
      return
    fi
    if python3 - "$scratch/body" "$kind" <<'PY'
import json
import sys
try:
    with open(sys.argv[1], encoding="utf-8") as f:
        body = json.load(f)
    if not isinstance(body, dict) or body.get("success") is not True:
        raise ValueError("API did not report success")
    if sys.argv[2] == "collection":
        data = body.get("data")
        if not (isinstance(data, list) or
                (isinstance(data, dict) and isinstance(data.get("items"), list))):
            raise ValueError("expected a collection")
except (OSError, ValueError):
    sys.exit(1)
PY
    then
      ok "GET $path -> successful JSON"
    else
      bad "GET $path -> invalid API response"
    fi
  }
  for p in /api/sql/templates /api/log/stat /api/pricing /api/status; do
    check_live "$p" envelope
  done
  check_live "/api/token/all?p=1&page_size=1" collection
fi

# ---------------------------------------------------------------------------
echo
printf '%s\n' "----------------------------------------"
printf 'pass=%d fail=%d skip=%d\n' "$pass" "$fail" "$skip"
if [ "$fail" -gt 0 ]; then
  printf '%sCONTRACT VIOLATED%s -- see ledger: docs/superpowers/verification/2026-11-04-upstream-sync-api-contract.md\n' "$red" "$rst"
  exit 1
fi
if [ "$skip" -gt 0 ]; then
  printf '%sLOCAL CONTRACT CHECKS PASSED; live checks not executed%s\n' "$grn" "$rst"
else
  printf '%sCONTRACT CHECKS PASSED%s\n' "$grn" "$rst"
fi
exit 0
