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
rewrite_url=""
OLD_HOST="172.16.0.5:23000"

usage() {
  cat <<EOF >&2
用法: $0 <json文件> [--container <名称>] [--db <库名>] [--user <用户>] [--yes] [--rewrite-url <主机:端口>]

整表覆盖 channels + abilities 两张表。应用前会自动备份。

  --rewrite-url 把命中内网地址($OLD_HOST)的渠道 base_url 主机端口替换为此值
                (如 10.0.0.8:23000);--yes 模式下命中但未传此参数会报错停下。
                传 'auto' 则自动探测本机 cch 的 k8s 集群内 Service 地址作为替换值
                (如 app.cch-master.svc.cluster.local:3000);--yes 下探不到会报错停下。
                交互模式下命中内网渠道时,若探到 k8s 地址会作为默认建议,回车即采用。
EOF
  exit 2
}

normalize_hostport() {
  local v="$1"
  v="${v#http://}"; v="${v#https://}"
  v="${v%/}"
  printf '%s' "$v"
}

while [ $# -gt 0 ]; do
  case "$1" in
    --container)   container="$2"; shift 2 ;;
    --db)          db="$2"; shift 2 ;;
    --user)        user="$2"; user_explicit=1; shift 2 ;;
    --yes)         assume_yes=1; shift ;;
    --rewrite-url) rewrite_url="$2"; shift 2 ;;
    -h|--help)   usage ;;
    -*)          echo "未知参数: $1" >&2; usage ;;
    *)           [ -z "$input" ] && input="$1" || { echo "多余的参数: $1" >&2; usage; }; shift ;;
  esac
done

[ -n "$input" ] && [ -f "$input" ] || { echo "缺少或无效的 <json文件>" >&2; usage; }
require_cmd jq
require_runtime

jq -e 'has("channels") and (.channels|type=="array") and has("abilities") and (.abilities|type=="array")' "$input" >/dev/null \
  || die "输入 JSON 格式错误: 需要 .channels[] 和 .abilities[]"

[ -z "$container" ] && container=$(bash "$DETECT")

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

n_ch_in=$(jq '.channels|length' "$input")
n_ab_in=$(jq '.abilities|length' "$input")

# Current target counts (for the plan preview).
read -r n_ch_cur n_ab_cur <<EOF
$(rt_exec_i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 \
  -c "SELECT (SELECT count(*) FROM channels), (SELECT count(*) FROM abilities);" | tr '|' ' ')
EOF

# 1) Auto-backup current target channels+abilities (whole rows) → backup JSON.
# Stream to temp files + --slurpfile: passing whole tables via --argjson blows
# past ARG_MAX once the target holds thousands of rows.
backup_file="$input_dir/backup-channels-$ts.json"
cur_ch_raw="$work/cur-channels.json"
cur_ab_raw="$work/cur-abilities.json"
rt_exec_i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 > "$cur_ch_raw" <<'SQL'
SELECT COALESCE(json_agg(row_to_json(t) ORDER BY t.id), '[]'::json)::text FROM (SELECT * FROM channels) t;
SQL
rt_exec_i "$container" psql -U "$user" -d "$db" -At -v ON_ERROR_STOP=1 > "$cur_ab_raw" <<'SQL'
SELECT COALESCE(json_agg(row_to_json(t)), '[]'::json)::text FROM (SELECT * FROM abilities) t;
SQL
jq -n \
  --arg backed_up_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg container "$container" --arg db "$db" --arg user "$user" \
  --slurpfile channels "$cur_ch_raw" --slurpfile abilities "$cur_ab_raw" \
  '{ backed_up_at: $backed_up_at, target: {container:$container, db:$db, user:$user},
     counts: {channels: ($channels[0]|length), abilities: ($abilities[0]|length)},
     channels: $channels[0], abilities: $abilities[0] }' > "$backup_file"

# 2) Plan preview.
{
  echo ""
  echo "整表覆盖计划 (容器=$container 库=$db):"
  printf '  channels : 目标 %s 行 -> 导入 %s 行\n' "$n_ch_cur" "$n_ch_in"
  printf '  abilities: 目标 %s 行 -> 导入 %s 行\n' "$n_ab_cur" "$n_ab_in"
  echo "  目标库中源里不存在的行将被删除。"
  printf '  备份     : %s\n' "$backup_file"
} >&2

if [ "$assume_yes" -ne 1 ]; then
  printf '确认执行整表覆盖? [y/N]: ' >&2
  if try_read_tty ans; then
    case "$ans" in y|Y|yes|YES) ;; *) echo "已取消。" >&2; exit 1 ;; esac
  else
    echo "" >&2
    echo "检测到非交互式 shell(无法读取 /dev/tty)。" >&2
    echo "请加 --yes 直接应用,或在真实终端中运行。" >&2
    exit 1
  fi
fi

# 3) Stage the two arrays as compact JSON.
jq -c '.channels'  "$input" > "$work/channels.json"
jq -c '.abilities' "$input" > "$work/abilities.json"

# 3b) 内网渠道地址订正:命中 base_url 含 OLD_HOST 的渠道,统一替换 host:port。
hit_n=$(jq --arg OLD "$OLD_HOST" \
  '[ .[] | select((.base_url // "")|contains($OLD)) ] | length' "$work/channels.json")
if [ "$hit_n" -gt 0 ]; then
  {
    echo ""
    printf '检测到 %s 个内网渠道(base_url 含 %s):\n' "$hit_n" "$OLD_HOST"
    jq -r --arg OLD "$OLD_HOST" '
      [ .[] | select((.base_url // "")|contains($OLD)) ]
      | to_entries[] | "  \(.key+1)) id=\(.value.id) name=\(.value.name)  \(.value.base_url)"
    ' "$work/channels.json"
  } >&2

  new_hp=""
  if [ "$rewrite_url" = "auto" ]; then
    # 显式授权自动探测 k8s 集群内地址。
    k8s_addr="$(detect_cch_k8s_addr)"
    if [ -n "$k8s_addr" ]; then
      new_hp="$(normalize_hostport "$k8s_addr")"
      printf '已自动探测到本机 cch 的 k8s 集群内地址: %s\n' "$new_hp" >&2
    elif [ "$assume_yes" -eq 1 ]; then
      echo "错误: --rewrite-url auto 但未探测到本机 cch 的 k8s Service 地址。" >&2
      echo "请改用 --rewrite-url <主机:端口> 显式指定替换地址后重试。" >&2
      exit 1
    else
      echo "未探测到本机 cch 的 k8s Service 地址;请手动指定。" >&2
    fi
  elif [ -n "$rewrite_url" ]; then
    new_hp="$(normalize_hostport "$rewrite_url")"
  elif [ "$assume_yes" -eq 1 ]; then
    echo "错误: --yes 模式下检测到内网渠道,但未提供 --rewrite-url。" >&2
    echo "请加 --rewrite-url <主机:端口> 指定替换地址,或 --rewrite-url auto 自动探测 k8s 地址后重试。" >&2
    exit 1
  fi

  # 交互模式下尚未确定替换地址:探测 k8s 地址作为默认建议,提示用户确认。
  if [ -z "$new_hp" ] && [ "$assume_yes" -ne 1 ]; then
    suggest="$(detect_cch_k8s_addr)"
    if [ -n "$suggest" ]; then
      printf '检测到本机 cch 运行在 k8s,建议替换为集群内地址: %s\n' "$suggest" >&2
      printf '请确认替换地址 <主机:端口>(回车=采用建议值 / 输入新地址覆盖 / 输入 - 跳过订正): ' >&2
      if try_read_tty ans; then
        case "$ans" in
          "")  new_hp="$(normalize_hostport "$suggest")" ;;
          -)   new_hp="" ;;
          *)   new_hp="$(normalize_hostport "$ans")" ;;
        esac
      else
        echo "" >&2
        echo "无法读取 /dev/tty;跳过订正,按原样导入。" >&2
      fi
    else
      printf '请输入统一替换的新地址 <主机:端口>(直接回车=跳过订正,按原样导入): ' >&2
      if try_read_tty ans; then
        new_hp="$(normalize_hostport "$ans")"
      else
        echo "" >&2
        echo "无法读取 /dev/tty;跳过订正,按原样导入。" >&2
      fi
    fi
  fi

  if [ -n "$new_hp" ]; then
    jq -c --arg OLD "$OLD_HOST" --arg NEW "$new_hp" \
      '[ .[] | .base_url = ((.base_url // "") | split($OLD) | join($NEW)) ]' \
      "$work/channels.json" > "$work/channels.rw.json"
    mv "$work/channels.rw.json" "$work/channels.json"
    printf '已订正 %s 个渠道的 base_url: %s -> %s\n' "$hit_n" "$OLD_HOST" "$new_hp" >&2
  else
    echo "跳过订正:命中渠道按原样导入。" >&2
  fi
fi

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
if ! rt_exec_i "$container" psql -U "$user" -d "$db" -v ON_ERROR_STOP=1 >/dev/null < "$sql_file"; then
  echo "psql 执行失败;事务已回滚,未做任何更改" >&2
  echo "可手动回滚: $0 $backup_file --container $container --db $db --user $user --yes" >&2
  exit 1
fi

echo "" >&2
printf '已应用: channels=%s abilities=%s (整表覆盖,id 序列已重置)\n' "$n_ch_in" "$n_ab_in" >&2
printf '备份已写入: %s\n' "$backup_file" >&2
printf '回滚命令  : %s %s --container %s --db %s --user %s --yes\n' \
  "$0" "$backup_file" "$container" "$db" "$user" >&2
