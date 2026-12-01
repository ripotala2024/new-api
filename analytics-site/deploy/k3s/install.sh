#!/usr/bin/env bash
set -euo pipefail
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
venv="${XDG_CACHE_HOME:-$HOME/.cache}/analytics-k3s-tui/prompt-toolkit-3.0.52"
tui_ready() {
  [[ -x "$venv/bin/python" ]] && "$venv/bin/python" -I -c 'import prompt_toolkit; assert prompt_toolkit.__version__ == "3.0.52"' 2>/dev/null
}

install_tui() (
  umask 077
  mkdir -p -- "$(dirname -- "$venv")" &&
    python3 -m venv "$venv" &&
    "$venv/bin/python" -I -m pip --isolated install --disable-pip-version-check --timeout 6 --retries 0 -r "$here/requirements-tui.txt"
)

case ${1:-} in
  --basic-tui)
    shift
    export ANALYTICS_INSTALLER_BASIC_TUI=1
    exec python3 -I "$here/install.py" "$@"
    ;;
  --enable-tui)
    shift
    tui_ready || install_tui
    ;;
  '')
    if (($# == 0)) && [[ ${ANALYTICS_INSTALLER_BASIC_TUI:-} != 1 && -t 0 && -t 1 && -n ${TERM:-} && ${TERM:-} != dumb ]] && ! tui_ready; then
      printf '%s\n' '首次启动：在独立 Python 环境安装增强菜单依赖…' >&2
      if ! install_tui; then
        printf '%s\n' '暂时无法安装增强菜单，已使用基础菜单；可用 --basic-tui 跳过安装。' >&2
        export ANALYTICS_INSTALLER_BASIC_TUI=1
      fi
    fi
    ;;
esac
if [[ ${ANALYTICS_INSTALLER_BASIC_TUI:-} != 1 ]] && tui_ready; then
  exec "$venv/bin/python" -I "$here/install.py" "$@"
fi
exec python3 -I "$here/install.py" "$@"
