#!/usr/bin/env bash
# Export ALL New API config sections into a single timestamped bundle directory.
#
# Orchestrates the per-section exporters (export-pricing.sh, export-channels.sh, ...)
# into one bundle/ dir plus a manifest.json index. Adding a new section later means
# adding one line to the SECTIONS table below — nothing else changes here.
#
# Each section keeps its own artifact format and its own import semantics; this
# script only groups them and records where they are.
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
用法: $0 [--container <名称>] [--db <库名>] [--user <用户>] [--out <目录>]

把所有配置 section 导出为 <out>/new-api-config-<ts>.tar.gz(内含 manifest.json 索引)。

  --container   运行 postgres 的容器名;省略则自动探测
  --db          数据库名(默认: new-api)
  --user        postgres 用户(默认: 从容器 POSTGRES_USER 自动探测)
  --out         输出目录(默认: ./out)

导出的 section: pricing(options 白名单) + channels(channels + abilities)。
channels 产物含明文 API 密钥 —— 请妥善保管压缩包。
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

[ -z "$container" ] && container=$(bash "$DETECT")

if [ "$user_explicit" -eq 0 ]; then
  detected=$(detect_pg_user "$container")
  if [ -n "$detected" ] && [ "$detected" != "$user" ]; then
    log "使用 postgres 用户: $detected (从容器 POSTGRES_USER 自动探测)"
    user="$detected"
  fi
fi

preflight "$container" "$db" "$user"

# Common args forwarded to every section exporter.
common_args="--container $container --db $db --user $user"

ts=$(date +%Y%m%d-%H%M%S)
bundle="$out_dir/bundle-$ts"
mkdir -p "$bundle"

# ---- Section registry --------------------------------------------------------
# Each entry: <name>|<exporter script>|<glob of its primary JSON>|<importer>|<import_mode>
# Adding a section = add one line here (and ship its export/import scripts).
SECTIONS='
pricing|export-pricing.sh|pricing-*.json|import-pricing.sh|whitelist-upsert
channels|export-channels.sh|channels-*.json|import-channels.sh|whole-table-overwrite
'

# We build manifest sections incrementally as a JSON array on disk.
echo '[]' > "$bundle/.sections.json"

printf '%s\n' "$SECTIONS" | while IFS='|' read -r name exporter glob importer mode; do
  [ -z "$name" ] && continue
  log ""
  log "=== 正在导出 section: $name ==="
  # Each exporter writes its own <name>-<ts>.json into the bundle dir.
  # stdin redirected from /dev/null so inner `docker exec -i` calls don't drain
  # this while-loop's pipe (which would silently skip later sections).
  # shellcheck disable=SC2086
  bash "$SCRIPT_DIR/$exporter" $common_args --out "$bundle" </dev/null

  # Resolve the primary JSON this exporter just produced (newest match).
  primary=$(ls -t "$bundle"/$glob 2>/dev/null | head -1 || true)
  [ -n "$primary" ] || die "section '$name': 在 $bundle 中未找到匹配 '$glob' 的产物"
  base=$(basename "$primary")

  # Pull per-section counts from the artifact (shape differs per section; read both shapes).
  counts=$(jq -c '
    if has("counts") then .counts
    elif has("count") then {options: .count}
    else {}
    end' "$primary")

  # Append this section to the manifest sections array.
  tmp=$(mktemp)
  jq --arg name "$name" --arg file "$base" --arg importer "$importer" \
     --arg mode "$mode" --argjson counts "$counts" \
     '. += [{name:$name, file:$file, importer:$importer, import_mode:$mode, counts:$counts}]' \
     "$bundle/.sections.json" > "$tmp" && mv "$tmp" "$bundle/.sections.json"
done

# Assemble manifest.json from the accumulated sections array.
jq -n \
  --arg exported_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg container "$container" --arg db "$db" --arg user "$user" \
  --slurpfile sections "$bundle/.sections.json" \
  '{
    format: "new-api-config-bundle",
    version: 1,
    exported_at: $exported_at,
    source: { container: $container, db: $db, user: $user },
    sections: $sections[0]
  }' > "$bundle/manifest.json"

rm -f "$bundle/.sections.json"

sections_csv=$(jq -r '.sections | map(.name) | join(", ")' "$bundle/manifest.json")

# Pack the bundle into a single tar.gz deliverable, then drop the bundle dir so
# the only local artifact is the archive (intermediate files are not surfaced).
archive="$out_dir/new-api-config-$ts.tar.gz"
tar -czf "$archive" -C "$out_dir" "$(basename "$bundle")"
rm -rf "$bundle"

# wc -c is portable across Linux/BSD; stat's size flag differs by platform
# (-c %s on GNU, -f %z on BSD) and the wrong one mis-parses the format as a path.
arch_bytes=$(wc -c < "$archive" 2>/dev/null | tr -d ' ' || echo 0)

cat >&2 <<EOF

配置已导出: $archive
  大小     : $(awk -v b="$arch_bytes" 'BEGIN{printf (b>=1048576)?"%.1f MB":"%d B", (b>=1048576)?b/1048576:b}')
  section  : $sections_csv

警告: 此压缩包含明文 API 密钥(来自 channels)。
      请妥善保管,用完即删。

导入: bash $SCRIPT_DIR/import-all.sh $archive --container $container --db $db --user $user --yes
EOF

# Emit the archive path on stdout so callers (migrate.sh) can capture it.
printf '%s\n' "$archive"

