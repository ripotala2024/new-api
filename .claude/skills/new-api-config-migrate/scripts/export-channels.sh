#!/usr/bin/env bash
# Export New API channel data (channels + abilities) from a PostgreSQL container.
# Produces a single JSON artifact (primary) and a human summary (keys masked).
#
# WARNING: the channels table 'key' column holds upstream API secrets in PLAINTEXT.
# The JSON artifact therefore contains live credentials. Guard it accordingly.
#
# Whole-row serialization (row_to_json) — schema-evolution friendly: if New API
# adds channel columns later, they are captured automatically without edits here.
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
out_dir="./out"

usage() {
  cat <<EOF >&2
Usage: $0 [--container <name>] [--db <db>] [--user <user>] [--out <dir>]

  --container   docker container running postgres; auto-detected if omitted
  --db          database name (default: new-api)
  --user        postgres user (default: auto-detect from container POSTGRES_USER, fallback 'postgres')
  --out         output directory (default: ./out)

Exports tables: channels (incl. PLAINTEXT api keys) + abilities (routing map).
EOF
  exit 2
}

while [ $# -gt 0 ]; do
  case "$1" in
    --container) container="$2"; shift 2 ;;
    --db)        db="$2"; shift 2 ;;
    --user)      user="$2"; user_explicit=1; shift 2 ;;
    --out)       out_dir="$2"; shift 2 ;;
    -h|--help)   usage ;;
    *) printf 'unknown arg: %s\n' "$1" >&2; usage ;;
  esac
done

require_cmd docker
require_cmd jq
require_cmd awk

if [ -z "$container" ]; then
  container=$(bash "$DETECT")
fi

# Auto-detect postgres user from container env if not explicitly set.
if [ "$user_explicit" -eq 0 ]; then
  detected=$(detect_pg_user "$container")
  if [ -n "$detected" ] && [ "$detected" != "$user" ]; then
    log "using postgres user: $detected (auto-detected from container POSTGRES_USER)"
    user="$detected"
  fi
fi

preflight "$container" "$db" "$user"

mkdir -p "$out_dir"
ts=$(date +%Y%m%d-%H%M%S)
json_file="$out_dir/channels-$ts.json"
sum_file="$out_dir/channels-$ts.summary.txt"

# Pull each table as a JSON array via PG's json_agg(row_to_json(t)).
# Whole-row encoding handles any column type / newlines / quotes safely.
channels_json=$(docker exec -i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 <<'SQL'
SELECT COALESCE(json_agg(row_to_json(t) ORDER BY t.id), '[]'::json)::text
FROM (SELECT * FROM channels) t;
SQL
)

abilities_json=$(docker exec -i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 <<'SQL'
SELECT COALESCE(json_agg(row_to_json(t)), '[]'::json)::text
FROM (SELECT * FROM abilities) t;
SQL
)

n_ch=$(printf '%s' "$channels_json" | jq 'length')
n_ab=$(printf '%s' "$abilities_json" | jq 'length')

# Write JSON envelope. counts let import sanity-check before applying.
jq -n \
  --arg exported_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg container "$container" \
  --arg db "$db" \
  --arg user "$user" \
  --argjson n_ch "$n_ch" \
  --argjson n_ab "$n_ab" \
  --argjson channels "$channels_json" \
  --argjson abilities "$abilities_json" \
  '{
    exported_at: $exported_at,
    source: { container: $container, db: $db, user: $user },
    counts: { channels: $n_ch, abilities: $n_ab },
    channels: $channels,
    abilities: $abilities
  }' > "$json_file"

# Summary: per-channel id/type/name/model-count, api key MASKED (head4..tail4).
{
  printf 'New API channel export %s\n' "$ts"
  printf 'source : container=%s db=%s user=%s\n' "$container" "$db" "$user"
  printf 'counts : channels=%s abilities=%s\n\n' "$n_ch" "$n_ab"
  printf 'ID     TYPE   STATUS  MODELS  KEY(masked)            NAME\n'
  jq -r '
    def mask:
      if . == null then "(null)"
      elif (.|length) <= 8 then (. | gsub("."; "*"))
      else (.[0:4]) + "****" + (.[-4:])
      end;
    .channels[]
    | [
        (.id|tostring),
        (.type|tostring),
        (.status|tostring),
        ((.models // "") | split(",") | map(select(. != "")) | length | tostring),
        (.key | mask),
        (.name // "")
      ] | @tsv
  ' "$json_file" \
  | awk -F'\t' '{ printf "%-6s %-6s %-7s %-7s %-22s %s\n", $1, $2, $3, $4, $5, $6 }'
} > "$sum_file"

cat >&2 <<EOF
exported channels=$n_ch abilities=$n_ab
  json    : $json_file
  summary : $sum_file

WARNING: $json_file contains PLAINTEXT api keys. Protect / delete after use.
EOF
