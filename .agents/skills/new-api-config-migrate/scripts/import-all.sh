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
rewrite_url=""

usage() {
  cat <<EOF >&2
用法: $0 <压缩包.tar.gz|bundle目录|manifest.json> [--container <名称>] [--db <库名>] [--user <用户>] [--yes] [--rewrite-url <主机:端口>]

按 manifest.json 列出的顺序导入每个 section,各自用自己的导入器和原有语义。
不加 --yes 时,每个 section 会依次提示确认。

  --container   运行 postgres 的容器名;省略则自动探测
  --db          目标数据库(默认: new-api)
  --user        postgres 用户(默认: 从容器 POSTGRES_USER 自动探测)
  --yes         跳过每个 section 的确认(危险: channels 为整表覆盖)。
                各 section 仍会写自动备份。
  --rewrite-url 仅转发给渠道导入器:把命中内网地址的渠道 base_url
                主机端口替换为此值(如 10.0.0.8:23000)。
                传 'auto' 则让渠道导入器自动探测本机 cch 的 k8s 集群内地址。
EOF
  exit 2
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

[ -n "$input" ] || { echo "缺少参数 <压缩包.tar.gz|bundle目录|manifest.json>" >&2; usage; }
require_cmd jq
require_runtime

# Resolve manifest + bundle dir from the input. Input may be:
#   - a tar.gz/tgz archive produced by export-all.sh  (extracted to a temp dir)
#   - a bundle directory containing manifest.json
#   - a manifest.json path directly
extract_dir=""
cleanup() { [ -n "$extract_dir" ] && rm -rf "$extract_dir"; }
trap cleanup EXIT

case "$input" in
  *.tar.gz|*.tgz)
    [ -f "$input" ] || die "压缩包不存在: $input"
    extract_dir=$(mktemp -d)
    log "正在解压 $(basename "$input") ..."
    tar -xzf "$input" -C "$extract_dir" || die "解压失败: $input"
    # Archive contains a single bundle-<ts>/ dir holding manifest.json.
    manifest=$(find "$extract_dir" -name manifest.json -type f | head -1)
    [ -n "$manifest" ] || die "压缩包内未找到 manifest.json: $input"
    ;;
  *)
    if [ -d "$input" ]; then
      manifest="$input/manifest.json"
    elif [ -f "$input" ]; then
      manifest="$input"
    else
      die "路径不存在: $input"
    fi
    ;;
esac
[ -f "$manifest" ] || die "未找到 manifest: $manifest (是否先运行 export-all.sh?)"
bundle_dir=$(cd "$(dirname "$manifest")" && pwd)

jq -e '.format == "new-api-config-bundle" and (.sections|type=="array")' "$manifest" >/dev/null \
  || die "不是有效的配置 bundle manifest: $manifest"

[ -z "$container" ] && container=$(bash "$DETECT")

if [ "$user_explicit" -eq 0 ]; then
  detected=$(detect_pg_user "$container")
  if [ -n "$detected" ] && [ "$detected" != "$user" ]; then
    log "使用 postgres 用户: $detected (从容器 POSTGRES_USER 自动探测)"
    user="$detected"
  fi
fi

preflight "$container" "$db" "$user"

n_sections=$(jq '.sections|length' "$manifest")
[ "$n_sections" -gt 0 ] || { echo "manifest 未列出任何 section,无需操作" >&2; exit 0; }

# Overview before touching anything.
{
  echo ""
  echo "导入计划 (容器=$container 库=$db):"
  printf '  来源     : %s\n' "$bundle_dir"
  jq -r '
    .sections[]
    | (if   .import_mode == "whitelist-upsert"      then "白名单增量"
       elif .import_mode == "whole-table-overwrite" then "整表覆盖"
       else .import_mode end) as $mode
    | "  - \(.name)  [\($mode)]  文件=\(.file)  行数=\(.counts|tojson)"
  ' "$manifest"
  echo ""
  echo "  每个 section 由各自的导入器执行,并写各自的自动备份。"
  echo "  注意: channels 为整表覆盖(会删除源中不存在的行)。"
} >&2

if [ "$assume_yes" -ne 1 ]; then
  printf '确认导入全部 section? [y/N]: ' >&2
  if try_read_tty ans; then
    case "$ans" in y|Y|yes|YES) ;; *) echo "已取消。" >&2; exit 1 ;; esac
  else
    echo "" >&2
    echo "检测到非交互式 shell(无法读取 /dev/tty)。" >&2
    echo "请加 --yes 直接应用,或在真实终端中运行。" >&2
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
    log "=== 正在导入 section: $name (使用 $importer) ==="
    if [ ! -f "$section_file" ]; then
      err_msg="section '$name': 文件不存在: $section_file"
      log "错误: $err_msg"
      rc=1
      continue
    fi
    rw_flag=""
    case "$importer" in
      import-channels.sh) [ -n "$rewrite_url" ] && rw_flag="--rewrite-url $rewrite_url" ;;
    esac
    # shellcheck disable=SC2086
    if ! bash "$SCRIPT_DIR/$importer" "$section_file" \
         --container "$container" --db "$db" --user "$user" $yes_flag $rw_flag </dev/null; then
      log "错误: section '$name' 导入失败(见上)。"
      rc=1
    fi
  done
  exit $rc
} || rc=$?

echo "" >&2
if [ "$rc" -eq 0 ]; then
  printf '导入完成: 已从 %s 应用 %d 个 section\n' "$bundle_dir" "$n_sections" >&2
else
  printf '导入结束但有错误 (rc=%d)。请检查上面各 section 的输出。\n' "$rc" >&2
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
    echo "回滚备份已保存到: $dest/backup-*.json" >&2
  else
    echo "各 section 的回滚备份已写在各自 section 文件旁(backup-*.json)。" >&2
  fi
fi

exit "$rc"
