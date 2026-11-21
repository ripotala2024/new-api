#!/usr/bin/env bash
set -Eeuo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if REPO_ROOT="$(git -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null)"; then
  :
else
  REPO_ROOT="$(cd "$SCRIPT_DIR/../../../.." && pwd)"
fi
MINIAPP_DIR="$REPO_ROOT/ops-site/dingtalk-miniapp"

COMMAND="${1:-check}"
if [[ $# -gt 0 ]]; then
  shift
fi

PREVIEW_PAGE="${DINGTALK_PREVIEW_PAGE:-}"
PREVIEW_QUERY="${DINGTALK_PREVIEW_QUERY:-}"
ALLOW_DIRTY=0
SKIP_LINT=0
YES=0
DEBUG=0

usage() {
  cat <<'EOF'
Usage:
  bash publish.sh check [--allow-dirty]
  bash publish.sh lint [--allow-dirty]
  bash publish.sh preview [options]
  bash publish.sh publish --yes [options]

Options:
  --page <path>       Preview starting page
  --query <query>     Preview launch query
  --debug             Generate a remote-debug preview package
  --skip-lint         Skip npm run lint for preview or publish
  --allow-dirty       Allow uncommitted miniapp source changes
  --yes               Required for the external upload action

Configuration:
  ops-site/dingtalk-miniapp/.env
  DINGTALK_API_BASE_URL
  DINGTALK_CORP_ID
  DINGTALK_MINI_APP_ID
  DINGTALK_API_TOKEN
EOF
}

die() {
  printf 'publish error: %s\n' "$1" >&2
  exit 1
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "missing command: $1"
}

parse_options() {
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --page)
        [[ $# -ge 2 ]] || die "--page requires a value"
        PREVIEW_PAGE="$2"
        shift 2
        ;;
      --query)
        [[ $# -ge 2 ]] || die "--query requires a value"
        PREVIEW_QUERY="$2"
        shift 2
        ;;
      --debug)
        DEBUG=1
        shift
        ;;
      --skip-lint)
        SKIP_LINT=1
        shift
        ;;
      --allow-dirty)
        ALLOW_DIRTY=1
        shift
        ;;
      --yes)
        YES=1
        shift
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        die "unknown option: $1"
        ;;
    esac
  done
}

check_runtime_config() {
  local mode="$1"
  node - "$MINIAPP_DIR/.env" "$mode" <<'NODE'
const fs = require('fs');

const envFile = process.argv[2];
const mode = process.argv[3];
const values = {};

if (fs.existsSync(envFile)) {
  for (const rawLine of fs.readFileSync(envFile, 'utf8').split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    const match = line.match(/^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$/);
    if (!match) continue;
    let value = match[2].trim();
    if (
      (value.startsWith('"') && value.endsWith('"')) ||
      (value.startsWith("'") && value.endsWith("'"))
    ) {
      value = value.slice(1, -1);
    }
    values[match[1]] = value;
  }
}

Object.assign(values, process.env);

if (!values.DINGTALK_API_BASE_URL || !values.DINGTALK_API_BASE_URL.startsWith('https://')) {
  throw new Error('DINGTALK_API_BASE_URL must be an HTTPS URL');
}
if (!values.DINGTALK_CORP_ID) {
  throw new Error('DINGTALK_CORP_ID is required');
}
if ((mode === 'preview' || mode === 'publish') &&
    (!values.DINGTALK_MINI_APP_ID || !values.DINGTALK_API_TOKEN)) {
  throw new Error('DINGTALK_MINI_APP_ID and DINGTALK_API_TOKEN are required');
}
NODE
}

run_check() {
  need_cmd git
  need_cmd node
  need_cmd npm
  need_cmd ding

  [[ -d "$MINIAPP_DIR" ]] || die "miniapp directory not found: $MINIAPP_DIR"
  for file in app.js app.js.template app.json mini.project.json package.json .env.example scripts/run-ding.js; do
    [[ -f "$MINIAPP_DIR/$file" ]] || die "required file missing: $MINIAPP_DIR/$file"
  done

  node - "$MINIAPP_DIR/app.json" "$MINIAPP_DIR/mini.project.json" "$MINIAPP_DIR/package.json" <<'NODE'
const fs = require('fs');
for (const file of process.argv.slice(2)) {
  JSON.parse(fs.readFileSync(file, 'utf8'));
}
NODE

  node -e 'const [major,minor]=process.versions.node.split(".").map(Number);process.exit(major>12||(major===12&&minor>=15)?0:1)' ||
    die "Node.js 12.15 or newer is required"

  if git -C "$REPO_ROOT" ls-files --error-unmatch ops-site/dingtalk-miniapp/ding.config.json >/dev/null 2>&1; then
    die "ding.config.json must never be tracked; use .env"
  fi
  if git -C "$REPO_ROOT" ls-files --error-unmatch ops-site/dingtalk-miniapp/.env >/dev/null 2>&1; then
    die ".env must never be tracked"
  fi

  if [[ "$ALLOW_DIRTY" -ne 1 ]]; then
    local dirty
    dirty="$(git -C "$REPO_ROOT" status --porcelain -- ops-site/dingtalk-miniapp)"
    [[ -z "$dirty" ]] || die "miniapp source has uncommitted changes; commit them or pass --allow-dirty"
  fi

  printf '%s\n' 'DingTalk miniapp preflight passed'
}

run_lint() {
  (cd "$MINIAPP_DIR" && npm run lint)
}

run_preview() {
  check_runtime_config preview
  [[ "$SKIP_LINT" -eq 1 ]] || run_lint

  local args=()
  [[ -n "$PREVIEW_PAGE" ]] && args+=(--page "$PREVIEW_PAGE")
  [[ -n "$PREVIEW_QUERY" ]] && args+=(--query "$PREVIEW_QUERY")
  [[ "$DEBUG" -eq 1 ]] && args+=(--debug)
  (cd "$MINIAPP_DIR" && npm run preview -- "${args[@]}")
}

run_publish() {
  [[ "$YES" -eq 1 ]] || die "publish performs an external upload; re-run with --yes after reviewing the preflight"
  check_runtime_config publish
  [[ "$SKIP_LINT" -eq 1 ]] || run_lint
  (cd "$MINIAPP_DIR" && npm run upload)
}

parse_options "$@"

case "$COMMAND" in
  check)
    run_check
    ;;
  lint)
    run_check
    run_lint
    ;;
  preview)
    run_check
    run_preview
    ;;
  publish|upload)
    run_check
    run_publish
    ;;
  help)
    usage
    ;;
  *)
    usage >&2
    die "unknown command: $COMMAND"
    ;;
esac
