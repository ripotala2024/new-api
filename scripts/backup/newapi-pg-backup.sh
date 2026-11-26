#!/usr/bin/env bash
#
# new-api PostgreSQL 定时备份脚本
#   - 通过 kubectl exec 在 k3s 内的 postgres pod 上执行 pg_dump
#   - 备份压缩为 tar.gz 落到 /root/backup/newapi
#   - 自动清理超过 RETENTION_DAYS 天的旧压缩包
#
# 由系统 crontab 调度(凌晨 4 点),非交互运行。
#
# 用法:
#   直接运行:  ./scripts/backup/newapi-pg-backup.sh
#   定时任务:  crontab 加入一行(每天 04:07 执行)
#     7 4 * * * /path/to/repo/scripts/backup/newapi-pg-backup.sh >> /root/backup/newapi/cron.log 2>&1
#
# 在不同主机复用时,可用环境变量覆盖默认配置,例如:
#   NAMESPACE=other-ns PG_DB=mydb BACKUP_DIR=/data/backup RETENTION_DAYS=30 ./scripts/backup/newapi-pg-backup.sh
set -euo pipefail

# ---- 配置(均可通过环境变量覆盖,便于在不同主机复用)----
export KUBECONFIG="${KUBECONFIG:-/etc/rancher/k3s/k3s.yaml}"
KUBECTL="${KUBECTL:-$(command -v kubectl || echo /usr/local/bin/kubectl)}"
NAMESPACE="${NAMESPACE:-newapi-master}"
POD_SELECTOR="${POD_SELECTOR:-app=postgres}"
PG_USER="${PG_USER:-root}"
PG_DB="${PG_DB:-new-api}"
BACKUP_DIR="${BACKUP_DIR:-/root/backup/newapi}"
RETENTION_DAYS="${RETENTION_DAYS:-45}"

# ---- 准备 ----
TS="$(date +%Y%m%d_%H%M%S)"
mkdir -p "$BACKUP_DIR"
LOG_FILE="$BACKUP_DIR/backup.log"

log() { echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*" | tee -a "$LOG_FILE"; }

# 失败时清理半成品并记录
SQL_TMP="$BACKUP_DIR/.new-api_${TS}.sql"
ARCHIVE="$BACKUP_DIR/newapi_pg_${TS}.tar.gz"
cleanup_fail() {
    log "ERROR: 备份失败,清理半成品文件"
    rm -f "$SQL_TMP" "$ARCHIVE"
}
trap cleanup_fail ERR

log "==== 开始备份 (ns=$NAMESPACE db=$PG_DB) ===="

# ---- 定位运行中的 postgres pod ----
POD="$("$KUBECTL" -n "$NAMESPACE" get pod -l "$POD_SELECTOR" \
        --field-selector=status.phase=Running \
        -o jsonpath='{.items[0].metadata.name}')"
if [ -z "$POD" ]; then
    log "ERROR: 未找到 Running 状态的 postgres pod (ns=$NAMESPACE, selector=$POD_SELECTOR)"
    exit 1
fi
log "目标 pod: $POD"

# ---- pg_dump 导出 ----
"$KUBECTL" -n "$NAMESPACE" exec "$POD" -- \
    pg_dump -U "$PG_USER" -d "$PG_DB" --no-owner > "$SQL_TMP"

DUMP_SIZE="$(wc -c < "$SQL_TMP")"
if [ "$DUMP_SIZE" -lt 1024 ]; then
    log "ERROR: dump 文件异常小 (${DUMP_SIZE} bytes),判定失败"
    exit 1
fi
log "pg_dump 完成: ${DUMP_SIZE} bytes"

# ---- 压缩为 tar.gz(归档内使用稳定文件名,不含临时点前缀)----
tar -czf "$ARCHIVE" -C "$BACKUP_DIR" \
    --transform "s/.new-api_${TS}.sql/new-api_${TS}.sql/" \
    ".new-api_${TS}.sql"
rm -f "$SQL_TMP"

gzip -t "$ARCHIVE"
sha256sum "$ARCHIVE" > "$ARCHIVE.sha256"
log "压缩完成: $ARCHIVE ($(du -h "$ARCHIVE" | cut -f1))"

trap - ERR

# ---- 清理超过保留期的旧备份 ----
DELETED="$(find "$BACKUP_DIR" -maxdepth 1 -type f \
    \( -name 'newapi_pg_*.tar.gz' -o -name 'newapi_pg_*.tar.gz.sha256' \) \
    -mtime +"$RETENTION_DAYS" -print -delete | wc -l)"
log "清理 ${RETENTION_DAYS} 天前的旧备份: 删除 ${DELETED} 个文件"

log "==== 备份完成 ===="
