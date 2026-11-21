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

MINI_APP_ID="${DINGTALK_MINI_APP_ID:-}"
API_TOKEN="${DINGTALK_API_TOKEN:-}"
PREVIEW_PAGE="${DINGTALK_PREVIEW_PAGE:-}"
PREVIEW_QUERY="${DINGTALK_PREVIEW_QUERY:-}"
ALLOW_DIRTY=0
SKIP_LINT=0
YES=0
DEBUG=0
CLI_CONFIG_BACKUP=""
CLI_CONFIG_ACTIVE=0

cleanup_cli_config() {
  [[ "$CLI_CONFIG_ACTIVE" -eq 1 ]] || return 0
  if [[ -n "$CLI_CONFIG_BACKUP" ]]; then
    mv -f "$CLI_CONFIG_BACKUP" "$MINIAPP_DIR/ding.config.json" 2>/dev/null || true
  else
    rm -f "$MINIAPP_DIR/ding.config.json"
  fi
  CLI_CONFIG_ACTIVE=0
}
trap cleanup_cli_config EXIT

usage() {
  cat <<'EOF'
Usage:
  bash publish.sh check [--allow-dirty]
  bash publish.sh lint [--allow-dirty]
  bash publish.sh preview [options]
  bash publish.sh publish --yes [options]

Options:
  --mini-app-id <id>  Override the local DingTalk miniAppId
  --token <token>     Override the local DingTalk API token
  --page <path>       Preview starting page
  --query <query>     Preview launch query
  --debug             Generate a remote-debug preview package
  --skip-lint         Skip npm run lint for preview or publish
  --allow-dirty       Allow uncommitted miniapp source changes
  --yes               Required for the external upload action

Credentials can also come from:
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
      --mini-app-id)
        [[ $# -ge 2 ]] || die "--mini-app-id requires a value"
        MINI_APP_ID="$2"
        shift 2
        ;;
      --token)
        [[ $# -ge 2 ]] || die "--token requires a value"
        API_TOKEN="$2"
        shift 2
        ;;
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

check_credentials() {
  if [[ -n "$MINI_APP_ID" || -n "$API_TOKEN" ]]; then
    [[ -n "$MINI_APP_ID" && -n "$API_TOKEN" ]] ||
      die "DINGTALK_MINI_APP_ID and DINGTALK_API_TOKEN must be provided together"
    return 0
  fi

  if [[ -f "$MINIAPP_DIR/ding.config.json" ]] && (
    cd "$MINIAPP_DIR"
    node -e 'const fs=require("fs");try{const c=JSON.parse(fs.readFileSync("ding.config.json","utf8"));process.exit(c.miniAppId&&c.token?0:1)}catch(e){process.exit(1)}'
  ); then
    return 0
  fi

  die "DingTalk credentials are missing. Configure ding.config.json or pass --mini-app-id and --token."
}

run_check() {
  need_cmd git
  need_cmd node
  need_cmd npm
  need_cmd ding

  [[ -d "$MINIAPP_DIR" ]] || die "miniapp directory not found: $MINIAPP_DIR"
  for file in app.js app.json mini.project.json package.json; do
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

  node - "$MINIAPP_DIR/app.js" <<'NODE'
const fs = require('fs');
const source = fs.readFileSync(process.argv[2], 'utf8');
if (!source.includes('apiBaseUrl') || !source.includes('https://')) {
  throw new Error('app.js must use an HTTPS apiBaseUrl');
}
if (source.includes('ops.example.com')) {
  throw new Error('app.js still contains the placeholder ops.example.com');
}
if (source.includes("corpId: ''") || source.includes('corpId: ""')) {
  throw new Error('app.js must configure corpId');
}
NODE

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

prepare_cli_config() {
  [[ -n "$MINI_APP_ID" && -n "$API_TOKEN" ]] || return 0

  local config="$MINIAPP_DIR/ding.config.json"
  if [[ -f "$config" ]]; then
    CLI_CONFIG_BACKUP="$(mktemp)"
    cp "$config" "$CLI_CONFIG_BACKUP"
  fi

  node - "$config" "$MINI_APP_ID" "$API_TOKEN" <<'NODE'
const fs = require('fs');
const [file, miniAppId, token] = process.argv.slice(2);
let config = {};
if (fs.existsSync(file)) {
  config = JSON.parse(fs.readFileSync(file, 'utf8'));
}
config.type = config.type || 'mp';
config.miniAppId = miniAppId;
config.token = token;
fs.writeFileSync(file, JSON.stringify(config, null, 2) + '\n', { mode: 0o600 });
NODE
  chmod 600 "$config"
  CLI_CONFIG_ACTIVE=1
}

run_ding() {
  local action="$1"
  shift
  local args=("$action")

  if [[ "$action" == "preview" ]]; then
    [[ -n "$PREVIEW_PAGE" ]] && args+=(--page "$PREVIEW_PAGE")
    [[ -n "$PREVIEW_QUERY" ]] && args+=(--query "$PREVIEW_QUERY")
    [[ "$DEBUG" -eq 1 ]] && args+=(--debug)
  fi

  prepare_cli_config
  local status=0
  if (cd "$MINIAPP_DIR" && ding "${args[@]}"); then
    status=0
  else
    status=$?
  fi
  cleanup_cli_config
  return "$status"
}

run_preview() {
  check_credentials
  [[ "$SKIP_LINT" -eq 1 ]] || run_lint
  run_ding preview
}

run_publish() {
  [[ "$YES" -eq 1 ]] || die "publish performs an external upload; re-run with --yes after reviewing the preflight"
  check_credentials
  [[ "$SKIP_LINT" -eq 1 ]] || run_lint
  run_ding upload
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
