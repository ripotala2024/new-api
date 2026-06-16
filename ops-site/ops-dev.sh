#!/usr/bin/env bash
# ops-dev.sh — 瘦套壳：转发到跨平台的 ops-dev.py（真正逻辑在 .py 里）。
#
# 保留此脚本只为兼容 Mac/Linux 上 `./ops-dev.sh <命令>` 的旧习惯。
# Windows 同事请直接用：python ops-dev.py <命令>
#
# 用法与 ops-dev.py 完全一致，例如：
#   ./ops-dev.sh up ops      只启动 ops-site
#   ./ops-dev.sh up main     启动主站前端 + 后端
#   ./ops-dev.sh status
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# 选择可用的 Python 解释器
if command -v python3 >/dev/null 2>&1; then
  PY=python3
elif command -v python >/dev/null 2>&1; then
  PY=python
else
  echo "未找到 python3/python，请先安装 Python 3。" >&2
  exit 1
fi

exec "$PY" "$SCRIPT_DIR/ops-dev.py" "$@"
