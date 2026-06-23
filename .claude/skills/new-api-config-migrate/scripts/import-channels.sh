#!/usr/bin/env bash
# Import New API channel data (channels + abilities) into a PostgreSQL container.
# WHOLE-TABLE OVERWRITE: truncates target channels+abilities, reloads from JSON,
# then resets channels_id_seq. Auto-backs up the target first; rollback is symmetric.
#
# WARNING: this DELETES channels that exist only in the target. The pre-apply
# backup is your safety net — re-run this script on backup-channels-<ts>.json to roll back.
#
# Row reload uses json_populate_recordset(null::<table>, ...) so columns map by
# name against the live table type — no manual quoting of reserved words (group/key),
# and extra/missing columns degrade gracefully.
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
Usage: $0 <json-file> [--container <name>] [--db <db>] [--user <user>] [--yes]

WHOLE-TABLE OVERWRITE of channels + abilities. Auto-backup before apply.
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

[ -n "$input" ] && [ -f "$input" ] || { echo "missing or invalid <json-file>" >&2; usage; }
require_cmd jq
require_cmd docker

jq -e 'has("channels") and (.channels|type=="array") and has("abilities") and (.abilities|type=="array")' "$input" >/dev/null \
  || die "input JSON malformed: need .channels[] and .abilities[]"

[ -z "$container" ] && container=$(bash "$DETECT")

if [ "$user_explicit" -eq 0 ]; then
  detected=$(detect_pg_user "$container")
  if [ -n "$detected" ] && [ "$detected" != "$user" ]; then
    log "using postgres user: $detected (auto-detected from container POSTGRES_USER)"
    user="$detected"
  fi
fi

preflight "$container" "$db" "$user"

input_dir=$(cd "$(dirname "$input")" && pwd)
ts=$(date +%Y%m%d-%H%M%S)
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT

n_ch_in=$(jq '.channels|length' "$input")
n_ab_in=$(jq '.abilities|length' "$input")

# Current target counts (for the plan preview).
read -r n_ch_cur n_ab_cur <<EOF
$(docker exec -i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 \
  -c "SELECT (SELECT count(*) FROM channels), (SELECT count(*) FROM abilities);" | tr '|' ' ')
EOF

# 1) Auto-backup current target channels+abilities (whole rows) → backup JSON.
backup_file="$input_dir/backup-channels-$ts.json"
cur_ch=$(docker exec -i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 <<'SQL'
SELECT COALESCE(json_agg(row_to_json(t) ORDER BY t.id), '[]'::json)::text FROM (SELECT * FROM channels) t;
SQL
)
cur_ab=$(docker exec -i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 <<'SQL'
SELECT COALESCE(json_agg(row_to_json(t)), '[]'::json)::text FROM (SELECT * FROM abilities) t;
SQL
)
jq -n \
  --arg backed_up_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg container "$container" --arg db "$db" --arg user "$user" \
  --argjson channels "$cur_ch" --argjson abilities "$cur_ab" \
  '{ backed_up_at: $backed_up_at, target: {container:$container, db:$db, user:$user},
     counts: {channels: ($channels|length), abilities: ($abilities|length)},
     channels: $channels, abilities: $abilities }' > "$backup_file"

# 2) Plan preview.
{
  echo ""
  echo "WHOLE-TABLE OVERWRITE plan against container=$container db=$db:"
  printf '  channels : %s rows (target) -> %s rows (incoming)\n' "$n_ch_cur" "$n_ch_in"
  printf '  abilities: %s rows (target) -> %s rows (incoming)\n' "$n_ab_cur" "$n_ab_in"
  echo "  target rows NOT present in source will be DELETED."
  printf '  backup   : %s\n' "$backup_file"
} >&2

if [ "$assume_yes" -ne 1 ]; then
  printf 'apply whole-table overwrite? [y/N]: ' >&2
  if try_read_tty ans; then
    case "$ans" in y|Y|yes|YES) ;; *) echo "aborted." >&2; exit 1 ;; esac
  else
    echo "" >&2
    echo "non-interactive shell detected (cannot read /dev/tty)." >&2
    echo "re-run with --yes to apply, or run from a real terminal." >&2
    exit 1
  fi
fi

# 3) Stage the two arrays as compact JSON.
jq -c '.channels'  "$input" > "$work/channels.json"
jq -c '.abilities' "$input" > "$work/abilities.json"

# 4) Pick a dollar-quote tag that appears in neither payload, so the JSON can be
#    embedded inline without any escaping. Avoids psql -v (which hits ARG_MAX on
#    large payloads) — the whole SQL is streamed via stdin instead.
tag="chimport"
while grep -q "\$$tag\$" "$work/channels.json" "$work/abilities.json" 2>/dev/null; do
  tag="${tag}_$(printf '%04x' $((RANDOM)))"
done

# Build a single transactional SQL file:
#   TRUNCATE -> reload via json_populate_recordset -> reset id sequence.
sql_file="$work/apply.sql"
{
  echo 'BEGIN;'
  echo 'TRUNCATE TABLE channels;'
  echo 'TRUNCATE TABLE abilities;'
  printf 'INSERT INTO channels SELECT * FROM json_populate_recordset(null::channels, $%s$' "$tag"
  cat "$work/channels.json"
  printf '$%s$::json);\n' "$tag"
  printf 'INSERT INTO abilities SELECT * FROM json_populate_recordset(null::abilities, $%s$' "$tag"
  cat "$work/abilities.json"
  printf '$%s$::json);\n' "$tag"
  cat <<'SQL'
SELECT setval(
  pg_get_serial_sequence('channels','id'),
  GREATEST((SELECT COALESCE(MAX(id),0) FROM channels), 1),
  (SELECT COUNT(*) > 0 FROM channels)
);
COMMIT;
SQL
} > "$sql_file"

# Stream the SQL file to psql via stdin — no command-line length limit.
if ! docker exec -i "$container" psql -U "$user" -d "$db" -v ON_ERROR_STOP=1 >/dev/null < "$sql_file"; then
  echo "psql failed; transaction rolled back, nothing changed" >&2
  echo "roll back manually with: $0 $backup_file --container $container --db $db --user $user --yes" >&2
  exit 1
fi

echo "" >&2
printf 'applied: channels=%s abilities=%s (whole-table overwrite, id sequence reset)\n' "$n_ch_in" "$n_ab_in" >&2
printf 'backup written to: %s\n' "$backup_file" >&2
printf 'rollback         : %s %s --container %s --db %s --user %s --yes\n' \
  "$0" "$backup_file" "$container" "$db" "$user" >&2
