#!/usr/bin/env bash
# gum shim — 纯 bash 替代 charmbracelet/gum，用于离线环境
# 支持 migrate.sh 用到的子命令: choose, confirm, style, spin

set -euo pipefail

cmd="${1:-}"; shift || true

case "$cmd" in

# ── gum choose ──
choose)
    header=""
    items=()
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --header) header="$2"; shift 2 ;;
            --header=*) header="${1#--header=}"; shift ;;
            -*) shift ;;  # 忽略其他 flag
            *)  items+=("$1"); shift ;;
        esac
    done
    [[ -n "$header" ]] && echo "$header" >&2
    for i in "${!items[@]}"; do
        printf "  %d) %s\n" $((i+1)) "${items[$i]}" >&2
    done
    while true; do
        read -rp "请选择 [1-${#items[@]}]: " n </dev/tty
        if [[ "$n" =~ ^[0-9]+$ ]] && (( n >= 1 && n <= ${#items[@]} )); then
            echo "${items[$((n-1))]}"
            exit 0
        fi
        echo "无效输入，请重试" >&2
    done
    ;;

# ── gum confirm ──
confirm)
    prompt="${*:-确认?}"
    # 去掉可能的 flag
    prompt="${prompt/--*/}"
    prompt="${prompt## }"
    read -rp "$prompt [Y/n] " ans </dev/tty
    if [[ "$ans" =~ ^[Nn]$ ]]; then
        exit 1
    fi
    exit 0
    ;;

# ── gum style ──
style)
    # 解析出文本内容，忽略所有 --flag 和 --flag=value / --flag value
    text_parts=()
    skip_next=false
    for arg in "$@"; do
        if $skip_next; then
            skip_next=false
            continue
        fi
        case "$arg" in
            --foreground|--background|--border|--border-foreground|--padding|--margin|--width|--align)
                skip_next=true ;;
            --foreground=*|--background=*|--border=*|--border-foreground=*|--padding=*|--margin=*|--width=*|--align=*)
                ;;
            --bold|--italic|--strikethrough|--underline|--faint)
                ;;
            *)
                text_parts+=("$arg") ;;
        esac
    done
    echo "${text_parts[*]}"
    ;;

# ── gum spin ──
spin)
    title="运行中..."
    cmd_args=()
    found_separator=false
    while [[ $# -gt 0 ]]; do
        if $found_separator; then
            cmd_args+=("$1"); shift
            continue
        fi
        case "$1" in
            --title) title="$2"; shift 2 ;;
            --title=*) title="${1#--title=}"; shift ;;
            --) found_separator=true; shift ;;
            --spinner|--spinner=*) shift ;;
            -*) shift ;;
            *) shift ;;
        esac
    done
    echo "$title" >&2
    if [[ ${#cmd_args[@]} -gt 0 ]]; then
        "${cmd_args[@]}"
    fi
    ;;

# ── 其他 ──
--version|version)
    echo "gum (bash shim) 0.0.1"
    ;;

*)
    echo "gum shim: 不支持的命令 '$cmd'" >&2
    exit 1
    ;;
esac
