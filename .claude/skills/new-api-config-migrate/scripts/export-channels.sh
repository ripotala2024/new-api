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

  --container   运行 postgres 的容器名;省略则自动探测
  --db          数据库名(默认: new-api)
  --user        postgres 用户(默认: 从容器 POSTGRES_USER 自动探测,回退 'postgres')
  --out         输出目录(默认: ./out)

导出的表: channels(含明文 API 密钥) + abilities(路由映射)。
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
    *) printf '未知参数: %s\n' "$1" >&2; usage ;;
  esac
done

require_runtime
require_cmd jq
require_cmd awk

if [ -z "$container" ]; then
  container=$(bash "$DETECT")
fi

# Auto-detect postgres user from container env if not explicitly set.
if [ "$user_explicit" -eq 0 ]; then
  detected=$(detect_pg_user "$container")
  if [ -n "$detected" ] && [ "$detected" != "$user" ]; then
    log "使用 postgres 用户: $detected (从容器 POSTGRES_USER 自动探测)"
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
# Stream the result straight to temp files — large tables (thousands of rows)
# would blow past ARG_MAX if passed to jq via --argjson on the command line.
ch_raw="$out_dir/.channels-raw-$ts.json"
ab_raw="$out_dir/.abilities-raw-$ts.json"
trap 'rm -f "$ch_raw" "$ab_raw"' EXIT

rt_exec_i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 > "$ch_raw" <<'SQL'
SELECT COALESCE(json_agg(row_to_json(t) ORDER BY t.id), '[]'::json)::text
FROM (SELECT * FROM channels) t;
SQL

rt_exec_i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 > "$ab_raw" <<'SQL'
SELECT COALESCE(json_agg(row_to_json(t)), '[]'::json)::text
FROM (SELECT * FROM abilities) t;
SQL

n_ch=$(jq 'length' "$ch_raw")
n_ab=$(jq 'length' "$ab_raw")

# Write JSON envelope. counts let import sanity-check before applying.
# --slurpfile reads each file's single JSON array into a 1-element wrapper,
# so the actual array is element [0]. Keeps big payloads off the arg list.
jq -n \
  --arg exported_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg container "$container" \
  --arg db "$db" \
  --arg user "$user" \
  --argjson n_ch "$n_ch" \
  --argjson n_ab "$n_ab" \
  --slurpfile channels "$ch_raw" \
  --slurpfile abilities "$ab_raw" \
  '{
    exported_at: $exported_at,
    source: { container: $container, db: $db, user: $user },
    counts: { channels: $n_ch, abilities: $n_ab },
    channels: $channels[0],
    abilities: $abilities[0]
  }' > "$json_file"

# Summary: per-channel id/type/name/model-count, api key MASKED (head4..tail4).
{
  printf 'New API 渠道导出 %s\n' "$ts"
  printf '来源 : 容器=%s 库=%s 用户=%s\n' "$container" "$db" "$user"
  printf '行数 : channels=%s abilities=%s\n\n' "$n_ch" "$n_ab"
  printf 'ID     类型   状态    模型数  KEY(掩码)              名称\n'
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
已导出 channels=$n_ch abilities=$n_ab
  json    : $json_file
  汇总    : $sum_file

警告: $json_file 含明文 API 密钥。请妥善保管,用完即删。
EOF
