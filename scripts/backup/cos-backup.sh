#!/usr/bin/env bash
set -euo pipefail

# ============================================================
# COS 备份上传脚本
# 调用 manage.sh export 导出数据库，然后上传到腾讯云 COS
# 用法: bash scripts/backup/cos-backup.sh
# ============================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"
cd "$PROJECT_DIR"

# 加载 .env 和公共配置
[[ -f "$PROJECT_DIR/.env" ]] && { set -a; source "$PROJECT_DIR/.env"; set +a; }
source "$PROJECT_DIR/scripts/manage/common.sh"

# --- 前置检查 ---
if ! command -v coscli &>/dev/null; then
    print_error "coscli 未安装或不在 PATH 中"
    exit 1
fi

if [[ -z "$COS_BACKUP_BUCKET" ]]; then
    print_error "COS_BACKUP_BUCKET 未配置，请在 .env 或 common.sh 中设置"
    exit 1
fi

# --- 执行数据库导出 ---
print_step "正在执行数据库导出..."
bash "$PROJECT_DIR/manage.sh" export

# --- 找到最新的 zip 文件 ---
latest_zip=$(ls -t "$EXPORT_DIR"/*.zip 2>/dev/null | head -1)
if [[ -z "$latest_zip" ]]; then
    print_error "导出后未找到 zip 文件: $EXPORT_DIR"
    exit 1
fi

filename=$(basename "$latest_zip")
local_size=$(du -h "$latest_zip" | awk '{print $1}')
remote_path="${COS_BACKUP_BUCKET}${COS_BACKUP_PATH}/${filename}"

# --- 上传到 COS ---
print_step "正在上传到 COS: $remote_path"
if coscli cp "$latest_zip" "$remote_path"; then
    print_info "上传成功: $filename ($local_size) -> $remote_path"
    # 上传成功后删除本地文件
    rm -f "$latest_zip"
    print_info "已清理本地文件: $latest_zip"
else
    print_error "上传失败，本地文件已保留: $latest_zip"
    exit 1
fi
