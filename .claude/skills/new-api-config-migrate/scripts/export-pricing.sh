#!/usr/bin/env bash
# Export New API group + pricing options from a PostgreSQL container.
# Produces JSON (primary), SQL (fallback), and a human summary.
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
out_dir="./out"

usage() {
  cat <<EOF >&2
Usage: $0 [--container <name>] [--db <db>] [--user <user>] [--out <dir>]

  --container   docker container running postgres; auto-detected if omitted
  --db          database name (default: new-api)
  --user        postgres user (default: auto-detect from container POSTGRES_USER, fallback 'postgres')
  --out         output directory (default: ./out)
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

[ -f "$KEYS_FILE" ] || die "missing $KEYS_FILE"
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
json_file="$out_dir/pricing-$ts.json"
sql_file="$out_dir/pricing-$ts.sql"
sum_file="$out_dir/pricing-$ts.summary.txt"

# Build a SQL IN-list from keys.txt; quote each key as a literal.
keys_csv=$(awk 'NF && $0 !~ /^#/ {
  gsub(/'\''/, "'\'\''", $0);
  printf "%s'\''%s'\''", (NR>1?",":""), $0
}' "$KEYS_FILE")

# Pull rows as a single JSON array via PG's json_agg.
# This avoids ad-hoc CSV parsing — values may contain newlines, quotes, tabs, etc.
options_json=$(docker exec -i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 <<SQL
SELECT COALESCE(
  json_agg(json_build_object('key', "key", 'value', value) ORDER BY "key"),
  '[]'::json
)::text
FROM options
WHERE "key" IN ($keys_csv);
SQL
)

count=$(printf '%s' "$options_json" | jq 'length')

# Write JSON envelope around PG's json_agg output.
jq -n \
  --arg exported_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg container "$container" \
  --arg db "$db" \
  --arg user "$user" \
  --argjson count "$count" \
  --argjson options "$options_json" \
  '{
    exported_at: $exported_at,
    source: { container: $container, db: $db, user: $user },
    count: $count,
    options: $options
  }' > "$json_file"

# Write SQL fallback. Each row: INSERT ... ON CONFLICT DO UPDATE.
# Use dollar-quoted strings ($pricing$...$pricing$) to safely embed any JSON value.
{
  printf -- '-- exported %s from container=%s db=%s\n' "$ts" "$container" "$db"
  printf 'BEGIN;\n'
  # Re-run the same query, this time format directly to SQL via psql.
  docker exec -i "$container" psql -U "$user" -d "$db" -v ON_ERROR_STOP=1 -At <<SQL
SELECT 'INSERT INTO options ("key", value) VALUES (' ||
       quote_literal("key") || ', ' ||
       '\$pricing\$' || value || '\$pricing\$' ||
       ') ON CONFLICT ("key") DO UPDATE SET value = EXCLUDED.value;'
FROM options
WHERE "key" IN ($keys_csv)
ORDER BY "key";
SQL
  printf 'COMMIT;\n'
} > "$sql_file"

# Write summary directly from the JSON file we just produced (avoids re-parsing CSV).
{
  printf 'New API pricing export %s\n' "$ts"
  printf 'source : container=%s db=%s user=%s\n' "$container" "$db" "$user"
  printf 'count  : %s\n\n' "$count"
  printf 'KEY                                  BYTES  PREVIEW\n'
  jq -r '
    .options[]
    | .key as $k
    | (.value | gsub("[\r\n\t]"; " ")) as $v
    | "\($k)\t\(.value|length)\t\(if ($v|length)>60 then ($v[0:57]) + "..." else $v end)"
  ' "$json_file" \
  | awk -F'\t' '{ printf "%-36s %6d  %s\n", $1, $2, $3 }'
} > "$sum_file"

cat >&2 <<EOF
exported $count keys
  json    : $json_file
  sql     : $sql_file
  summary : $sum_file
EOF
