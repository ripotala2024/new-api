#!/usr/bin/env bash
#
# pg-oss-transfer.sh — PG 数据目录 打包/上传/下载解压 一体化工具 (基于 ossutil v2)
#
# 子命令:
#   install                 下载并安装 ossutil v2 (独立步骤)
#   test     [AK] [SK] [intranet|internet]    检测凭证连通性与读/写/删权限(写小文件后自动清理)
#   upload   [AK] [SK] [文件名]    打包 ./data/postgres 为 tar 并上传到 OSS,打印打包/传输耗时
#   download [AK] [SK] [源tar] [目标目录] [intranet|internet]   从 OSS 拉取 tar 并恢复 PG 数据(k3s)
#   rollback [目标目录]     列出历史备份 (.bak-*) 并选择一个回滚:停机->换回备份->重启
#   clean    [目标目录]     清理工作目录里的临时 tar 与历史备份目录 (.bak-* / .rollback-aside-*)
#
# 说明:
#   - 所有需要但未通过参数传入的值,脚本会以向导方式提示输入(AK/SK 输入时隐藏)。
#   - OSS 固定配置: bucket=lingmiao-qianyi, region=cn-beijing (北京)。可用环境变量覆盖。
#   - 上传默认走公网 endpoint;下载默认走内网 endpoint(更快、省流量,适合同地域 ECS)。
#   - 大 tar 的临时存放目录默认在真实磁盘 (PV 同分区),不放 /tmp:本机 /tmp 是 tmpfs
#     内存盘 (仅几 GB),放 6GB 级 tar 会报"磁盘不足"。可用 OSS_WORK_DIR 覆盖工作目录。
#     upload/download 均会在动手前预检该目录空间,不足时直接中止。
#   - download 恢复流程(适配本机 k3s + local-path PV 部署):
#       1) 未指定源 tar 时,列出 OSS 上所有 .tar 备份(按时间倒序)供选择;
#       2) 未指定目标目录时,自动探测 k3s 中 PG 数据 PV 的宿主机 PGDATA 目录;
#       3) 扫描 tar 内 PG_VERSION 自适应解压层级(不写死包内目录名);
#       4) kubectl scale PG 至 0 停机 -> 现有数据目录改名备份 -> 解压新数据 ->
#          chown 至容器 postgres uid/gid -> scale 回原副本数并等待就绪。
#   - k3s 相关默认值可用环境变量覆盖: K8S_NAMESPACE / K8S_PG_DEPLOY / K8S_PG_PVC /
#     PG_DATA_SUBDIR / PG_UID / PG_GID。
#
# 示例:
#   ./scripts/backup/pg-oss-transfer.sh install
#   ./scripts/backup/pg-oss-transfer.sh test                                         # 向导式输入 AK/SK 后自检权限
#   ./scripts/backup/pg-oss-transfer.sh upload  LTAI_xxx  yyy  pg-20260623.tar      # 三参数直传
#   ./scripts/backup/pg-oss-transfer.sh upload                                       # 全向导
#   ./scripts/backup/pg-oss-transfer.sh download                                     # 全向导: 列表选 tar + 自动探测目标
#   ./scripts/backup/pg-oss-transfer.sh download LTAI_xxx yyy pg-20260623.tar "" intranet  # 指定 tar、目标自动探测
#   ./scripts/backup/pg-oss-transfer.sh rollback                                     # 全向导: 选历史备份回滚
#   ./scripts/backup/pg-oss-transfer.sh clean                                        # 清理临时 tar 与历史备份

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

# 临时工作目录:存放 6GB 级 tar。默认放真实磁盘 (PV 同分区),
# 避免落到 /tmp (本机为 tmpfs 内存盘,通常只有几 GB,会"磁盘不足")。
WORK_DIR="${OSS_WORK_DIR:-/var/lib/rancher/k3s/storage/.pg-oss-transfer}"

# ---------- k3s / PG 部署 (download 恢复用,可覆盖) ----------
K8S_NAMESPACE="${K8S_NAMESPACE:-newapi-master}"      # PG 所在 namespace
K8S_PG_DEPLOY="${K8S_PG_DEPLOY:-postgres}"           # PG Deployment 名
K8S_PG_PVC="${K8S_PG_PVC:-pg-data}"                  # PG 数据 PVC 名
PG_DATA_SUBDIR="${PG_DATA_SUBDIR:-pgdata}"           # PV 内 PGDATA 子目录 (容器 PGDATA=/var/lib/postgresql/data/pgdata)
PG_UID="${PG_UID:-999}"                              # 容器内 postgres uid (postgres:15 默认 999)
PG_GID="${PG_GID:-999}"                              # 容器内 postgres gid

# ---------- 输出函数 ----------
err()  { printf '\033[31m[错误]\033[0m %s\n' "$*" >&2; }
info() { printf '\033[36m[信息]\033[0m %s\n' "$*"; }
ok()   { printf '\033[32m[完成]\033[0m %s\n' "$*"; }
hr()   { printf '\033[90m%s\033[0m\n' "------------------------------------------------------------"; }

human() { numfmt --to=iec --suffix=B "$1" 2>/dev/null || echo "${1}B"; }

# 确保工作目录存在,并校验其所在分区是否够放预期大小的 tar。
# 用法: ensure_workdir <需要的字节数,可空>
ensure_workdir() {
  local need="${1:-0}"
  mkdir -p "$WORK_DIR" 2>/dev/null || { err "无法创建工作目录: $WORK_DIR (可用 OSS_WORK_DIR 覆盖)"; exit 1; }
  local avail; avail="$(df -PB1 "$WORK_DIR" 2>/dev/null | awk 'NR==2{print $4}')"
  local fstype; fstype="$(df -PT "$WORK_DIR" 2>/dev/null | awk 'NR==2{print $2}')"
  info "工作目录:   $WORK_DIR (分区可用 $(human "${avail:-0}")${fstype:+, 类型 $fstype})"
  if [[ "$fstype" == "tmpfs" ]]; then
    err "工作目录位于 tmpfs (内存盘),不适合存放大 tar。请用 OSS_WORK_DIR 指向真实磁盘目录。"
    exit 1
  fi
  if [[ -n "$avail" && "$need" -gt 0 ]]; then
    # 预留 5% 余量
    local need_pad; need_pad="$(awk -v n="$need" 'BEGIN{printf "%d", n*1.05}')"
    if (( avail < need_pad )); then
      err "空间不足: 需要约 $(human "$need_pad") (含余量),$WORK_DIR 仅剩 $(human "$avail")。"
      err "请清理空间,或用 OSS_WORK_DIR 指向更大的分区。"
      exit 1
    fi
  fi
}

fmt_dur() {  # 输入秒(可带小数),输出友好格式
  awk -v s="$1" 'BEGIN{ m=int(s/60); r=s-m*60; printf "%d分%05.2f秒 (共 %.2f 秒)", m, r, s }'
}

# 两个 date +%s.%N 时间戳相减,输出秒(带小数)
elapsed() { awk -v a="$1" -v b="$2" 'BEGIN{ printf "%.3f", b-a }'; }

# 计算传输速度 MB/s:字节数 / 秒
mbps() { awk -v b="$1" -v d="$2" 'BEGIN{ if(d<=0){print "0.00"} else {printf "%.2f", (b/1048576)/d} }'; }

need_ossutil() {
  if ! command -v ossutil >/dev/null 2>&1 && [[ ! -x "$INSTALL_BIN" ]]; then
    err "未找到 ossutil,请先运行: $0 install"
    exit 1
  fi
}
OSSUTIL() {
  if command -v ossutil >/dev/null 2>&1; then ossutil "$@"; else "$INSTALL_BIN" "$@"; fi
}

# 探测 k3s 中 PG 数据 PV 在宿主机上的 PGDATA 目录:
#   PVC -> spec.volumeName(PV) -> PV.spec.local.path -> 追加 PGDATA 子目录
# 成功时把结果写到 stdout;探测失败返回非 0(调用方再走默认/向导)。
detect_pg_pv() {
  command -v kubectl >/dev/null 2>&1 || return 1
  local pvname pvpath
  pvname="$(kubectl get pvc "$K8S_PG_PVC" -n "$K8S_NAMESPACE" -o jsonpath='{.spec.volumeName}' 2>/dev/null)" || return 1
  [[ -n "$pvname" ]] || return 1
  pvpath="$(kubectl get pv "$pvname" -o jsonpath='{.spec.local.path}' 2>/dev/null)" || return 1
  [[ -n "$pvpath" ]] || return 1
  printf '%s/%s' "$pvpath" "$PG_DATA_SUBDIR"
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
  # 回显遮蔽值与长度,便于确认输入是否正确
  printf '  \033[90m%s = %s (长度 %d)\033[0m\n' "$__prompt" "$(mask "$__cur")" "${#__cur}"
}

# 发起请求前回显全部参数并等待确认(回车继续 / 输入 n 取消)
confirm_go() {
  hr
  printf '\033[33m请核对以上参数。\033[0m'
  local _ans
  read -r -p "确认无误并继续? [回车=继续 / n=取消]: " _ans || true
  case "${_ans,,}" in
    n|no|q|quit) err "已取消。"; exit 1 ;;
  esac
}

# ============================================================
# 子命令 1: install
# ============================================================

# 按检测到的包管理器给出安装某依赖的命令提示
pkg_install_hint() {  # pkg_install_hint <包名>
  local pkg="$1"
  if   command -v dnf     >/dev/null 2>&1; then echo "dnf install -y $pkg"
  elif command -v yum     >/dev/null 2>&1; then echo "yum install -y $pkg"
  elif command -v apt-get >/dev/null 2>&1; then echo "apt-get install -y $pkg"
  elif command -v apk     >/dev/null 2>&1; then echo "apk add $pkg"
  elif command -v zypper  >/dev/null 2>&1; then echo "zypper install -y $pkg"
  else echo "(请用系统包管理器安装 $pkg)"; fi
}

# 解压 zip 到目标目录,自动选择可用工具:unzip -> python3 -> bsdtar -> jar
# 成功返回 0,无任何可用工具或解压失败返回非 0。
unzip_file() {  # unzip_file <zip文件> <目标目录>
  local zip="$1" dest="$2"
  if command -v unzip >/dev/null 2>&1; then
    unzip -o -q "$zip" -d "$dest" && return 0
  fi
  if command -v python3 >/dev/null 2>&1; then
    info "未找到 unzip,改用 python3 解压 ..."
    python3 -c 'import sys,zipfile; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])' "$zip" "$dest" && return 0
  fi
  if command -v bsdtar >/dev/null 2>&1; then
    info "未找到 unzip,改用 bsdtar 解压 ..."
    bsdtar -xf "$zip" -C "$dest" && return 0
  fi
  if command -v jar >/dev/null 2>&1; then
    info "未找到 unzip,改用 jar 解压 ..."
    ( cd "$dest" && jar xf "$zip" ) && return 0
  fi
  return 1
}

do_install() {
  hr; info "下载并安装 ossutil v2 ..."
  local tmp; tmp="$(mktemp -d)"
  info "下载: $OSSUTIL_URL"
  curl -fSL --progress-bar -o "$tmp/ossutil.zip" "$OSSUTIL_URL"
  if ! unzip_file "$tmp/ossutil.zip" "$tmp"; then
    rm -rf "$tmp"
    err "解压失败:未找到可用的解压工具 (unzip / python3 / bsdtar / jar)。"
    err "请安装其一后重试,例如: $(pkg_install_hint unzip)"
    exit 1
  fi
  local bin; bin="$(find "$tmp" -name ossutil -type f | head -1)"
  [[ -n "$bin" ]] || { rm -rf "$tmp"; err "解压后未找到 ossutil 二进制"; exit 1; }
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

  local TARFILE="$WORK_DIR/$NAME"
  info "源目录:   $SRC_DIR"
  info "tar 文件: $TARFILE"
  info "目标:     oss://$BUCKET/$NAME  (region=$REGION, endpoint=$ENDPOINT_PUBLIC)"
  # 打包前按源目录大小预检工作目录空间(tar 体积约等于源目录)
  local src_bytes; src_bytes="$(du -sb "$SRC_DIR" | awk '{print $1}')"
  ensure_workdir "$src_bytes"
  confirm_go

  # --- 打包计时 ---
  info "开始打包 (原始 $(human "$src_bytes")) ..."
  local t0 t1 pack_dur
  t0="$(date +%s.%N)"
  tar -cf "$TARFILE" -C "$(dirname "$SRC_DIR")" "$(basename "$SRC_DIR")" 2>/dev/null || true
  t1="$(date +%s.%N)"
  pack_dur="$(elapsed "$t0" "$t1")"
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
  up_dur="$(elapsed "$t2" "$t3")"
  local up_speed; up_speed="$(mbps "$tar_bytes" "$up_dur")"

  hr; ok "上传完成"
  printf '  对象:       oss://%s/%s\n' "$BUCKET" "$NAME"
  printf '  大小:       %s\n' "$(human "$tar_bytes")"
  printf '  打包耗时:   %s\n' "$(fmt_dur "$pack_dur")"
  printf '  传输耗时:   %s  (%s MB/s)\n' "$(fmt_dur "$up_dur")" "$up_speed"
  printf '  合计耗时:   %s\n' "$(fmt_dur "$(awk -v a="$pack_dur" -v b="$up_dur" 'BEGIN{print a+b}')")"
  info "本地 tar 暂存于 $TARFILE,确认无误后可手动删除。"
}

# ============================================================
# 子命令 3: download — 下载并解压
# ============================================================

# 列出 bucket 下所有 .tar 对象,按修改时间倒序,交互选择一个,结果写到 stdout。
# 参数: AK SK ENDPOINT
choose_tar() {
  local AK="$1" SK="$2" ENDPOINT="$3"
  local -a CRED=(-i "$AK" -k "$SK" --region "$REGION" -e "$ENDPOINT")
  info "列举 oss://$BUCKET/ 下的 tar 备份 ..." >&2
  # ossutil ls --format ... 各版本字段不一,这里用通用文本输出再解析:
  #   典型行: 2026-06-23 23:42:16 +0800 CST   6442450944   Standard   <ETAG>   oss://bucket/pg-xxx.tar
  #   字段顺序: 日期 时间 时区 时区名 大小(纯数字) StorageClass ETAG 对象URL
  # 取出 "日期 时间"、对象名,以及对象名左侧第一个"纯数字"字段作为大小。
  local raw
  raw="$(OSSUTIL ls "oss://$BUCKET/" "${CRED[@]}" 2>/tmp/oss-ls.err)" || {
    err "列举失败:" >&2; sed 's/^/      /' /tmp/oss-ls.err >&2; rm -f /tmp/oss-ls.err; return 1
  }
  rm -f /tmp/oss-ls.err
  # 解析为 "时间戳<TAB>大小<TAB>对象名",仅保留 .tar,按时间倒序
  local parsed
  parsed="$(printf '%s\n' "$raw" | awk -v bucket="$BUCKET" '
    /oss:\/\// {
      obj=""; size="";
      # 从左到右扫描:第一个纯数字字段即大小(日期含-、时间含:、时区含+/字母,均被排除),
      # 末尾的 oss:// 字段即对象 URL。
      for (i=1;i<=NF;i++) {
        if ($i ~ /^oss:\/\//) obj=$i
        else if (size=="" && $i ~ /^[0-9]+$/) size=$i
      }
      sub("^oss://" bucket "/", "", obj)
      if (obj ~ /\.tar$/ && obj != "") {
        if (size=="") size="0"
        printf "%s %s\t%s\t%s\n", $1, $2, size, obj
      }
    }' | sort -r)"
  if [[ -z "$parsed" ]]; then
    err "未在 oss://$BUCKET/ 找到任何 .tar 备份。" >&2; return 1
  fi

  # 打印菜单
  hr >&2
  printf '\033[36m%s\033[0m\n' "可用备份 (按时间倒序):" >&2
  local -a NAMES=()
  local i=0 line ts sz obj
  while IFS=$'\t' read -r ts sz obj; do
    i=$((i+1)); NAMES+=("$obj")
    printf '  \033[33m%2d\033[0m) %-40s  %12s  %s\n' "$i" "$obj" "$(human "$sz" 2>/dev/null || echo "$sz")" "$ts" >&2
  done <<< "$parsed"
  hr >&2

  local sel
  while :; do
    read -r -p "请选择要恢复的备份序号 [1-$i]: " sel </dev/tty
    [[ "$sel" =~ ^[0-9]+$ ]] && (( sel>=1 && sel<=i )) && break
    err "无效序号,请输入 1-$i 之间的数字。" >&2
  done
  printf '%s' "${NAMES[$((sel-1))]}"
}

# 查询 OSS 对象大小(字节)。取不到时输出空串(预检会按"未知"放行)。
# 参数: AK SK ENDPOINT 对象名
oss_object_size() {
  local AK="$1" SK="$2" ENDPOINT="$3" NAME="$4"
  local out
  out="$(OSSUTIL stat "oss://$BUCKET/$NAME" -i "$AK" -k "$SK" --region "$REGION" -e "$ENDPOINT" 2>/dev/null)" || return 0
  # stat 输出含一行 "Content-Length : 6442450944" (大小写/分隔符各版本略有差异)
  printf '%s\n' "$out" | awk 'tolower($0) ~ /content-length/ { for(i=1;i<=NF;i++) if($i ~ /^[0-9]+$/){print $i; exit} }'
}

# 扫描 tar,定位含 PG_VERSION 的目录,推导其在包内的层级深度(strip-components 值)。
# 输出: "<strip>\t<pgdata内前缀>",失败返回非 0。
detect_tar_strip() {
  local TARFILE="$1"
  local ver_path
  # 找到名为 .../PG_VERSION 或 PG_VERSION 的文件条目(取最浅的一个)
  ver_path="$(tar -tf "$TARFILE" 2>/dev/null | grep -E '(^|/)PG_VERSION$' \
              | awk '{print gsub(/\//,"/"), $0}' | sort -n | head -1 | sed 's/^[0-9]* //')"
  [[ -n "$ver_path" ]] || return 1
  # ver_path 形如 pgdata/PG_VERSION 或 postgres/pgdata/PG_VERSION 或 PG_VERSION
  local prefix strip
  prefix="$(dirname "$ver_path")"
  if [[ "$prefix" == "." ]]; then
    strip=0
  else
    # 前缀里的路径段数 = strip 级数
    strip="$(awk -v p="$prefix" 'BEGIN{n=split(p,a,"/"); print n}')"
  fi
  printf '%s\t%s' "$strip" "$prefix"
}

# 解析 download 恢复目标 PGDATA 目录:优先自动探测 k3s PV,失败回落默认值。
# 结果写到 stdout。
resolve_dest() {
  local detected; detected="$(detect_pg_pv || true)"
  if [[ -n "$detected" ]]; then printf '%s' "$detected"; else printf '%s' "/var/lib/postgresql/data/pgdata"; fi
}

# 停 PG (scale 0),把"恢复用的原副本数"写到 stdout(失败/非 k8s 返回非 0)。
pg_scale_down() {
  command -v kubectl >/dev/null 2>&1 || return 1
  kubectl get deploy "$K8S_PG_DEPLOY" -n "$K8S_NAMESPACE" >/dev/null 2>&1 || return 1
  local rep; rep="$(kubectl get deploy "$K8S_PG_DEPLOY" -n "$K8S_NAMESPACE" -o jsonpath='{.spec.replicas}' 2>/dev/null)"
  [[ "$rep" =~ ^[0-9]+$ ]] || rep=1
  info "停止 PG: scale deploy/$K8S_PG_DEPLOY -> 0 (原副本数 $rep) ..." >&2
  kubectl scale deploy "$K8S_PG_DEPLOY" -n "$K8S_NAMESPACE" --replicas=0 >/dev/null
  info "等待 PG pod 终止 ..." >&2
  kubectl wait --for=delete pod -l app="$K8S_PG_DEPLOY" -n "$K8S_NAMESPACE" --timeout=120s >/dev/null 2>&1 \
    || kubectl rollout status deploy "$K8S_PG_DEPLOY" -n "$K8S_NAMESPACE" --timeout=120s >/dev/null 2>&1 || true
  sleep 2
  printf '%s' "$rep"
}

# 恢复 PG 副本数并等待就绪。参数: 目标副本数
pg_scale_up() {
  local rep="$1"
  info "重启 PG: scale deploy/$K8S_PG_DEPLOY -> $rep ..."
  kubectl scale deploy "$K8S_PG_DEPLOY" -n "$K8S_NAMESPACE" --replicas="$rep" >/dev/null
  info "等待 PG 重新就绪 ..."
  kubectl rollout status deploy "$K8S_PG_DEPLOY" -n "$K8S_NAMESPACE" --timeout=180s \
    || err "PG rollout 未在超时内就绪,请用 kubectl logs 检查。"
}

# 列出与某 PGDATA 目录同级的备份目录 (<dir>.bak-YYYYmmdd-HHMMSS),按时间倒序写到 stdout。
list_backups() {  # list_backups <DEST>
  local dest="${1%/}"
  local parent base; parent="$(dirname "$dest")"; base="$(basename "$dest")"
  find "$parent" -maxdepth 1 -type d -name "${base}.bak-*" 2>/dev/null | sort -r
}

do_download() {
  need_ossutil
  local AK="${1:-${OSS_AK:-}}" SK="${2:-${OSS_SK:-}}" NAME="${3:-}" DEST="${4:-}" NET="${5:-}"

  hr; info "== 从 OSS 下载并恢复 PG 数据 =="
  ask_secret AK "请输入 AccessKey ID"
  ask_secret SK "请输入 AccessKey Secret"
  ask NET  "网络类型 (intranet=内网 / internet=外网)" "intranet"

  local ENDPOINT
  case "$NET" in
    intranet|内网) ENDPOINT="$ENDPOINT_INTERNAL" ;;
    internet|外网) ENDPOINT="$ENDPOINT_PUBLIC" ;;
    *) err "未知网络类型: $NET (应为 intranet 或 internet)"; exit 1 ;;
  esac

  # --- 选择源 tar:未用参数传入则列出 OSS 上的 tar 让用户选 ---
  if [[ -z "$NAME" ]]; then
    NAME="$(choose_tar "$AK" "$SK" "$ENDPOINT")" || exit 1
  fi
  [[ "$NAME" == *.tar ]] || NAME="${NAME}.tar"

  # --- 确定目标 PGDATA 目录:优先自动探测 k3s PV ---
  if [[ -z "$DEST" ]]; then
    local detected; detected="$(detect_pg_pv || true)"
    if [[ -n "$detected" ]]; then
      info "已自动探测到 k3s PG 数据目录: $detected"
      ask DEST "确认/修改恢复目标目录" "$detected"
    else
      info "未能自动探测 k3s PV (kubectl 不可用或未找到 PVC)。"
      ask DEST "请输入恢复目标 PGDATA 目录" "/var/lib/postgresql/data/pgdata"
    fi
  fi

  local TARFILE="$WORK_DIR/$NAME"
  hr
  info "源对象:     oss://$BUCKET/$NAME"
  info "endpoint:   $ENDPOINT ($NET)"
  info "目标目录:   $DEST"
  info "PG 部署:    deploy/$K8S_PG_DEPLOY -n $K8S_NAMESPACE (恢复期间将临时停机)"
  info "属主:       uid=$PG_UID gid=$PG_GID"
  # 查询对象大小并预检工作目录空间(避免 /tmp tmpfs 等小分区导致下载中途失败)
  local obj_bytes; obj_bytes="$(oss_object_size "$AK" "$SK" "$ENDPOINT" "$NAME")"
  ensure_workdir "${obj_bytes:-0}"
  printf '\033[33m%s\033[0m\n' "警告: 将停掉 PG、把现有数据目录改名备份、再用备份内容覆盖。"
  confirm_go

  # --- 下载计时 ---
  info "开始下载 (并发 $JOBS) ..."
  local t0 t1 dl_dur
  t0="$(date +%s.%N)"
  OSSUTIL cp "oss://$BUCKET/$NAME" "$TARFILE" \
    -i "$AK" -k "$SK" --region "$REGION" -e "$ENDPOINT" \
    -f -j "$JOBS"
  t1="$(date +%s.%N)"
  dl_dur="$(elapsed "$t0" "$t1")"
  local tar_bytes; tar_bytes="$(stat -c %s "$TARFILE")"
  local dl_speed; dl_speed="$(mbps "$tar_bytes" "$dl_dur")"
  ok "下载完成: $(human "$tar_bytes"),耗时 $(fmt_dur "$dl_dur") ($dl_speed MB/s)"

  # --- 扫描 tar 结构,推导 strip 级数(自适应任意打包层级) ---
  local strip prefix meta
  meta="$(detect_tar_strip "$TARFILE")" || {
    err "在 tar 内未找到 PG_VERSION,无法确认这是有效的 PGDATA 备份。"; exit 1
  }
  strip="${meta%%$'\t'*}"; prefix="${meta##*$'\t'}"
  info "tar 内 PGDATA 根: '${prefix}' (解压 strip-components=$strip)"

  # --- 停 PG (scale 0),记录原副本数 ---
  local restore_replicas use_k8s=0
  if restore_replicas="$(pg_scale_down)"; then
    use_k8s=1
  else
    err "未检测到可用的 kubectl/Deployment ($K8S_PG_DEPLOY@$K8S_NAMESPACE)。"
    err "为避免覆盖正在运行的数据库,已中止。请手动停止 PG 后重试,或检查 K8S_* 环境变量。"
    exit 1
  fi

  # --- 备份现有 pgdata、解压新数据 ---
  local t2 t3 ex_dur bak=""
  if [[ -e "$DEST" ]]; then
    bak="${DEST%/}.bak-$(date +%Y%m%d-%H%M%S)"
    info "备份现有目录: $DEST -> $bak"
    mv "$DEST" "$bak"
  fi
  mkdir -p "$DEST"

  info "开始解压到 $DEST (strip=$strip) ..."
  t2="$(date +%s.%N)"
  if [[ "$strip" -gt 0 ]]; then
    tar -xf "$TARFILE" -C "$DEST" --strip-components="$strip" "$prefix"
  else
    tar -xf "$TARFILE" -C "$DEST"
  fi
  # 恢复属主与权限,清理可能残留的运行态文件
  chown -R "$PG_UID:$PG_GID" "$DEST"
  chmod 700 "$DEST"
  rm -f "$DEST/postmaster.pid"
  sync
  t3="$(date +%s.%N)"
  ex_dur="$(elapsed "$t2" "$t3")"
  ok "解压完成,已设属主 $PG_UID:$PG_GID。"

  # --- 恢复 PG (scale 回原副本数) ---
  if [[ "$use_k8s" -eq 1 ]]; then
    pg_scale_up "$restore_replicas"
  fi

  hr; ok "下载并恢复完成"
  printf '  源对象:     oss://%s/%s\n' "$BUCKET" "$NAME"
  printf '  目标目录:   %s\n' "$DEST"
  [[ -n "$bak" ]] && printf '  旧数据备份: %s  (确认新库无误后可手动删除)\n' "$bak"
  printf '  下载耗时:   %s  (%s MB/s)\n' "$(fmt_dur "$dl_dur")" "$dl_speed"
  printf '  解压耗时:   %s\n' "$(fmt_dur "$ex_dur")"
  printf '  合计耗时:   %s\n' "$(fmt_dur "$(awk -v a="$dl_dur" -v b="$ex_dur" 'BEGIN{print a+b}')")"
  info "下载的 tar 暂存于 $TARFILE (可用 '$(basename "$0") clean' 清理)。"
  if [[ -n "$bak" ]]; then
    info "如恢复后发现异常,可一键回滚: $(basename "$0") rollback"
  fi
}

# ============================================================
# 子命令: rollback — 把某个 .bak-* 备份目录恢复回 PGDATA
# ============================================================
do_rollback() {
  local DEST="${1:-}"
  hr; info "== 回滚 PG 数据到历史备份 =="
  if [[ -z "$DEST" ]]; then
    DEST="$(resolve_dest)"
    ask DEST "确认/修改 PGDATA 目录" "$DEST"
  fi
  DEST="${DEST%/}"

  # 列出同级 .bak-* 备份
  local -a BAKS=()
  local b
  while IFS= read -r b; do [[ -n "$b" ]] && BAKS+=("$b"); done < <(list_backups "$DEST")
  if [[ "${#BAKS[@]}" -eq 0 ]]; then
    err "未找到任何备份目录: $(dirname "$DEST")/$(basename "$DEST").bak-*"; exit 1
  fi

  hr
  printf '\033[36m%s\033[0m\n' "可用备份 (按时间倒序):"
  local i=0
  for b in "${BAKS[@]}"; do
    i=$((i+1))
    printf '  \033[33m%2d\033[0m) %s  (%s)\n' "$i" "$b" "$(du -sh "$b" 2>/dev/null | awk '{print $1}')"
  done
  hr

  local sel
  while :; do
    read -r -p "请选择要回滚到的备份序号 [1-$i]: " sel </dev/tty
    [[ "$sel" =~ ^[0-9]+$ ]] && (( sel>=1 && sel<=i )) && break
    err "无效序号,请输入 1-$i 之间的数字。"
  done
  local BAK="${BAKS[$((sel-1))]}"

  info "目标目录:   $DEST"
  info "回滚自:     $BAK"
  printf '\033[33m%s\033[0m\n' "警告: 将停掉 PG,把当前 $DEST 移走,用上述备份覆盖。"
  confirm_go

  # 停机
  local restore_replicas use_k8s=0
  if restore_replicas="$(pg_scale_down)"; then
    use_k8s=1
  else
    err "未检测到可用的 kubectl/Deployment,已中止。请手动停止 PG 后重试。"; exit 1
  fi

  # 当前 DEST 先改名留存(失败可再换回),再把选中的备份改回 DEST
  if [[ -e "$DEST" ]]; then
    local aside="${DEST}.rollback-aside-$(date +%Y%m%d-%H%M%S)"
    info "移走当前目录: $DEST -> $aside"
    mv "$DEST" "$aside"
    info "当前数据已留存于 $aside (回滚确认无误后可删)。"
  fi
  info "恢复备份: $BAK -> $DEST"
  mv "$BAK" "$DEST"
  chown -R "$PG_UID:$PG_GID" "$DEST"
  chmod 700 "$DEST"
  rm -f "$DEST/postmaster.pid"
  sync

  [[ "$use_k8s" -eq 1 ]] && pg_scale_up "$restore_replicas"
  hr; ok "回滚完成: $DEST 已恢复为 $(basename "$BAK")。"
}

# ============================================================
# 子命令: clean — 清理临时 tar 与历史备份目录
# ============================================================
do_clean() {
  local DEST="${1:-}"
  hr; info "== 清理临时文件与历史备份 =="

  # 1) WORK_DIR 下的临时 tar
  local -a TARS=()
  local f
  if [[ -d "$WORK_DIR" ]]; then
    while IFS= read -r f; do [[ -n "$f" ]] && TARS+=("$f"); done \
      < <(find "$WORK_DIR" -maxdepth 1 -type f -name '*.tar' 2>/dev/null | sort)
  fi

  # 2) PGDATA 同级的 .bak-* / .rollback-aside-* 目录
  if [[ -z "$DEST" ]]; then DEST="$(resolve_dest)"; fi
  DEST="${DEST%/}"
  local parent base; parent="$(dirname "$DEST")"; base="$(basename "$DEST")"
  local -a DIRS=()
  local d
  while IFS= read -r d; do [[ -n "$d" ]] && DIRS+=("$d"); done \
    < <(find "$parent" -maxdepth 1 -type d \( -name "${base}.bak-*" -o -name "${base}.rollback-aside-*" \) 2>/dev/null | sort)

  if [[ "${#TARS[@]}" -eq 0 && "${#DIRS[@]}" -eq 0 ]]; then
    ok "没有可清理的临时 tar 或备份目录。"; return 0
  fi

  hr
  if [[ "${#TARS[@]}" -gt 0 ]]; then
    printf '\033[36m%s\033[0m\n' "临时 tar ($WORK_DIR):"
    for f in "${TARS[@]}"; do printf '  - %s  (%s)\n' "$f" "$(du -sh "$f" 2>/dev/null | awk '{print $1}')"; done
  fi
  if [[ "${#DIRS[@]}" -gt 0 ]]; then
    printf '\033[36m%s\033[0m\n' "历史备份目录 (同级 $parent):"
    for d in "${DIRS[@]}"; do printf '  - %s  (%s)\n' "$d" "$(du -sh "$d" 2>/dev/null | awk '{print $1}')"; done
  fi
  hr
  printf '\033[33m%s\033[0m\n' "警告: 删除后不可恢复。备份目录是回滚的唯一依据,确认新库无误再删。"
  confirm_go

  for f in "${TARS[@]}"; do info "删除 $f"; rm -f "$f"; done
  for d in "${DIRS[@]}"; do info "删除 $d"; rm -rf "$d"; done
  ok "清理完成。"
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

  # 公共参数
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

  # 1) 写权限 (PutObject)
  info "[1/4] 测试写入 (PutObject) ..."
  if OSSUTIL cp "$localf" "oss://$BUCKET/$key" "${CRED[@]}" -f >/dev/null 2>/tmp/oss-test.err; then
    ok "  写入成功"; pass=$((pass+1))
  else
    err "  写入失败:"; sed 's/^/      /' /tmp/oss-test.err >&2; fail=$((fail+1))
  fi

  # 2) 列举权限 (ListObjects) — 仅在写成功后才有意义
  if [[ "$fail" -eq 0 ]]; then
    info "[2/4] 测试列举 (ListObjects) ..."
    if OSSUTIL ls "oss://$BUCKET/$key" "${CRED[@]}" 2>/tmp/oss-test.err | grep -q "$key"; then
      ok "  列举成功"; pass=$((pass+1))
    else
      err "  列举失败:"; sed 's/^/      /' /tmp/oss-test.err >&2; fail=$((fail+1))
    fi

    # 3) 读权限 (GetObject)
    info "[3/4] 测试读取 (GetObject) ..."
    if OSSUTIL cp "oss://$BUCKET/$key" "$readback" "${CRED[@]}" -f >/dev/null 2>/tmp/oss-test.err \
       && diff -q "$localf" "$readback" >/dev/null 2>&1; then
      ok "  读取成功且内容一致"; pass=$((pass+1))
    else
      err "  读取失败或内容不一致:"; sed 's/^/      /' /tmp/oss-test.err >&2; fail=$((fail+1))
    fi

    # 4) 删除权限 (DeleteObject) — 同时清理测试对象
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
# 入口
# ============================================================
ACTION="${1:-}"
shift || true
case "$ACTION" in
  install)  do_install "$@" ;;
  test)     do_test "$@" ;;
  upload)   do_upload "$@" ;;
  download) do_download "$@" ;;
  rollback) do_rollback "$@" ;;
  clean)    do_clean "$@" ;;
  ""|-h|--help) grep '^#' "$0" | sed 's/^# \{0,1\}//' ;;
  *) err "未知子命令: $ACTION (支持 install|test|upload|download|rollback|clean)"; exit 1 ;;
esac
