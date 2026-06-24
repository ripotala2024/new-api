#!/usr/bin/env bash
# 自包含测试：验证内网渠道地址订正的核心变换。不依赖 docker/库。
set -eu
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OLD_HOST="172.16.0.5:23000"
fail=0
check() { # desc expected actual
  if [ "$2" = "$3" ]; then printf 'PASS  %s\n' "$1"
  else printf 'FAIL  %s\n    期望: %s\n    实际: %s\n' "$1" "$2" "$3"; fail=1; fi
}

# 被测：输入规范化（与 import-channels.sh 中实现一致）
normalize_hostport() {
  local v="$1"
  v="${v#http://}"; v="${v#https://}"
  v="${v%/}"
  printf '%s' "$v"
}

# 被测：jq 替换表达式（与 import-channels.sh 中一致）
rewrite() { # input.json new_hp  -> stdout channels.json(替换后)
  jq -c --arg OLD "$OLD_HOST" --arg NEW "$2" \
    '[ .[] | .base_url = ((.base_url // "") | split($OLD) | join($NEW)) ]' "$1"
}
count_hits() { # input.json
  jq --arg OLD "$OLD_HOST" '[ .[] | select((.base_url // "")|contains($OLD)) ] | length' "$1"
}

work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
cat > "$work/ch.json" <<'JSON'
[ {"id":1,"name":"cch-a","base_url":"http://172.16.0.5:23000"},
  {"id":2,"name":"cch-b","base_url":"http://172.16.0.5:23000/v1"},
  {"id":3,"name":"openai","base_url":"https://api.openai.com"},
  {"id":4,"name":"null-url","base_url":null} ]
JSON

check "命中计数=2" "2" "$(count_hits "$work/ch.json")"
out=$(rewrite "$work/ch.json" "10.0.0.8:23000")
check "id1 只换host:port" "http://10.0.0.8:23000" "$(printf '%s' "$out"|jq -r '.[0].base_url')"
check "id2 保留path" "http://10.0.0.8:23000/v1" "$(printf '%s' "$out"|jq -r '.[1].base_url')"
check "id3 非命中不变" "https://api.openai.com" "$(printf '%s' "$out"|jq -r '.[2].base_url')"
check "id4 null兜底为空串" "" "$(printf '%s' "$out"|jq -r '.[3].base_url')"

# 点号不误匹配：构造一个不应命中的串
cat > "$work/dot.json" <<'JSON'
[ {"id":9,"name":"x","base_url":"http://172x16y0z5:23000"} ]
JSON
check "点号字面量不误命中" "0" "$(count_hits "$work/dot.json")"

# 输入规范化
check "剥离https前缀" "10.0.0.8:23000" "$(normalize_hostport https://10.0.0.8:23000)"
check "剥离尾斜杠" "10.0.0.8:23000" "$(normalize_hostport 10.0.0.8:23000/)"
check "纯host:port不变" "10.0.0.8:23000" "$(normalize_hostport 10.0.0.8:23000)"

[ "$fail" -eq 0 ] && { echo "全部通过"; exit 0; } || { echo "有失败"; exit 1; }
