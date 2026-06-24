#!/usr/bin/env bash
#
# migrate.sh — new-api 配置迁移 向导式主入口 (脱离技能上下文也可独立运行)
#
# 一个交互菜单,把 export-pricing / import-pricing / export-channels /
# import-channels / oss-transfer 串起来。直接运行进入菜单;也可带子命令
# 非交互执行(参数全部透传给对应脚本)。
#
# 用法:
#   ./migrate.sh                      # 进入交互菜单
#   ./migrate.sh export-all      ...  # 透传给 export-all.sh(导出全部为 bundle)
#   ./migrate.sh import-all      ...  # 透传给 import-all.sh(从 bundle 导入全部)
#   ./migrate.sh export-pricing  ...  # 透传给 export-pricing.sh
#   ./migrate.sh import-pricing  ...  # 透传给 import-pricing.sh
#   ./migrate.sh export-channels ...  # 透传给 export-channels.sh
#   ./migrate.sh import-channels ...  # 透传给 import-channels.sh
#   ./migrate.sh oss <install|test|upload|download> ...  # 透传给 oss-transfer.sh
#
# 凭证与敏感值:
#   - OSS 的 AccessKey ID / Secret 优先从环境变量 OSS_AK / OSS_SK 读取
#     (推荐预先配好,避免交互粘贴);未配置时由 oss-transfer.sh 隐藏式提示输入。
#   - ⚠ 导出产物(channels JSON / tar)含明文上游 API 密钥。请妥善保管,
#     上传到 OSS 后确保 bucket 访问受控,用完及时删除本地与远端副本。
#
# 公共默认值(可用环境变量覆盖,菜单内也会询问):
#   MIGRATE_CONTAINER  目标 postgres 容器(默认自动探测)
#   MIGRATE_DB         数据库名(默认 new-api)
#   MIGRATE_USER       postgres 用户(默认从容器 POSTGRES_USER 探测)
#   MIGRATE_OUT_DIR    导出产物目录(默认 ./out)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# ---------- 输出 ----------
c_err()  { printf '\033[31m[错误]\033[0m %s\n' "$*" >&2; }
c_info() { printf '\033[36m[信息]\033[0m %s\n' "$*"; }
c_ok()   { printf '\033[32m[完成]\033[0m %s\n' "$*"; }
c_warn() { printf '\033[33m[注意]\033[0m %s\n' "$*"; }
hr()     { printf '\033[90m%s\033[0m\n' "------------------------------------------------------------"; }

# ---------- 默认值(环境变量可覆盖) ----------
DEF_CONTAINER="${MIGRATE_CONTAINER:-}"
DEF_DB="${MIGRATE_DB:-new-api}"
DEF_USER="${MIGRATE_USER:-}"
DEF_OUT="${MIGRATE_OUT_DIR:-./out}"

# 普通向导:ask 变量名 提示 默认值
ask() {
  local __var="$1" __prompt="$2" __def="${3:-}" __cur
  if [ -n "$__def" ]; then
    printf '%s [%s]: ' "$__prompt" "$__def" >&2
  else
    printf '%s: ' "$__prompt" >&2
  fi
  read -r __cur || __cur=""
  [ -z "$__cur" ] && __cur="$__def"
  printf -v "$__var" '%s' "$__cur"
}

# 询问公共 PG 连接参数,组装成数组 PG_ARGS
collect_pg_args() {
  local container db user
  ask container "目标容器(回车=自动探测)" "$DEF_CONTAINER"
  ask db        "数据库名" "$DEF_DB"
  ask user      "postgres 用户(回车=自动探测)" "$DEF_USER"
  PG_ARGS=()
  [ -n "$container" ] && PG_ARGS+=(--container "$container")
  [ -n "$db" ]        && PG_ARGS+=(--db "$db")
  [ -n "$user" ]      && PG_ARGS+=(--user "$user")
}

# ---------- 各动作 ----------
act_export_all() {
  hr; c_info "导出 全部 section 到一个 bundle(pricing + channels + ...)"
  c_warn "bundle 含明文上游 API 密钥(来自 channels),请妥善保管、用完删除。"
  local out; ask out "bundle 父目录" "$DEF_OUT"
  collect_pg_args
  bash "$SCRIPT_DIR/export-all.sh" ${PG_ARGS[@]+"${PG_ARGS[@]}"} --out "$out"
}

act_import_all() {
  hr; c_info "从 bundle 导入 全部 section(各 section 保留原语义,逐个自动备份)"
  c_warn "其中 channels 为整表覆盖:目标库不在源里的行会被删除。"
  local b; ask b "bundle 目录或 manifest.json 路径" ""
  { [ -d "$b" ] || [ -f "$b" ]; } || { c_err "路径不存在: $b"; return 1; }
  collect_pg_args
  local yes; ask yes "确认导入全部 section? [y/N]" "N"
  case "$yes" in y|Y|yes) bash "$SCRIPT_DIR/import-all.sh" "$b" ${PG_ARGS[@]+"${PG_ARGS[@]}"} --yes ;;
                 *)       c_info "未加 --yes,import-all 仍会再次统一确认。"
                          bash "$SCRIPT_DIR/import-all.sh" "$b" ${PG_ARGS[@]+"${PG_ARGS[@]}"} ;; esac
}

act_export_pricing() {
  hr; c_info "导出 分组 + 价格(options 白名单)"
  local out; ask out "导出目录" "$DEF_OUT"
  collect_pg_args
  bash "$SCRIPT_DIR/export-pricing.sh" ${PG_ARGS[@]+"${PG_ARGS[@]}"} --out "$out"
}

act_import_pricing() {
  hr; c_info "导入 分组 + 价格(逐键 upsert,自动备份)"
  local json; ask json "价格 JSON 文件路径" ""
  [ -f "$json" ] || { c_err "文件不存在: $json"; return 1; }
  collect_pg_args
  local yes; ask yes "跳过逐项确认直接应用? [y/N]" "N"
  case "$yes" in y|Y|yes) bash "$SCRIPT_DIR/import-pricing.sh" "$json" ${PG_ARGS[@]+"${PG_ARGS[@]}"} --yes ;;
                 *)       bash "$SCRIPT_DIR/import-pricing.sh" "$json" ${PG_ARGS[@]+"${PG_ARGS[@]}"} ;; esac
}

act_export_channels() {
  hr; c_info "导出 渠道(channels + abilities,含明文密钥)"
  c_warn "导出的 JSON 含明文上游 API 密钥,请妥善保管。"
  local out; ask out "导出目录" "$DEF_OUT"
  collect_pg_args
  bash "$SCRIPT_DIR/export-channels.sh" ${PG_ARGS[@]+"${PG_ARGS[@]}"} --out "$out"
}

act_import_channels() {
  hr; c_info "导入 渠道(整表覆盖!truncate+重灌+序列重置,自动备份)"
  c_warn "这是整表覆盖:目标库 channels/abilities 中不在源文件里的行将被删除。"
  local json; ask json "渠道 JSON 文件路径" ""
  [ -f "$json" ] || { c_err "文件不存在: $json"; return 1; }
  collect_pg_args
  local yes; ask yes "确认整表覆盖? [y/N]" "N"
  case "$yes" in y|Y|yes) bash "$SCRIPT_DIR/import-channels.sh" "$json" ${PG_ARGS[@]+"${PG_ARGS[@]}"} --yes ;;
                 *)       c_info "已取消(未加 --yes,导入脚本仍会再次确认)。"
                          bash "$SCRIPT_DIR/import-channels.sh" "$json" ${PG_ARGS[@]+"${PG_ARGS[@]}"} ;; esac
}

# OSS:凭证优先环境变量,缺则交给 oss-transfer.sh 隐藏式提示
oss_cred_note() {
  if [ -n "${OSS_AK:-}" ] && [ -n "${OSS_SK:-}" ]; then
    c_info "已检测到环境变量 OSS_AK / OSS_SK,将直接使用(不再提示输入)。"
  else
    c_warn "未检测到 OSS_AK / OSS_SK 环境变量。"
    c_warn "建议先 export OSS_AK=... OSS_SK=... 预配好;否则下一步会隐藏式提示你输入。"
  fi
}

act_oss() {
  hr; c_info "OSS 传输(bucket=${OSS_BUCKET:-lingmiao-newapi})"
  c_warn "上传的 tar 由导出产物打包,含明文 API 密钥;请确保 bucket 访问受控。"
  echo "  1) test     检测凭证连通性与读/写/删权限"
  echo "  2) upload   打包导出目录为 tar 并上传"
  echo "  3) download 从 OSS 拉取 tar 并解压"
  echo "  4) install  安装 ossutil"
  local sub; ask sub "选择 OSS 子操作 [1-4]" "1"
  oss_cred_note
  case "$sub" in
    1|test)     bash "$SCRIPT_DIR/oss-transfer.sh" test ;;
    2|upload)
      local name src
      ask src  "要打包上传的源目录" "$DEF_OUT"
      ask name "上传后的 tar 文件名(回车=自动)" ""
      bash "$SCRIPT_DIR/oss-transfer.sh" upload "${OSS_AK:-}" "${OSS_SK:-}" "$name" "$src" ;;
    3|download)
      local name dest
      ask name "要下载的 tar 文件名" ""
      ask dest "解压目标目录" "./restore"
      bash "$SCRIPT_DIR/oss-transfer.sh" download "${OSS_AK:-}" "${OSS_SK:-}" "$name" "$dest" ;;
    4|install)  bash "$SCRIPT_DIR/oss-transfer.sh" install ;;
    *) c_err "无效选择: $sub"; return 1 ;;
  esac
}

menu() {
  while :; do
    hr
    printf '\033[1mnew-api 配置迁移\033[0m — 选择操作:\n'
    echo "  1) 导出 全部(bundle,推荐)"
    echo "  2) 导入 全部(bundle,推荐)"
    echo "  ----- 单 section(高级) -----"
    echo "  3) 导出 分组+价格"
    echo "  4) 导入 分组+价格"
    echo "  5) 导出 渠道"
    echo "  6) 导入 渠道(整表覆盖)"
    echo "  7) OSS 传输(上传/下载/测试/安装)"
    echo "  q) 退出"
    local ch; ask ch "请输入序号" "q"
    case "$ch" in
      1) act_export_all      || c_err "操作未完成(见上)" ;;
      2) act_import_all      || c_err "操作未完成(见上)" ;;
      3) act_export_pricing  || c_err "操作未完成(见上)" ;;
      4) act_import_pricing  || c_err "操作未完成(见上)" ;;
      5) act_export_channels || c_err "操作未完成(见上)" ;;
      6) act_import_channels || c_err "操作未完成(见上)" ;;
      7) act_oss             || c_err "操作未完成(见上)" ;;
      q|Q|"") c_info "再见。"; exit 0 ;;
      *) c_err "无效序号: $ch" ;;
    esac
  done
}

# ---------- 入口:有子命令则非交互透传,否则进菜单 ----------
ACTION="${1:-}"
[ $# -gt 0 ] && shift || true
case "$ACTION" in
  "")               menu ;;
  export-all)       bash "$SCRIPT_DIR/export-all.sh"      "$@" ;;
  import-all)       bash "$SCRIPT_DIR/import-all.sh"      "$@" ;;
  export-pricing)   bash "$SCRIPT_DIR/export-pricing.sh"  "$@" ;;
  import-pricing)   bash "$SCRIPT_DIR/import-pricing.sh"  "$@" ;;
  export-channels)  bash "$SCRIPT_DIR/export-channels.sh" "$@" ;;
  import-channels)  bash "$SCRIPT_DIR/import-channels.sh" "$@" ;;
  oss)              bash "$SCRIPT_DIR/oss-transfer.sh"    "$@" ;;
  menu)             menu ;;
  -h|--help)        grep '^#' "$0" | sed 's/^# \{0,1\}//' ;;
  *) c_err "未知子命令: $ACTION"; echo "用 -h 查看用法,或不带参数进入菜单。" >&2; exit 1 ;;
esac
