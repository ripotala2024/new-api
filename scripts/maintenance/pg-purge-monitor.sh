#!/usr/bin/env bash
# ============================================================
# new-api 清理期间监控脚本(配合 scripts/maintenance/pg-purge-user39.sh 使用)
#
#   在 tmux 中长时间运行,每分钟采集一次并写入日志文件,
#   人不用一直盯屏,清理完成后可回看日志核对全程是否稳定。
#
#   采集内容:
#     1. PG 数据盘使用率 + pg_wal 目录大小(磁盘打满预警)
#     2. namespace 下所有 pod 状态 / 重启次数 / 是否被驱逐(Evicted)
#     3. 节点 DiskPressure / MemoryPressure / Ready 状态
#     4. 与磁盘/驱逐相关的近期 Warning 事件
#
#   任一异常(磁盘超阈值 / pod 非 Running / 被驱逐 / 节点 Pressure)
#   在终端高亮告警,同时日志里以 [ALERT] 标记,便于事后 grep。
#
#   支持 docker / k3s,Ctrl-C 停止。
# ============================================================
set -uo pipefail   # 注意:不加 -e,单次采集出错不应中断整个监控循环

# ---- 可调参数 ----
INTERVAL="${INTERVAL:-60}"                 # 采集间隔(秒)
DISK_WARN_PCT="${DISK_WARN_PCT:-75}"       # 磁盘使用率告警阈值
WAL_WARN_MB="${WAL_WARN_MB:-3072}"         # pg_wal 告警阈值(MB)
LOG_DIR="${LOG_DIR:-./purge-monitor-logs}" # 日志输出目录

# 环境自动检测:优先 k3s(生产)，回退 docker(本地)
if [[ -z "${PG_BACKEND:-}" ]]; then
  if command -v kubectl >/dev/null 2>&1 && kubectl cluster-info >/dev/null 2>&1; then
    PG_BACKEND="k3s"
  else
    PG_BACKEND="docker"
  fi
fi

PG_CONTAINER="${PG_CONTAINER:-new-api-dev-pg}"
NAMESPACE="${NAMESPACE:-newapi-master}"
POD_SELECTOR="${POD_SELECTOR:-app=postgres}"
KUBECTL="${KUBECTL:-kubectl}"
DATA_MOUNT="${DATA_MOUNT:-/var/lib/postgresql/data}"
K8S_POD=""

C_RED=$'\033[31m'; C_YEL=$'\033[33m'; C_GRN=$'\033[32m'; C_RST=$'\033[0m'
info() { echo "${C_GRN}[信息]${C_RST} $*"; }
warn() { echo "${C_YEL}[警告]${C_RST} $*" >&2; }
die()  { echo "${C_RED}[错误]${C_RST} $*" >&2; exit 1; }

# 解析后端并定位 postgres pod/容器
resolve_backend() {
  case "$PG_BACKEND" in
    docker)
      command -v docker >/dev/null || die "未找到 docker"
      docker ps --filter name="$PG_CONTAINER" --filter status=running --format "{{.Names}}" | grep -q "$PG_CONTAINER" || \
        die "容器 $PG_CONTAINER 未运行"
      ;;
    k3s)
      command -v "$KUBECTL" >/dev/null || die "未找到 kubectl"
      K8S_POD="$("$KUBECTL" -n "$NAMESPACE" get pod -l "$POD_SELECTOR" \
        -o jsonpath='{.items[?(@.status.phase=="Running")].metadata.name}' 2>/dev/null | awk '{print $1}')"
      [[ -n "$K8S_POD" ]] || die "未找到 Running 的 postgres pod (ns=$NAMESPACE selector=$POD_SELECTOR)"
      ;;
    *) die "未知后端 PG_BACKEND=$PG_BACKEND(应为 docker/k3s)";;
  esac
}

# 在 pg 容器内执行 shell
pg_shell() {
  local cmd="$1"
  case "$PG_BACKEND" in
    docker) docker exec "$PG_CONTAINER" bash -c "$cmd" 2>/dev/null;;
    k3s)    "$KUBECTL" -n "$NAMESPACE" exec "$K8S_POD" -- bash -c "$cmd" 2>/dev/null;;
  esac
}

disk_pct() { pg_shell "df --output=pcent '$DATA_MOUNT' 2>/dev/null | tail -1 | tr -dc '0-9'"; }
disk_avail() { pg_shell "df -h --output=avail '$DATA_MOUNT' 2>/dev/null | tail -1 | tr -d ' '"; }
wal_mb()   { pg_shell 'du -sm "$PGDATA/pg_wal" 2>/dev/null | cut -f1'; }

# k3s 专用:重新定位 pod(pod 可能因驱逐/重建而改名,监控必须能续上)
refresh_pg_pod() {
  [[ "$PG_BACKEND" != "k3s" ]] && return 0
  local p
  p="$("$KUBECTL" -n "$NAMESPACE" get pod -l "$POD_SELECTOR" \
    -o jsonpath='{.items[?(@.status.phase=="Running")].metadata.name}' 2>/dev/null | awk '{print $1}')"
  [[ -n "$p" ]] && K8S_POD="$p"
}

# 采集一次,写入日志。返回 0=正常 1=有告警
collect_once() {
  local ts alert=0 line
  ts="$(date '+%Y-%m-%d %H:%M:%S')"

  # --- 磁盘 / WAL ---
  refresh_pg_pod
  local d w avail
  d="$(disk_pct)"; d="${d:-NA}"
  w="$(wal_mb)";   w="${w:-NA}"
  avail="$(disk_avail)"; avail="${avail:-NA}"

  local disk_tag="OK"
  if [[ "$d" =~ ^[0-9]+$ && "$d" -ge "$DISK_WARN_PCT" ]]; then disk_tag="HIGH"; alert=1; fi
  local wal_tag="OK"
  if [[ "$w" =~ ^[0-9]+$ && "$w" -ge "$WAL_WARN_MB" ]]; then wal_tag="HIGH"; alert=1; fi

  line="[$ts] DISK used=${d}% avail=${avail} ($disk_tag) | WAL=${w}MB ($wal_tag)"
  echo "$line" | tee -a "$LOG_FILE"

  # --- pod 状态(k3s) ---
  if [[ "$PG_BACKEND" == "k3s" ]]; then
    local pods
    pods="$("$KUBECTL" -n "$NAMESPACE" get pods \
      -o jsonpath='{range .items[*]}{.metadata.name}{" phase="}{.status.phase}{" ready="}{.status.containerStatuses[0].ready}{" restarts="}{.status.containerStatuses[0].restartCount}{" reason="}{.status.reason}{"\n"}{end}' 2>/dev/null)"
    if [[ -z "$pods" ]]; then
      line="[$ts] [ALERT] 无法获取 pod 列表(kubectl 查询失败)"
      echo "$line" | tee -a "$LOG_FILE"; alert=1
    else
      while IFS= read -r p; do
        [[ -z "$p" ]] && continue
        # 非 Running / 非 ready / 被驱逐 => 告警
        if echo "$p" | grep -qiE 'phase=Running .*ready=true'; then
          echo "[$ts] POD $p" >> "$LOG_FILE"
        else
          line="[$ts] [ALERT] POD $p"
          echo "$line" | tee -a "$LOG_FILE"; alert=1
        fi
      done <<< "$pods"
    fi

    # --- 节点 Pressure ---
    local node_cond
    node_cond="$("$KUBECTL" get nodes \
      -o jsonpath='{range .items[*]}{.metadata.name}{"|"}{range .status.conditions[?(@.type=="DiskPressure")]}{.status}{end}{"|"}{range .status.conditions[?(@.type=="MemoryPressure")]}{.status}{end}{"|"}{range .status.conditions[?(@.type=="Ready")]}{.status}{end}{"\n"}{end}' 2>/dev/null)"
    while IFS='|' read -r node disk_p mem_p ready; do
      [[ -z "$node" ]] && continue
      if [[ "$disk_p" == "True" || "$mem_p" == "True" || "$ready" != "True" ]]; then
        line="[$ts] [ALERT] NODE $node DiskPressure=$disk_p MemoryPressure=$mem_p Ready=$ready"
        echo "$line" | tee -a "$LOG_FILE"; alert=1
      else
        echo "[$ts] NODE $node DiskPressure=$disk_p MemoryPressure=$mem_p Ready=$ready" >> "$LOG_FILE"
      fi
    done <<< "$node_cond"

    # --- 近期 Warning 事件(仅记录磁盘/驱逐相关) ---
    local evts
    evts="$("$KUBECTL" -n "$NAMESPACE" get events --field-selector type=Warning \
      -o jsonpath='{range .items[*]}{.lastTimestamp}{" "}{.reason}{" "}{.involvedObject.name}{" "}{.message}{"\n"}{end}' 2>/dev/null \
      | grep -iE 'evict|disk|free|space|OOM|FailedScheduling' | tail -5)"
    if [[ -n "$evts" ]]; then
      while IFS= read -r e; do
        [[ -z "$e" ]] && continue
        line="[$ts] [ALERT] EVENT $e"
        echo "$line" | tee -a "$LOG_FILE"; alert=1
      done <<< "$evts"
    fi
  fi

  return "$alert"
}

usage() {
  cat <<'EOF'
用法: scripts/maintenance/pg-purge-monitor.sh [--help]

清理期间监控脚本,建议在 tmux 中运行。每分钟采集一次并写入日志:
  · PG 数据盘使用率 + pg_wal 大小
  · namespace 下所有 pod 状态 / 重启 / 驱逐
  · 节点 DiskPressure / MemoryPressure / Ready
  · 磁盘/驱逐相关 Warning 事件

异常会在终端高亮,并在日志中以 [ALERT] 标记,事后可 grep 复查:
  grep '\[ALERT\]' purge-monitor-logs/*.log

可调参数(环境变量):
  INTERVAL=60           采集间隔秒数
  DISK_WARN_PCT=75      磁盘使用率告警阈值
  WAL_WARN_MB=3072      pg_wal 告警阈值(MB)
  LOG_DIR=./purge-monitor-logs   日志目录

连接参数:
  PG_BACKEND=docker|k3s / PG_CONTAINER / NAMESPACE / POD_SELECTOR / DATA_MOUNT

tmux 用法示例:
  tmux new -s purge-mon
  ./scripts/maintenance/pg-purge-monitor.sh
  # Ctrl-b d 脱离,tmux attach -t purge-mon 回看
EOF
}

main() {
  case "${1:-}" in
    -h|--help) usage; exit 0;;
    "" ) ;;
    * ) die "未知参数: $1";;
  esac

  resolve_backend
  mkdir -p "$LOG_DIR"
  LOG_FILE="$LOG_DIR/monitor-$(date '+%Y%m%d-%H%M%S').log"

  info "监控启动(后端=$PG_BACKEND 间隔=${INTERVAL}s)"
  info "日志文件: $LOG_FILE"
  info "阈值: 磁盘≥${DISK_WARN_PCT}% 或 WAL≥${WAL_WARN_MB}MB 告警 | Ctrl-C 停止"
  echo "# 监控开始 $(date '+%Y-%m-%d %H:%M:%S') 后端=$PG_BACKEND 间隔=${INTERVAL}s" >> "$LOG_FILE"

  trap 'echo; info "监控停止,日志已保存: $LOG_FILE"; echo "# 监控停止 $(date "+%Y-%m-%d %H:%M:%S")" >> "$LOG_FILE"; exit 0' INT TERM

  while true; do
    if collect_once; then
      :
    else
      warn "检测到异常(详见日志 [ALERT] 行)"
    fi
    sleep "$INTERVAL"
  done
}

main "$@"
