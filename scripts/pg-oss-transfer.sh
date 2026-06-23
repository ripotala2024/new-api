#!/usr/bin/env bash
#
# pg-oss-transfer.sh — PG 数据目录 打包/上传/下载解压 一体化工具 (基于 ossutil v2)
#
# 子命令:
#   install                 下载并安装 ossutil v2 (独立步骤)
#   upload   [AK] [SK] [文件名]    打包 ./data/postgres 为 tar 并上传到 OSS,打印打包/传输耗时
#   download [AK] [SK] [源tar] [目标目录] [intranet|internet]   从 OSS 拉取 tar 并解压到目标目录
#
# 说明:
#   - 所有需要但未通过参数传入的值,脚本会以向导方式提示输入(AK/SK 输入时隐藏)。
#   - OSS 固定配置: bucket=lingmiao-qianyi, region=cn-beijing (北京)。可用环境变量覆盖。
#   - 上传默认走公网 endpoint;下载默认走内网 endpoint(更快、省流量,适合同地域 ECS)。
#
# 示例:
#   ./pg-oss-transfer.sh install
#   ./pg-oss-transfer.sh upload  LTAI_xxx  yyy  pg-20260623.tar      # 三参数直传
#   ./pg-oss-transfer.sh upload                                       # 全向导
#   ./pg-oss-transfer.sh download LTAI_xxx yyy pg-20260623.tar /home/newapi/new-api/data/postgres intranet

set -euo pipefail

# ---------- 固定 / 可覆盖配置 ----------
BUCKET="${OSS_BUCKET:-lingmiao-qianyi}"
REGION="${OSS_REGION:-cn-beijing}"
ENDPOINT_PUBLIC="${OSS_ENDPOINT_PUBLIC:-oss-cn-beijing.aliyuncs.com}"
ENDPOINT_INTERNAL="${OSS_ENDPOINT_INTERNAL:-oss-cn-beijing-internal.aliyuncs.com}"
SRC_DIR="${PG_DATA_DIR:-./data/postgres}"          # 上传时打包的源目录
OSSUTIL_URL="https://gosspublic.alicdn.com/ossutil/v2/2.3.0/ossutil-2.3.0-linux-amd64.zip"
INSTALL_BIN="/usr/local/bin/ossutil"
JOBS="${OSS_JOBS:-8}"                               # 并发数

# ---------- 输出函数 ----------
err()  { printf '\033[31m[错误]\033[0m %s\n' "$*" >&2; }
info() { printf '\033[36m[信息]\033[0m %s\n' "$*"; }
ok()   { printf '\033[32m[完成]\033[0m %s\n' "$*"; }
hr()   { printf '\033[90m%s\033[0m\n' "------------------------------------------------------------"; }

human() { numfmt --to=iec --suffix=B "$1" 2>/dev/null || echo "${1}B"; }

fmt_dur() {  # 输入秒(可带小数),输出友好格式
  local s="$1"
  local m r
  m="$(echo "$s/60" | bc)"
  r="$(echo "$s-$m*60" | bc -l)"
  printf '%d分%05.2f秒 (共 %.2f 秒)' "$m" "$r" "$s"
}

need_ossutil() {
  if ! command -v ossutil >/dev/null 2>&1 && [[ ! -x "$INSTALL_BIN" ]]; then
    err "未找到 ossutil,请先运行: $0 install"
    exit 1
  fi
}
OSSUTIL() {
  if command -v ossutil >/dev/null 2>&1; then ossutil "$@"; else "$INSTALL_BIN" "$@"; fi
}

# 向导:提示读取一个普通值(已有则不问)
ask() {  # ask 变量名 "提示文字" [默认值]
  local __var="$1" __prompt="$2" __def="${3:-}" __cur
  __cur="${!__var:-}"
  [[ -n "$__cur" ]] && return 0
  if [[ -n "$__def" ]]; then
    read -r -p "$__prompt [$__def]: " __cur
    __cur="${__cur:-$__def}"
  else
    read -r -p "$__prompt: " __cur
  fi
  printf -v "$__var" '%s' "$__cur"
}

# 向导:读取隐藏值(AK/SK)
ask_secret() {  # ask_secret 变量名 "提示文字"
  local __var="$1" __prompt="$2" __cur
  __cur="${!__var:-}"
  [[ -n "$__cur" ]] && return 0
  read -r -s -p "$__prompt: " __cur; echo
  printf -v "$__var" '%s' "$__cur"
}

# ============================================================
# 子命令 1: install
# ============================================================
do_install() {
  hr; info "下载并安装 ossutil v2 ..."
  command -v unzip >/dev/null 2>&1 || { err "缺少 unzip,请先安装: apt-get install -y unzip"; exit 1; }
  local tmp; tmp="$(mktemp -d)"
  info "下载: $OSSUTIL_URL"
  curl -fSL --progress-bar -o "$tmp/ossutil.zip" "$OSSUTIL_URL"
  unzip -o -q "$tmp/ossutil.zip" -d "$tmp"
  local bin; bin="$(find "$tmp" -name ossutil -type f | head -1)"
  [[ -n "$bin" ]] || { err "解压后未找到 ossutil 二进制"; exit 1; }
  install -m 755 "$bin" "$INSTALL_BIN"
  rm -rf "$tmp"
  ok "已安装: $INSTALL_BIN ($("$INSTALL_BIN" version 2>&1 | head -1))"
}

# ============================================================
# 子命令 2: upload — 打包并上传
# ============================================================
do_upload() {
  need_ossutil
  local AK="${1:-${OSS_AK:-}}" SK="${2:-${OSS_SK:-}}" NAME="${3:-}"

  hr; info "== 打包并上传到 OSS =="
  ask_secret AK "请输入 AccessKey ID"
  ask_secret SK "请输入 AccessKey Secret"
  [[ -d "$SRC_DIR" ]] || { err "源目录不存在: $SRC_DIR (可用 PG_DATA_DIR 覆盖)"; exit 1; }

  if [[ -z "$NAME" ]]; then
    local def="pg-$(date +%Y%m%d-%H%M%S).tar"
    ask NAME "请输入上传后的 tar 文件名" "$def"
  fi
  [[ "$NAME" == *.tar ]] || NAME="${NAME}.tar"

  local TARFILE="/tmp/$NAME"
  info "源目录:   $SRC_DIR"
  info "tar 文件: $TARFILE"
  info "目标:     oss://$BUCKET/$NAME  (region=$REGION, endpoint=$ENDPOINT_PUBLIC)"

  # --- 打包计时 ---
  local src_bytes; src_bytes="$(du -sb "$SRC_DIR" | awk '{print $1}')"
  info "开始打包 (原始 $(human "$src_bytes")) ..."
  local t0 t1 pack_dur
  t0="$(date +%s.%N)"
  tar -cf "$TARFILE" -C "$(dirname "$SRC_DIR")" "$(basename "$SRC_DIR")" 2>/dev/null || true
  t1="$(date +%s.%N)"
  pack_dur="$(echo "$t1 - $t0" | bc)"
  local tar_bytes; tar_bytes="$(stat -c %s "$TARFILE")"
  ok "打包完成: $(human "$tar_bytes"),耗时 $(fmt_dur "$pack_dur")"

  # --- 上传计时 ---
  info "开始上传 (并发 $JOBS) ..."
  local t2 t3 up_dur
  t2="$(date +%s.%N)"
  OSSUTIL cp "$TARFILE" "oss://$BUCKET/$NAME" \
    -i "$AK" -k "$SK" --region "$REGION" -e "$ENDPOINT_PUBLIC" \
    -f -j "$JOBS"
  t3="$(date +%s.%N)"
  up_dur="$(echo "$t3 - $t2" | bc)"
  local up_speed; up_speed="$(echo "scale=2; ($tar_bytes/1048576)/$up_dur" | bc)"

  hr; ok "上传完成"
  printf '  对象:       oss://%s/%s\n' "$BUCKET" "$NAME"
  printf '  大小:       %s\n' "$(human "$tar_bytes")"
  printf '  打包耗时:   %s\n' "$(fmt_dur "$pack_dur")"
  printf '  传输耗时:   %s  (%s MB/s)\n' "$(fmt_dur "$up_dur")" "$up_speed"
  printf '  合计耗时:   %s\n' "$(fmt_dur "$(echo "$pack_dur + $up_dur" | bc)")"
  info "本地 tar 暂存于 $TARFILE,确认无误后可手动删除。"
}

# ============================================================
# 子命令 3: download — 下载并解压
# ============================================================
do_download() {
  need_ossutil
  local AK="${1:-${OSS_AK:-}}" SK="${2:-${OSS_SK:-}}" NAME="${3:-}" DEST="${4:-}" NET="${5:-}"

  hr; info "== 从 OSS 下载并解压 =="
  ask_secret AK "请输入 AccessKey ID"
  ask_secret SK "请输入 AccessKey Secret"
  ask NAME "请输入要下载的源 tar 文件名 (OSS 上的对象名)"
  [[ "$NAME" == *.tar ]] || NAME="${NAME}.tar"
  ask DEST "请输入解压目标目录" "/home/newapi/new-api/data/postgres"
  ask NET  "网络类型 (intranet=内网 / internet=外网)" "intranet"

  local ENDPOINT
  case "$NET" in
    intranet|内网) ENDPOINT="$ENDPOINT_INTERNAL" ;;
    internet|外网) ENDPOINT="$ENDPOINT_PUBLIC" ;;
    *) err "未知网络类型: $NET (应为 intranet 或 internet)"; exit 1 ;;
  esac

  local TARFILE="/tmp/$NAME"
  info "源对象:   oss://$BUCKET/$NAME"
  info "endpoint: $ENDPOINT ($NET)"
  info "目标目录: $DEST"
  mkdir -p "$DEST"

  # --- 下载计时 ---
  info "开始下载 (并发 $JOBS) ..."
  local t0 t1 dl_dur
  t0="$(date +%s.%N)"
  OSSUTIL cp "oss://$BUCKET/$NAME" "$TARFILE" \
    -i "$AK" -k "$SK" --region "$REGION" -e "$ENDPOINT" \
    -f -j "$JOBS"
  t1="$(date +%s.%N)"
  dl_dur="$(echo "$t1 - $t0" | bc)"
  local tar_bytes; tar_bytes="$(stat -c %s "$TARFILE")"
  local dl_speed; dl_speed="$(echo "scale=2; ($tar_bytes/1048576)/$dl_dur" | bc)"
  ok "下载完成: $(human "$tar_bytes"),耗时 $(fmt_dur "$dl_dur") ($dl_speed MB/s)"

  # --- 解压计时 ---
  # tar 包内顶层为 postgres/,解压到 DEST 的父目录可使内容落到 DEST 下;
  # 若 DEST 本身就叫 postgres,则解压到其父目录,合并到位。
  local base parent
  base="$(basename "$DEST")"
  parent="$(dirname "$DEST")"
  info "开始解压到 $DEST ..."
  local t2 t3 ex_dur
  t2="$(date +%s.%N)"
  if [[ "$base" == "postgres" ]]; then
    # 包内顶层目录是 postgres/,解压到父目录正好落入 DEST
    tar -xf "$TARFILE" -C "$parent"
  else
    # 目标目录名不是 postgres,strip 掉包内顶层目录,把内容直接铺到 DEST
    tar -xf "$TARFILE" -C "$DEST" --strip-components=1
  fi
  sync
  t3="$(date +%s.%N)"
  ex_dur="$(echo "$t3 - $t2" | bc)"

  hr; ok "下载并解压完成"
  printf '  源对象:     oss://%s/%s\n' "$BUCKET" "$NAME"
  printf '  目标目录:   %s\n' "$DEST"
  printf '  下载耗时:   %s  (%s MB/s)\n' "$(fmt_dur "$dl_dur")" "$dl_speed"
  printf '  解压耗时:   %s\n' "$(fmt_dur "$ex_dur")"
  printf '  合计耗时:   %s\n' "$(fmt_dur "$(echo "$dl_dur + $ex_dur" | bc)")"
  info "下载的 tar 暂存于 $TARFILE,确认无误后可手动删除。"
}

# ============================================================
# 入口
# ============================================================
ACTION="${1:-}"
shift || true
case "$ACTION" in
  install)  do_install "$@" ;;
  upload)   do_upload "$@" ;;
  download) do_download "$@" ;;
  ""|-h|--help) grep '^#' "$0" | sed 's/^# \{0,1\}//' ;;
  *) err "未知子命令: $ACTION (支持 install|upload|download)"; exit 1 ;;
esac
