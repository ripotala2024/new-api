#!/usr/bin/env bash
# tp-dev.sh — 瘦套壳：转发到跨平台的 tp-dev.py（真正逻辑在 .py 里）。
#
# 保留此脚本只为兼容 Mac/Linux 上 `./tp-dev.sh <命令>` 的习惯。
# Windows 同事请直接用：python tp-dev.py <命令>
#
# 用法与 tp-dev.py 完全一致，例如：
#   ./tp-dev.sh up            只启动 token-portal（:3003）
#   ./tp-dev.sh up all        后端 + 前端热更新（:5174）
#   ./tp-dev.sh status
#   ./tp-dev.sh logs token-portal
#   ./tp-dev.sh build
#   ./tp-dev.sh down
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if command -v python3 >/dev/null 2>&1; then
  PY=python3
elif command -v python >/dev/null 2>&1; then
  PY=python
else
  echo "未找到 python3/python，请先安装 Python 3。" >&2
  exit 1
fi

exec "$PY" "$SCRIPT_DIR/tp-dev.py" "$@"
