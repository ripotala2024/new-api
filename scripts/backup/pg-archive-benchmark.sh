#!/usr/bin/env bash
#
# pg-archive-benchmark.sh — 压缩/解压 PG 磁盘映射目录并测量耗时
#
# 用途:
#   - 在源机器上把 docker-compose 的 PG 数据卷 (./data/postgres) 打包成压缩文件,
#     并测量压缩耗时、压缩比、吞吐量。
#   - 在目标机器上解压该文件,并测量解压耗时。
#
# 注意:
#   直接打包正在运行的 PG 物理数据目录得到的是“崩溃一致”快照,适合做性能基准;
#   若需要可恢复的备份,请加 --stop 在打包期间停止 postgres 容器,
#   或改用 pg_basebackup / pg_dump。
#
# 用法:
#   压缩:  ./scripts/backup/pg-archive-benchmark.sh compress [-m zstd|gzip|xz] [-l 级别] [-t 线程数] [-o 输出文件] [--stop] [源目录]
#   解压:  ./scripts/backup/pg-archive-benchmark.sh extract  -f 压缩文件 [-C 目标目录]
#
# 示例:
#   ./scripts/backup/pg-archive-benchmark.sh compress                       # 默认 zstd -19 多线程,打包 ./data/postgres
#   ./scripts/backup/pg-archive-benchmark.sh compress -m gzip -l 6          # 用 gzip 级别 6
#   ./scripts/backup/pg-archive-benchmark.sh compress --stop                # 先停 postgres 容器保证一致性
#   ./scripts/backup/pg-archive-benchmark.sh extract -f pg-xxx.tar.zst -C /tmp/restore

set -euo pipefail

# ---------- 默认参数 ----------
ACTION="${1:-}"
SRC_DIR="./data/postgres"
METHOD="zstd"
LEVEL=""              # 留空则用各压缩器的默认级别
THREADS="$(nproc 2>/dev/null || echo 1)"
OUTFILE=""
ARCHIVE=""
DEST_DIR="."
STOP_CONTAINER=0
PG_CONTAINER="postgres"   # docker-compose 中的容器名

# ---------- 工具函数 ----------
err()  { printf '\033[31m[错误]\033[0m %s\n' "$*" >&2; }
info() { printf '\033[36m[信息]\033[0m %s\n' "$*"; }
ok()   { printf '\033[32m[完成]\033[0m %s\n' "$*"; }

# 人类可读大小
human() {
  numfmt --to=iec --suffix=B "$1" 2>/dev/null || echo "${1}B"
}

# 计时:打印 hh:mm:ss 及总秒数
fmt_dur() {
  local s="$1"
  printf '%02d:%02d:%05.2f (共 %.2f 秒)' \
    "$(echo "$s/3600" | bc)" \
    "$(echo "$s%3600/60" | bc)" \
    "$(echo "$s%60" | bc -l)" \
    "$s"
}

# 根据方法选择压缩程序(支持多线程)
compressor_cmd() {
  case "$METHOD" in
    zstd)
      local lvl="${LEVEL:-19}"
      echo "zstd -${lvl} -T${THREADS} -c"
      ;;
    gzip)
      local lvl="${LEVEL:-6}"
      if command -v pigz >/dev/null 2>&1; then
        echo "pigz -${lvl} -p ${THREADS} -c"
      else
        echo "gzip -${lvl} -c"
      fi
      ;;
    xz)
      local lvl="${LEVEL:-6}"
      echo "xz -${lvl} -T${THREADS} -c"
      ;;
    *)
      err "未知压缩方法: $METHOD (支持 zstd|gzip|xz)"; exit 1 ;;
  esac
}

decompressor_cmd() {
  case "$1" in
    *.tar.zst|*.tzst) echo "zstd -d -T${THREADS} -c" ;;
    *.tar.gz|*.tgz)   command -v pigz >/dev/null 2>&1 && echo "pigz -d -p ${THREADS} -c" || echo "gzip -d -c" ;;
    *.tar.xz|*.txz)   echo "xz -d -T${THREADS} -c" ;;
    *) err "无法从文件名识别压缩格式: $1"; exit 1 ;;
  esac
}

ext_for_method() {
  case "$METHOD" in
    zstd) echo "tar.zst" ;;
    gzip) echo "tar.gz" ;;
    xz)   echo "tar.xz" ;;
  esac
}

# ---------- 参数解析 ----------
shift || true
while [[ $# -gt 0 ]]; do
  case "$1" in
    -m) METHOD="$2"; shift 2 ;;
    -l) LEVEL="$2"; shift 2 ;;
    -t) THREADS="$2"; shift 2 ;;
    -o) OUTFILE="$2"; shift 2 ;;
    -f) ARCHIVE="$2"; shift 2 ;;
    -C) DEST_DIR="$2"; shift 2 ;;
    --stop) STOP_CONTAINER=1; shift ;;
    -h|--help) grep '^#' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    -*) err "未知选项: $1"; exit 1 ;;
    *)  SRC_DIR="$1"; shift ;;
  esac
done

# ---------- 压缩 ----------
do_compress() {
  [[ -d "$SRC_DIR" ]] || { err "源目录不存在: $SRC_DIR"; exit 1; }

  if [[ -z "$OUTFILE" ]]; then
    OUTFILE="pg-archive-$(date +%Y%m%d-%H%M%S).$(ext_for_method)"
  fi

  local stopped=0
  if [[ "$STOP_CONTAINER" -eq 1 ]]; then
    if command -v docker >/dev/null 2>&1 && docker ps --format '{{.Names}}' | grep -qx "$PG_CONTAINER"; then
      info "停止容器 $PG_CONTAINER 以保证数据一致性..."
      docker stop "$PG_CONTAINER" >/dev/null
      stopped=1
    else
      info "未找到运行中的容器 $PG_CONTAINER,跳过停止步骤。"
    fi
  fi

  local src_bytes
  src_bytes="$(du -sb "$SRC_DIR" | awk '{print $1}')"
  info "源目录:       $SRC_DIR"
  info "原始大小:     $(human "$src_bytes")"
  info "压缩方法:     $METHOD (级别=${LEVEL:-默认}, 线程=$THREADS)"
  info "输出文件:     $OUTFILE"
  info "开始压缩..."

  local cmp; cmp="$(compressor_cmd)"
  local start end dur
  start="$(date +%s.%N)"
  # 用 tar 保留权限/属主;-C 取父目录,使包内为 postgres/ 而非绝对路径
  tar -cf - -C "$(dirname "$SRC_DIR")" "$(basename "$SRC_DIR")" | $cmp > "$OUTFILE"
  end="$(date +%s.%N)"
  dur="$(echo "$end - $start" | bc)"

  # 恢复容器
  if [[ "$stopped" -eq 1 ]]; then
    info "重新启动容器 $PG_CONTAINER..."
    docker start "$PG_CONTAINER" >/dev/null
  fi

  local out_bytes ratio speed
  out_bytes="$(stat -c %s "$OUTFILE")"
  ratio="$(echo "scale=2; $src_bytes / $out_bytes" | bc)"
  speed="$(echo "scale=2; ($src_bytes / 1048576) / $dur" | bc)"

  echo
  ok "压缩完成"
  printf '  原始大小:   %s\n' "$(human "$src_bytes")"
  printf '  压缩后:     %s\n' "$(human "$out_bytes")"
  printf '  压缩比:     %s : 1\n' "$ratio"
  printf '  耗时:       %s\n' "$(fmt_dur "$dur")"
  printf '  吞吐量:     %s MB/s (按原始大小计)\n' "$speed"
  printf '  输出文件:   %s\n' "$OUTFILE"
}

# ---------- 解压 ----------
do_extract() {
  [[ -n "$ARCHIVE" ]] || { err "请用 -f 指定压缩文件"; exit 1; }
  [[ -f "$ARCHIVE" ]] || { err "压缩文件不存在: $ARCHIVE"; exit 1; }
  mkdir -p "$DEST_DIR"

  local in_bytes dcmp
  in_bytes="$(stat -c %s "$ARCHIVE")"
  dcmp="$(decompressor_cmd "$ARCHIVE")"

  info "压缩文件:     $ARCHIVE ($(human "$in_bytes"))"
  info "解压目标:     $DEST_DIR"
  info "开始解压..."

  local start end dur
  start="$(date +%s.%N)"
  $dcmp "$ARCHIVE" | tar -xf - -C "$DEST_DIR"
  end="$(date +%s.%N)"
  dur="$(echo "$end - $start" | bc)"

  local out_bytes speed
  out_bytes="$(du -sb "$DEST_DIR" | awk '{print $1}')"
  speed="$(echo "scale=2; ($out_bytes / 1048576) / $dur" | bc)"

  echo
  ok "解压完成"
  printf '  压缩文件:   %s\n' "$(human "$in_bytes")"
  printf '  解压后:     %s (目标目录总量)\n' "$(human "$out_bytes")"
  printf '  耗时:       %s\n' "$(fmt_dur "$dur")"
  printf '  吞吐量:     %s MB/s (按解压后大小计)\n' "$speed"
}

# ---------- 入口 ----------
case "$ACTION" in
  compress) do_compress ;;
  extract)  do_extract ;;
  ""|-h|--help) grep '^#' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
  *) err "未知子命令: $ACTION (支持 compress|extract)"; exit 1 ;;
esac
