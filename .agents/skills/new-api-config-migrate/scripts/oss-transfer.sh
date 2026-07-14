#!/usr/bin/env bash
#
# oss-transfer.sh — new-api 渠道/价格导出产物 打包/上传/下载解压 一体化工具 (基于 ossutil v2)
#
# 写法参考 scripts/pg-oss-transfer.sh,差异:
#   - bucket 固定为 lingmiao-newapi(可用 OSS_BUCKET 覆盖)
#   - 上传源是「导出产物目录」(默认 ./out),打成 tar 上传;不是 PG 数据目录
#
# 子命令:
#   install                 下载并安装 ossutil v2 (独立步骤)
#   test     [AK] [SK] [intranet|internet]    检测凭证连通性与读/写/删权限(写小文件后自动清理)
#   list     [AK] [SK] [intranet|internet]    列出 bucket 内的配置压缩包(按时间倒序)
#   upload   [AK] [SK] [文件名] [源目录]      打包源目录为 tar.gz 并上传到 OSS,打印打包/传输耗时
#   download [AK] [SK] [源包] [目标目录] [intranet|internet]   从 OSS 拉取压缩包并解压到目标目录
#
# 说明:
#   - 所有需要但未通过参数传入的值,脚本会以向导方式提示输入(AK/SK 输入时隐藏)。
#   - OSS 固定配置: bucket=lingmiao-newapi, region=cn-beijing (北京)。可用环境变量覆盖。
#   - 上传默认走公网 endpoint;下载默认走内网 endpoint(更快、省流量,适合同地域 ECS)。
#   - ⚠ 导出产物含明文 API 密钥,上传到 OSS 后请确保 bucket 访问受控,用完及时清理。
#
# 示例:
#   ./oss-transfer.sh install
#   ./oss-transfer.sh test
#   ./oss-transfer.sh upload LTAI_xxx yyy channels-20260624.tar ./out
#   ./oss-transfer.sh upload                                           # 全向导
#   ./oss-transfer.sh download LTAI_xxx yyy channels-20260624.tar ./restore intranet

set -euo pipefail

# 复用 _lib.sh 的依赖自动安装(require_cmd / _detect_pm 等)。本脚本仍用自有的
# err/info/ok 彩色输出;_lib.sh 只定义 log/die/require_cmd 等,无命名冲突,且
# 顶层仅定义函数与变量,在 set -euo pipefail 下 source 安全。
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=_lib.sh
. "$SCRIPT_DIR/_lib.sh"

# ---------- 固定 / 可覆盖配置 ----------
BUCKET="${OSS_BUCKET:-lingmiao-newapi}"
REGION="${OSS_REGION:-cn-beijing}"
ENDPOINT_PUBLIC="${OSS_ENDPOINT_PUBLIC:-oss-cn-beijing.aliyuncs.com}"
ENDPOINT_INTERNAL="${OSS_ENDPOINT_INTERNAL:-oss-cn-beijing-internal.aliyuncs.com}"
SRC_DIR_DEFAULT="${MIGRATE_OUT_DIR:-./out}"        # 上传时打包的源目录(导出产物)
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
  local s="$1" m r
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

# 遮蔽敏感字符串:保留头 4 尾 4,中间打码;过短则全部打码
mask() {
  local s="$1" n=${#1}
  if (( n <= 8 )); then
    printf '%*s' "$n" '' | tr ' ' '*'
  else
    printf '%s%s%s' "${s:0:4}" "$(printf '%*s' "$((n-8))" '' | tr ' ' '*')" "${s: -4}"
  fi
}

# 向导:读取隐藏值(AK/SK),读取后回显遮蔽值供核对
ask_secret() {  # ask_secret 变量名 "提示文字"
  local __var="$1" __prompt="$2" __cur
  __cur="${!__var:-}"
  if [[ -z "$__cur" ]]; then
    read -r -s -p "$__prompt: " __cur; echo
    printf -v "$__var" '%s' "$__cur"
  fi
  printf '  \033[90m%s = %s (长度 %d)\033[0m\n' "$__prompt" "$(mask "$__cur")" "${#__cur}"
}

# 发起请求前回显全部参数并等待确认
confirm_go() {
  hr
  printf '\033[33m请核对以上参数。\033[0m'
  local _ans
  read -r -p "确认无误并继续? [回车=继续 / n=取消]: " _ans || true
  _ans="$(printf '%s' "$_ans" | tr '[:upper:]' '[:lower:]')"
  case "$_ans" in
    n|no|q|quit) err "已取消。"; exit 1 ;;
  esac
}

# ============================================================
# 子命令 1: install
# ============================================================
do_install() {
  hr; info "下载并安装 ossutil v2 ..."
  require_cmd unzip   # 缺失则按平台自动安装(可设 MIGRATE_NO_AUTOINSTALL=1 关闭)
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
  require_cmd tar; require_cmd bc   # 打包/计时所需;缺失则自动安装
  local AK="${1:-${OSS_AK:-}}" SK="${2:-${OSS_SK:-}}" NAME="${3:-}" SRC="${4:-}"

  hr; info "== 上传到 OSS =="
  ask_secret AK "请输入 AccessKey ID"
  ask_secret SK "请输入 AccessKey Secret"
  [[ -z "$SRC" ]] && ask SRC "请输入要上传的压缩包文件或源目录" "$SRC_DIR_DEFAULT"
  [[ -e "$SRC" ]] || { err "源不存在: $SRC (可用 MIGRATE_OUT_DIR 覆盖默认值)"; exit 1; }

  # 源已是压缩包文件 -> 直接上传,沿用其文件名;源是目录 -> 打包成 tar.gz。
  local SRC_IS_FILE=0
  [[ -f "$SRC" ]] && SRC_IS_FILE=1

  if [[ -z "$NAME" ]]; then
    if [[ "$SRC_IS_FILE" -eq 1 ]]; then
      NAME="$(basename "$SRC")"
    else
      local def="new-api-config-$(date +%Y%m%d-%H%M%S).tar.gz"
      ask NAME "请输入上传后的压缩包文件名" "$def"
    fi
  fi
  case "$NAME" in
    *.tar.gz|*.tgz) ;;
    *.tar) NAME="${NAME}.gz" ;;
    *)     NAME="${NAME}.tar.gz" ;;
  esac

  local TARFILE pack_dur=0
  if [[ "$SRC_IS_FILE" -eq 1 ]]; then
    TARFILE="$SRC"
    info "源压缩包: $SRC (直接上传,不再打包)"
  else
    TARFILE="/tmp/$NAME"
    info "源目录:   $SRC"
    info "压缩包:   $TARFILE"
  fi
  info "目标:     oss://$BUCKET/$NAME  (region=$REGION, endpoint=$ENDPOINT_PUBLIC)"
  printf '\033[33m提示:导出产物含明文 API 密钥,请确保 bucket %s 访问受控。\033[0m\n' "$BUCKET"
  confirm_go

  # --- 打包计时(仅目录源)---
  if [[ "$SRC_IS_FILE" -eq 0 ]]; then
    local src_bytes; src_bytes="$(du -sk "$SRC" | awk '{print $1*1024}')"
    info "开始打包 (原始 $(human "$src_bytes")) ..."
    local t0 t1
    t0="$(date +%s.%N)"
    tar -czf "$TARFILE" -C "$(dirname "$SRC")" "$(basename "$SRC")"
    t1="$(date +%s.%N)"
    pack_dur="$(echo "$t1 - $t0" | bc)"
    local _pb; _pb="$(wc -c < "$TARFILE" 2>/dev/null | tr -d " ")"
    ok "打包完成: $(human "$_pb"),耗时 $(fmt_dur "$pack_dur")"
  fi
  local tar_bytes; tar_bytes="$(wc -c < "$TARFILE" 2>/dev/null | tr -d " ")"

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
  info "本地 tar 暂存于 $TARFILE,确认无误后可手动删除(含明文密钥)。"
}

# ============================================================
# 子命令 3: download — 下载并解压
# ============================================================
do_download() {
  need_ossutil
  require_cmd tar; require_cmd bc   # 解压/计时所需;缺失则自动安装
  local AK="${1:-${OSS_AK:-}}" SK="${2:-${OSS_SK:-}}" NAME="${3:-}" DEST="${4:-}" NET="${5:-}"

  hr; info "== 从 OSS 下载并解压 =="
  ask_secret AK "请输入 AccessKey ID"
  ask_secret SK "请输入 AccessKey Secret"
  ask NAME "请输入要下载的源压缩包文件名 (OSS 上的对象名)"
  case "$NAME" in
    *.tar.gz|*.tgz|*.tar) ;;
    *) NAME="${NAME}.tar.gz" ;;
  esac
  ask DEST "请输入解压目标目录" "./restore"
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
  confirm_go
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
  local tar_bytes; tar_bytes="$(wc -c < "$TARFILE" 2>/dev/null | tr -d " ")"
  local dl_speed; dl_speed="$(echo "scale=2; ($tar_bytes/1048576)/$dl_dur" | bc)"
  ok "下载完成: $(human "$tar_bytes"),耗时 $(fmt_dur "$dl_dur") ($dl_speed MB/s)"

  # --- 解压计时 ---
  # 包内顶层为 源目录名(如 out/),strip 掉顶层目录,把内容直接铺到 DEST。
  info "开始解压到 $DEST ..."
  local t2 t3 ex_dur
  t2="$(date +%s.%N)"
  tar -xf "$TARFILE" -C "$DEST" --strip-components=1
  sync
  t3="$(date +%s.%N)"
  ex_dur="$(echo "$t3 - $t2" | bc)"

  hr; ok "下载并解压完成"
  printf '  源对象:     oss://%s/%s\n' "$BUCKET" "$NAME"
  printf '  目标目录:   %s\n' "$DEST"
  printf '  下载耗时:   %s  (%s MB/s)\n' "$(fmt_dur "$dl_dur")" "$dl_speed"
  printf '  解压耗时:   %s\n' "$(fmt_dur "$ex_dur")"
  printf '  合计耗时:   %s\n' "$(fmt_dur "$(echo "$dl_dur + $ex_dur" | bc)")"
  info "下载的 tar 暂存于 $TARFILE,确认无误后可手动删除(含明文密钥)。"
  info "解压出的 JSON 可直接喂给: import-channels.sh <json> 或 import.sh <json>"
}

# ============================================================
# 子命令: fetch — 只下载原始压缩包(不解压)
# ============================================================
# 供 migrate.sh 导入流程使用:拿到压缩包后交给 import-all.sh 统一解压+导入,
# 由 import-all 负责把回滚备份抢救到压缩包旁,避免临时目录被清理时丢失备份。
# stdout: 下载到的本地压缩包路径(供调用方捕获);其余信息走 stderr。
do_fetch() {
  need_ossutil
  local AK="${1:-${OSS_AK:-}}" SK="${2:-${OSS_SK:-}}" NAME="${3:-}" DESTDIR="${4:-}" NET="${5:-}"

  hr >&2; info "== 从 OSS 下载压缩包(不解压)==" >&2
  ask_secret AK "请输入 AccessKey ID" >&2
  ask_secret SK "请输入 AccessKey Secret" >&2
  ask NAME "请输入要下载的源压缩包文件名 (OSS 上的对象名)" >&2
  case "$NAME" in
    *.tar.gz|*.tgz|*.tar) ;;
    *) NAME="${NAME}.tar.gz" ;;
  esac
  [[ -z "$DESTDIR" ]] && DESTDIR="$(mktemp -d)"
  ask NET "网络类型 (intranet=内网 / internet=外网)" "internet" >&2

  local ENDPOINT
  case "$NET" in
    intranet|内网) ENDPOINT="$ENDPOINT_INTERNAL" ;;
    internet|外网) ENDPOINT="$ENDPOINT_PUBLIC" ;;
    *) err "未知网络类型: $NET"; exit 1 ;;
  esac

  mkdir -p "$DESTDIR"
  local TARFILE="$DESTDIR/$NAME"
  info "源对象:   oss://$BUCKET/$NAME" >&2
  info "保存到:   $TARFILE  (endpoint=$ENDPOINT, $NET)" >&2

  OSSUTIL cp "oss://$BUCKET/$NAME" "$TARFILE" \
    -i "$AK" -k "$SK" --region "$REGION" -e "$ENDPOINT" \
    -f -j "$JOBS" >&2 \
    || { err "下载失败"; exit 1; }
  ok "下载完成: $TARFILE" >&2
  printf '%s\n' "$TARFILE"
}

# ============================================================
# 子命令: test — 检测 AK/SK 连通性与读/写/删权限
# ============================================================
do_test() {
  need_ossutil
  local AK="${1:-${OSS_AK:-}}" SK="${2:-${OSS_SK:-}}" NET="${3:-}"

  hr; info "== 检测 OSS 凭证与权限 =="
  ask_secret AK "请输入 AccessKey ID"
  ask_secret SK "请输入 AccessKey Secret"
  ask NET "网络类型 (intranet=内网 / internet=外网)" "internet"

  local ENDPOINT
  case "$NET" in
    intranet|内网) ENDPOINT="$ENDPOINT_INTERNAL" ;;
    internet|外网) ENDPOINT="$ENDPOINT_PUBLIC" ;;
    *) err "未知网络类型: $NET (应为 intranet 或 internet)"; exit 1 ;;
  esac

  local -a CRED=(-i "$AK" -k "$SK" --region "$REGION" -e "$ENDPOINT")
  local key="conn-test/.ossutil-pretest-$(date +%s)-$$.txt"
  local localf; localf="$(mktemp)"
  local readback; readback="$(mktemp)"
  printf 'ossutil permission probe @ %s\n' "$(date '+%F %T')" > "$localf"

  info "bucket:   $BUCKET"
  info "endpoint: $ENDPOINT ($NET)"
  info "测试对象: oss://$BUCKET/$key"
  confirm_go

  local pass=0 fail=0

  info "[1/4] 测试写入 (PutObject) ..."
  if OSSUTIL cp "$localf" "oss://$BUCKET/$key" "${CRED[@]}" -f >/dev/null 2>/tmp/oss-test.err; then
    ok "  写入成功"; pass=$((pass+1))
  else
    err "  写入失败:"; sed 's/^/      /' /tmp/oss-test.err >&2; fail=$((fail+1))
  fi

  if [[ "$fail" -eq 0 ]]; then
    info "[2/4] 测试列举 (ListObjects) ..."
    if OSSUTIL ls "oss://$BUCKET/$key" "${CRED[@]}" 2>/tmp/oss-test.err | grep -q "$key"; then
      ok "  列举成功"; pass=$((pass+1))
    else
      err "  列举失败:"; sed 's/^/      /' /tmp/oss-test.err >&2; fail=$((fail+1))
    fi

    info "[3/4] 测试读取 (GetObject) ..."
    if OSSUTIL cp "oss://$BUCKET/$key" "$readback" "${CRED[@]}" -f >/dev/null 2>/tmp/oss-test.err \
       && cmp -s "$localf" "$readback"; then
      ok "  读取成功且内容一致"; pass=$((pass+1))
    else
      err "  读取失败或内容不一致:"; sed 's/^/      /' /tmp/oss-test.err >&2; fail=$((fail+1))
    fi

    info "[4/4] 测试删除 (DeleteObject) 并清理 ..."
    if OSSUTIL rm "oss://$BUCKET/$key" "${CRED[@]}" -f >/dev/null 2>/tmp/oss-test.err; then
      ok "  删除成功 (测试对象已清理)"; pass=$((pass+1))
    else
      err "  删除失败 (请手动清理 oss://$BUCKET/$key):"; sed 's/^/      /' /tmp/oss-test.err >&2; fail=$((fail+1))
    fi
  else
    info "[2-4/4] 写入失败,跳过后续测试。"
  fi

  rm -f "$localf" "$readback" /tmp/oss-test.err

  hr
  if [[ "$fail" -eq 0 ]]; then
    ok "全部通过 ($pass/4):凭证有效,具备读/写/删权限,可正常 upload / download。"
  else
    err "未全部通过 (通过 $pass,失败 $fail)。请检查 AK/SK 是否正确、是否有 $BUCKET 的相应权限、以及网络类型选择。"
    exit 1
  fi
}

# ============================================================
# 子命令: list — 列出 bucket 内的配置压缩包(按时间倒序)
# ============================================================
# stdout: 纯文件名,每行一个,时间倒序(供 migrate.sh 捕获)
# stderr: 带编号的人类可读列表
do_list() {
  need_ossutil
  local AK="${1:-${OSS_AK:-}}" SK="${2:-${OSS_SK:-}}" NET="${3:-}"

  hr >&2; info "== 列出 OSS 配置压缩包 ==" >&2
  ask_secret AK "请输入 AccessKey ID" >&2
  ask_secret SK "请输入 AccessKey Secret" >&2
  ask NET "网络类型 (intranet=内网 / internet=外网)" "internet" >&2

  local ENDPOINT
  case "$NET" in
    intranet|内网) ENDPOINT="$ENDPOINT_INTERNAL" ;;
    internet|外网) ENDPOINT="$ENDPOINT_PUBLIC" ;;
    *) err "未知网络类型: $NET (应为 intranet 或 internet)"; exit 1 ;;
  esac

  local -a CRED=(-i "$AK" -k "$SK" --region "$REGION" -e "$ENDPOINT")

  # ossutil ls 列出对象;抽取 oss://bucket/<name> 中的对象名,只保留配置压缩包,
  # 按文件名(内嵌时间戳)倒序 => 最新在前。
  local names
  names="$(OSSUTIL ls "oss://$BUCKET/" "${CRED[@]}" 2>/tmp/oss-list.err \
    | grep -oE "oss://$BUCKET/[^[:space:]]+" \
    | sed "s#oss://$BUCKET/##" \
    | grep -E '\.(tar\.gz|tgz|tar)$' \
    | sort -r || true)"

  if [[ -z "$names" ]]; then
    err "bucket $BUCKET 内没有找到压缩包,或列举失败:"
    [[ -s /tmp/oss-list.err ]] && sed 's/^/    /' /tmp/oss-list.err >&2
    rm -f /tmp/oss-list.err
    exit 1
  fi
  rm -f /tmp/oss-list.err

  {
    hr
    info "bucket $BUCKET 内的配置压缩包(最新在前):"
    local i=1
    while IFS= read -r n; do
      printf '  %2d) %s\n' "$i" "$n"
      i=$((i+1))
    done <<< "$names"
    hr
  } >&2

  printf '%s\n' "$names"
}

# ============================================================
# 入口
# ============================================================
ACTION="${1:-}"
shift || true
case "$ACTION" in
  install)  do_install "$@" ;;
  test)     do_test "$@" ;;
  list)     do_list "$@" ;;
  upload)   do_upload "$@" ;;
  download) do_download "$@" ;;
  fetch)    do_fetch "$@" ;;
  ""|-h|--help) grep '^#' "$0" | sed 's/^# \{0,1\}//' ;;
  *) err "未知子命令: $ACTION (支持 install|test|list|upload|download|fetch)"; exit 1 ;;
esac
