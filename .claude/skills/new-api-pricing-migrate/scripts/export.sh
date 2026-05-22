#!/usr/bin/env bash
# Export New API group + pricing options from a PostgreSQL container.
# Produces JSON (primary), SQL (fallback), and a human summary.
# Compatible with bash 3.2 (macOS default).

set -eu

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
KEYS_FILE="$SCRIPT_DIR/keys.txt"
DETECT="$SCRIPT_DIR/detect-container.sh"

container=""
db="new-api"
user="postgres"
out_dir="./out"

usage() {
  cat <<EOF >&2
Usage: $0 [--container <name>] [--db <db>] [--user <user>] [--out <dir>]

  --container   docker container running postgres; auto-detected if omitted
  --db          database name (default: new-api)
  --user        postgres user (default: postgres)
  --out         output directory (default: ./out)
EOF
  exit 2
}

while [ $# -gt 0 ]; do
  case "$1" in
    --container) container="$2"; shift 2 ;;
    --db)        db="$2"; shift 2 ;;
    --user)      user="$2"; shift 2 ;;
    --out)       out_dir="$2"; shift 2 ;;
    -h|--help)   usage ;;
    *) printf 'unknown arg: %s\n' "$1" >&2; usage ;;
  esac
done

[ -f "$KEYS_FILE" ] || { echo "missing $KEYS_FILE" >&2; exit 1; }

if [ -z "$container" ]; then
  container=$(bash "$DETECT")
fi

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

# Run query via docker exec psql; tab-separated, no header, raw values.
# Use \copy-style behavior via -A -t -F$'\t' to keep values intact.
# We can't use \copy because values contain newlines; use COPY TO STDOUT with CSV instead.
raw_csv=$(docker exec -i "$container" psql -U "$user" -d "$db" -v ON_ERROR_STOP=1 \
  -At -F $'\t' \
  -c "COPY (SELECT \"key\", value FROM options WHERE \"key\" IN ($keys_csv) ORDER BY \"key\") TO STDOUT WITH (FORMAT csv, FORCE_QUOTE *)")

# Convert PG-CSV (RFC 4180-ish, double-quoted, doubled inner quotes) → JSON array.
# We do it in awk to avoid Python dependency.
json_body=$(printf '%s\n' "$raw_csv" | awk '
  BEGIN { first=1; printf "" }
  {
    line = $0
    while (line != "") {
      # parse one CSV field
      if (substr(line,1,1) != "\"") { exit 1 }   # all values are quoted
      f = ""; i = 2
      while (i <= length(line)) {
        c = substr(line,i,1)
        if (c == "\"") {
          if (substr(line,i+1,1) == "\"") { f = f "\""; i += 2; continue }
          i += 1; break
        }
        f = f c; i += 1
      }
      # JSON-escape f
      gsub(/\\/, "\\\\", f)
      gsub(/"/,  "\\\"", f)
      gsub(/\r/, "\\r",  f)
      gsub(/\n/, "\\n",  f)
      gsub(/\t/, "\\t",  f)

      if (col == 0) { key = f; col = 1 } else { val = f; col = 0;
        if (!first) printf ",\n"; first = 0
        printf "    {\"key\": \"%s\", \"value\": \"%s\"}", key, val
      }
      # consume optional separator
      if (substr(line,i,1) == ",") { line = substr(line,i+1) }
      else { line = "" }
    }
  }
')

count=$(printf '%s\n' "$raw_csv" | awk 'NF{c++} END{print c+0}')

# Write JSON.
{
  printf '{\n'
  printf '  "exported_at": "%s",\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  printf '  "source": {"container": "%s", "db": "%s", "user": "%s"},\n' "$container" "$db" "$user"
  printf '  "count": %s,\n' "$count"
  printf '  "options": [\n'
  printf '%s\n' "$json_body"
  printf '  ]\n'
  printf '}\n'
} > "$json_file"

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
