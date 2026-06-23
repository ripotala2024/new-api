#!/usr/bin/env bash
# Import New API group + pricing options into a PostgreSQL container.
# Auto-backs up overwritten keys before applying. Full overwrite of the
# white-listed keys present in the input JSON; never touches anything else.
# Compatible with bash 3.2 (macOS default).

set -eu

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
KEYS_FILE="$SCRIPT_DIR/keys.txt"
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
[ -f "$KEYS_FILE" ] || die "missing $KEYS_FILE"
require_cmd jq
require_cmd docker
require_cmd awk

jq -e 'has("options") and (.options|type=="array")' "$input" >/dev/null \
  || die "input JSON malformed: missing .options[]"

[ -z "$container" ] && container=$(bash "$DETECT")

# Auto-detect postgres user from container env if not explicitly set.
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

# Build white-list as a JSON array.
allowed_json=$(awk 'NF && $0 !~ /^#/' "$KEYS_FILE" | jq -R . | jq -s .)

# Filter input JSON to white-list. Warn for the rest.
echo "$allowed_json" | jq --slurpfile inp <(cat "$input") '
  . as $allowed | $inp[0] | { options: [ .options[] | select(.key as $k | $allowed | index($k)) ] }
' > "$work/in.json"

echo "$allowed_json" | jq -r --slurpfile inp <(cat "$input") '
  . as $allowed | $inp[0].options[] | select(.key as $k | $allowed | index($k) | not) | .key
' | while IFS= read -r unk; do
  [ -n "$unk" ] && echo "warning: skipping unknown key (not in white-list): $unk" >&2
done

n_in=$(jq '.options|length' "$work/in.json")
[ "$n_in" -gt 0 ] || { echo "nothing to import (no white-listed keys in input)" >&2; exit 0; }

# Build the IN-list of keys (SQL string literals, single quotes doubled).
keys_in=$(jq -r '
  [.options[].key | gsub("'"'"'"; "'"'"''"'"'") | "'"'"'" + . + "'"'"'"] | join(",")
' "$work/in.json")

backup_file="$input_dir/backup-$ts.json"

# 1) Snapshot current target rows for these keys → backup JSON.
docker exec -i "$container" psql -U "$user" -d "$db" -v ON_ERROR_STOP=1 -At \
  -c "SELECT json_build_object('key', \"key\", 'value', value)::text
      FROM options WHERE \"key\" IN ($keys_in) ORDER BY \"key\";" \
  > "$work/cur.jsonl"

jq -s --arg c "$container" --arg d "$db" --arg u "$user" \
  '{backed_up_at: (now|todateiso8601), target:{container:$c, db:$d, user:$u}, options: .}' \
  < "$work/cur.jsonl" > "$backup_file"

# 2) Diff preview — produced by jq joining current + incoming.
echo "" >&2
echo "Plan against container=$container db=$db:" >&2
jq -r --slurpfile cur "$backup_file" '
  ($cur[0].options // []) as $cur_arr
  | (($cur_arr | map({(.key): .value}) | add) // {}) as $cur_map
  | .options[]
  | .key as $k
  | .value as $v
  | if ($cur_map | has($k) | not) then "ADD\t" + $k
    elif $cur_map[$k] == $v then "UNCHANGED\t" + $k
    else "UPDATE\t" + $k
    end
' "$work/in.json" > "$work/plan.tsv"

add=$(awk -F'\t' '$1=="ADD"{c++} END{print c+0}'       "$work/plan.tsv")
upd=$(awk -F'\t' '$1=="UPDATE"{c++} END{print c+0}'    "$work/plan.tsv")
same=$(awk -F'\t' '$1=="UNCHANGED"{c++} END{print c+0}' "$work/plan.tsv")

while IFS=$'\t' read -r action k; do
  case "$action" in
    ADD)       printf '  [ADD]       %s\n' "$k" >&2 ;;
    UPDATE)    printf '  [UPDATE]    %s\n' "$k" >&2 ;;
    UNCHANGED) printf '  [UNCHANGED] %s\n' "$k" >&2 ;;
  esac
done < "$work/plan.tsv"

printf 'summary: %d add, %d update, %d unchanged\n' "$add" "$upd" "$same" >&2
printf 'backup : %s\n' "$backup_file" >&2

if [ "$assume_yes" -ne 1 ]; then
  printf 'apply? [y/N]: ' >&2
  if try_read_tty ans; then
    case "$ans" in y|Y|yes|YES) ;; *) echo "aborted." >&2; exit 1 ;; esac
  else
    echo "" >&2
    echo "non-interactive shell detected (cannot read /dev/tty)." >&2
    echo "re-run with --yes to apply, or run from a real terminal." >&2
    exit 1
  fi
fi

# 3) Pick a dollar-quote tag that doesn't appear in any value.
all_payload=$(jq -r '.options[] | .key + .value' "$work/in.json" | tr -d '\n')
tag="pricing"
while printf '%s' "$all_payload" | grep -q "\$$tag\$"; do
  tag="${tag}_$(printf '%04x' $((RANDOM)))"
done

# 4) Generate transactional SQL.
sql_file="$work/apply.sql"
{
  echo 'BEGIN;'
  jq -r --arg t "$tag" '
    .options[]
    | "INSERT INTO options (\"key\", value) VALUES ($" + $t + "$" + .key + "$" + $t + "$, $" + $t + "$" + .value + "$" + $t + "$) ON CONFLICT (\"key\") DO UPDATE SET value = EXCLUDED.value;"
  ' "$work/in.json"
  echo 'COMMIT;'
} > "$sql_file"

# 5) Apply.
if ! docker exec -i "$container" psql -U "$user" -d "$db" -v ON_ERROR_STOP=1 < "$sql_file" >/dev/null; then
  echo "psql failed; transaction rolled back, nothing changed" >&2
  echo "you can roll back manually with: $0 $backup_file --container $container --db $db --user $user --yes" >&2
  exit 1
fi

echo "" >&2
printf 'applied %d rows.\n' "$n_in" >&2
printf 'backup written to: %s\n' "$backup_file" >&2
printf 'rollback         : %s %s --container %s --db %s --user %s --yes\n' \
  "$0" "$backup_file" "$container" "$db" "$user" >&2
