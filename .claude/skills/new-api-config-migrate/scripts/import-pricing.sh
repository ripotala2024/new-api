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
用法: $0 <json文件> [--container <名称>] [--db <库名>] [--user <用户>] [--yes]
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
    -*)          echo "未知参数: $1" >&2; usage ;;
    *)           [ -z "$input" ] && input="$1" || { echo "多余的参数: $1" >&2; usage; }; shift ;;
  esac
done

[ -n "$input" ] && [ -f "$input" ] || { echo "缺少或无效的 <json文件>" >&2; usage; }
[ -f "$KEYS_FILE" ] || die "缺少白名单文件 $KEYS_FILE"
require_cmd jq
require_cmd docker
require_cmd awk

jq -e 'has("options") and (.options|type=="array")' "$input" >/dev/null \
  || die "输入 JSON 格式错误: 缺少 .options[]"

[ -z "$container" ] && container=$(bash "$DETECT")

# Auto-detect postgres user from container env if not explicitly set.
if [ "$user_explicit" -eq 0 ]; then
  detected=$(detect_pg_user "$container")
  if [ -n "$detected" ] && [ "$detected" != "$user" ]; then
    log "使用 postgres 用户: $detected (从容器 POSTGRES_USER 自动探测)"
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
  [ -n "$unk" ] && echo "警告: 跳过不在白名单中的 key: $unk" >&2
done

n_in=$(jq '.options|length' "$work/in.json")
[ "$n_in" -gt 0 ] || { echo "没有可导入的内容(输入中没有白名单内的 key)" >&2; exit 0; }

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
echo "导入计划 (容器=$container 库=$db):" >&2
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
    ADD)       printf '  [新增] %s\n' "$k" >&2 ;;
    UPDATE)    printf '  [更新] %s\n' "$k" >&2 ;;
    UNCHANGED) printf '  [不变] %s\n' "$k" >&2 ;;
  esac
done < "$work/plan.tsv"

printf '汇总: 新增 %d,更新 %d,不变 %d\n' "$add" "$upd" "$same" >&2
printf '备份: %s\n' "$backup_file" >&2

if [ "$assume_yes" -ne 1 ]; then
  printf '确认应用? [y/N]: ' >&2
  if try_read_tty ans; then
    case "$ans" in y|Y|yes|YES) ;; *) echo "已取消。" >&2; exit 1 ;; esac
  else
    echo "" >&2
    echo "检测到非交互式 shell(无法读取 /dev/tty)。" >&2
    echo "请加 --yes 直接应用,或在真实终端中运行。" >&2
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
  echo "psql 执行失败;事务已回滚,未做任何更改" >&2
  echo "可手动回滚: $0 $backup_file --container $container --db $db --user $user --yes" >&2
  exit 1
fi

echo "" >&2
printf '已应用 %d 行。\n' "$n_in" >&2
printf '备份已写入: %s\n' "$backup_file" >&2
printf '回滚命令  : %s %s --container %s --db %s --user %s --yes\n' \
  "$0" "$backup_file" "$container" "$db" "$user" >&2
