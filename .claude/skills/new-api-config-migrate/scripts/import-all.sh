#!/usr/bin/env bash
# Import an ALL-sections bundle produced by export-all.sh.
#
# Reads manifest.json, then drives each section's own importer in order. Every
# section keeps its original semantics (pricing = white-list upsert; channels =
# whole-table overwrite) and its own auto-backup / rollback. This script only
# sequences them — it does not reimplement any import logic.
#
# Accepts either a bundle directory or a manifest.json path.
# Compatible with bash 3.2 (macOS default).

set -eu

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DETECT="$SCRIPT_DIR/detect-container.sh"
# shellcheck source=_lib.sh
. "$SCRIPT_DIR/_lib.sh"

container=""
db="new-api"
user="postgres"
user_explicit=0
assume_yes=0
input=""

usage() {
  cat <<EOF >&2
Usage: $0 <bundle-dir|manifest.json> [--container <name>] [--db <db>] [--user <user>] [--yes]

Imports every section listed in the bundle's manifest.json, each via its own
importer and original semantics. Without --yes, each importer prompts in turn.

  --container   docker container running postgres; auto-detected if omitted
  --db          target database (default: new-api)
  --user        postgres user (default: auto-detect from container POSTGRES_USER)
  --yes         skip every section's confirmation (DANGEROUS: channels does a
                whole-table overwrite). Auto-backups are still written per section.
EOF
  exit 2
}

while [ $# -gt 0 ]; do
  case "$1" in
    --container) container="$2"; shift 2 ;;
    --db)        db="$2"; shift 2 ;;
    --user)      user="$2"; user_explicit=1; shift 2 ;;
    --yes)       assume_yes=1; shift ;;
    -h|--help)   usage ;;
    -*)          echo "unknown flag: $1" >&2; usage ;;
    *)           [ -z "$input" ] && input="$1" || { echo "unexpected: $1" >&2; usage; }; shift ;;
  esac
done

[ -n "$input" ] || { echo "missing <bundle-dir|manifest.json>" >&2; usage; }
require_cmd jq
require_cmd docker

# Resolve manifest + bundle dir from the input. Input may be:
#   - a tar.gz/tgz archive produced by export-all.sh  (extracted to a temp dir)
#   - a bundle directory containing manifest.json
#   - a manifest.json path directly
extract_dir=""
cleanup() { [ -n "$extract_dir" ] && rm -rf "$extract_dir"; }
trap cleanup EXIT

case "$input" in
  *.tar.gz|*.tgz)
    [ -f "$input" ] || die "archive not found: $input"
    extract_dir=$(mktemp -d)
    log "extracting $(basename "$input") ..."
    tar -xzf "$input" -C "$extract_dir" || die "failed to extract: $input"
    # Archive contains a single bundle-<ts>/ dir holding manifest.json.
    manifest=$(find "$extract_dir" -name manifest.json -type f | head -1)
    [ -n "$manifest" ] || die "no manifest.json found inside archive: $input"
    ;;
  *)
    if [ -d "$input" ]; then
      manifest="$input/manifest.json"
    elif [ -f "$input" ]; then
      manifest="$input"
    else
      die "not found: $input"
    fi
    ;;
esac
[ -f "$manifest" ] || die "manifest not found: $manifest (run export-all.sh first?)"
bundle_dir=$(cd "$(dirname "$manifest")" && pwd)

jq -e '.format == "new-api-config-bundle" and (.sections|type=="array")' "$manifest" >/dev/null \
  || die "not a valid config bundle manifest: $manifest"

[ -z "$container" ] && container=$(bash "$DETECT")

if [ "$user_explicit" -eq 0 ]; then
  detected=$(detect_pg_user "$container")
  if [ -n "$detected" ] && [ "$detected" != "$user" ]; then
    log "using postgres user: $detected (auto-detected from container POSTGRES_USER)"
    user="$detected"
  fi
fi

preflight "$container" "$db" "$user"

n_sections=$(jq '.sections|length' "$manifest")
[ "$n_sections" -gt 0 ] || { echo "manifest lists no sections; nothing to do" >&2; exit 0; }

# Overview before touching anything.
{
  echo ""
  echo "Bundle import plan against container=$container db=$db:"
  printf '  bundle   : %s\n' "$bundle_dir"
  jq -r '.sections[] | "  - \(.name)  [\(.import_mode)]  file=\(.file)  counts=\(.counts|tojson)"' "$manifest"
  echo ""
  echo "  Each section runs its own importer with its own auto-backup."
  echo "  NOTE: channels uses WHOLE-TABLE OVERWRITE (deletes rows absent from source)."
} >&2

if [ "$assume_yes" -ne 1 ]; then
  printf 'proceed importing all sections? [y/N]: ' >&2
  if try_read_tty ans; then
    case "$ans" in y|Y|yes|YES) ;; *) echo "aborted." >&2; exit 1 ;; esac
  else
    echo "" >&2
    echo "non-interactive shell detected (cannot read /dev/tty)." >&2
    echo "re-run with --yes to apply, or run from a real terminal." >&2
    exit 1
  fi
fi

# Common flags forwarded to each importer.
yes_flag=""
[ "$assume_yes" -eq 1 ] && yes_flag="--yes"

# Iterate sections. Read the manifest into a TSV first so the loop body's stdin
# is free (importers call `docker exec -i`, which would otherwise drain a pipe).
plan_tsv=$(jq -r '.sections[] | [.name, .importer, .file] | @tsv' "$manifest")

rc=0
printf '%s\n' "$plan_tsv" | {
  while IFS="$(printf '\t')" read -r name importer file; do
    [ -z "$name" ] && continue
    section_file="$bundle_dir/$file"
    log ""
    log "=== importing section: $name (via $importer) ==="
    if [ ! -f "$section_file" ]; then
      err_msg="section '$name': file not found: $section_file"
      log "ERROR: $err_msg"
      rc=1
      continue
    fi
    # shellcheck disable=SC2086
    if ! bash "$SCRIPT_DIR/$importer" "$section_file" \
         --container "$container" --db "$db" --user "$user" $yes_flag </dev/null; then
      log "ERROR: section '$name' import failed (see above)."
      rc=1
    fi
  done
  exit $rc
} || rc=$?

echo "" >&2
if [ "$rc" -eq 0 ]; then
  printf 'bundle import complete: %d section(s) applied from %s\n' "$n_sections" "$bundle_dir" >&2
else
  printf 'bundle import finished WITH ERRORS (rc=%d). Review the per-section output above.\n' "$rc" >&2
fi

# Each importer writes its rollback backup (backup-*.json) next to the section
# file — i.e. inside bundle_dir. When that dir is a temp extraction it would be
# wiped on exit, taking the rollback net with it. Rescue any backups to a stable
# location next to the source archive (or cwd) before cleanup runs.
backups=$(ls "$bundle_dir"/backup-*.json 2>/dev/null || true)
if [ -n "$backups" ]; then
  if [ -n "$extract_dir" ]; then
    dest=$(cd "$(dirname "$input")" && pwd)
    mkdir -p "$dest"
    cp "$bundle_dir"/backup-*.json "$dest"/ 2>/dev/null || true
    echo "rollback backups saved to: $dest/backup-*.json" >&2
  else
    echo "per-section rollback backups written next to each section file (backup-*.json)." >&2
  fi
fi

exit "$rc"
