#!/usr/bin/env bash
# 断流计费排查 —— 统一入口。
# 背景与结论见 ../docs/断流计费排查简报.md
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROBE_DIR="$SCRIPT_DIR/upstream_direct_probe"
CFG="$SCRIPT_DIR/probe_config.json"
EXAMPLE="$SCRIPT_DIR/probe_config.example.json"

usage() {
  cat <<'EOF'
用法: ./probe.sh <命令> [参数]

命令:
  init                        从模板生成 probe_config.json（首次使用）
  list                        列出配置中的可用渠道
  probe <渠道名> [normal|abort]
                              直连上游探测。默认 abort（收 N 个 chunk 后断流）；
                              normal 跑完整流并打印上游真实 usage。
  frames <渠道名> [mode]       同 probe，但开启 GODEBUG=http2debug=2，
                              把 h2 帧写到 frames.log 并高亮 RST_STREAM。
  local <new-api-token>       直连本地 new-api(:3000) 端到端硬断流复现。

示例:
  ./probe.sh init
  ./probe.sh list
  ./probe.sh probe dm-fox
  ./probe.sh probe packy normal
  ./probe.sh frames packy
  ./probe.sh local sk-xxxxxx

新增渠道：编辑 probe_config.json，在 channels 下加一项 { url, key, model }。
EOF
}

need_cfg() {
  if [[ ! -f "$CFG" ]]; then
    echo "缺少 ${CFG}，请先运行: ./probe.sh init" >&2
    exit 1
  fi
}

cmd="${1:-}"
case "$cmd" in
  init)
    if [[ -f "$CFG" ]]; then
      echo "已存在 ${CFG}，未覆盖。"
    else
      cp "$EXAMPLE" "$CFG"
      echo "已生成 ${CFG}，请填入各渠道真实 key（该文件已被 .gitignore 忽略）。"
    fi
    ;;
  list)
    need_cfg
    echo "可用渠道:"
    python3 -c "import json;[print(' -',k,'->',v['url']) for k,v in json.load(open('$CFG'))['channels'].items()]"
    ;;
  probe)
    need_cfg
    [[ -n "${2:-}" ]] || { echo "用法: ./probe.sh probe <渠道名> [normal|abort]" >&2; exit 1; }
    ( cd "$PROBE_DIR" && go run . "$2" "${3:-abort}" )
    ;;
  frames)
    need_cfg
    [[ -n "${2:-}" ]] || { echo "用法: ./probe.sh frames <渠道名> [mode]" >&2; exit 1; }
    log="$SCRIPT_DIR/frames.log"
    ( cd "$PROBE_DIR" && GODEBUG=http2debug=2 go run . "$2" "${3:-abort}" 2>"$log" )
    echo "--- h2 帧已写入 $log ---"
    grep -iE "wrote RST_STREAM|read HEADERS|proto|ErrCode" "$log" | head || true
    echo "--- RST_STREAM 是否发出 ---"
    grep -i "wrote RST_STREAM" "$log" || echo "(未发现 RST_STREAM)"
    ;;
  local)
    [[ -n "${2:-}" ]] || { echo "用法: ./probe.sh local <new-api-token>" >&2; exit 1; }
    python3 "$SCRIPT_DIR/abort_test.py" "$2"
    ;;
  ""|-h|--help|help)
    usage
    ;;
  *)
    echo "未知命令: $cmd" >&2
    usage
    exit 1
    ;;
esac
