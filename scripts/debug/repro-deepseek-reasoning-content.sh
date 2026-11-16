#!/usr/bin/env bash
#
# repro-deepseek-reasoning-content.sh
#
# ============================== 背景 ==============================
#
# 现象（2026-11 客户上报）：
#   通过中转站调用 DeepSeek thinking 模型（deepseek-v4.1-flash / deepseek-flash）
#   做多轮工具调用时，间歇性收到上游 400：
#
#     The `reasoning_content` in the thinking mode must be passed back to the API.
#
#   客户反馈直连 DeepSeek 官方一切正常，中转站约 20%-40% 的请求随机失败。
#   典型客户端是 Claude Code 一类走 Anthropic Messages 协议 + tools 的 agent。
#
# DeepSeek 官方契约（https://api-docs.deepseek.com/zh-cn/guides/thinking_mode/）：
#   携带 `tools` 参数的请求，后续所有轮次必须完整回传历史轮的 `reasoning_content`，
#   即使该轮模型没有实际发起工具调用。未正确回传则返回 400。
#   不带 `tools` 时 `reasoning_content` 可省略，传了也会被忽略。
#
# 本脚本定位到的根因（代码层面，已确证）：
#
#   触发条件是「Claude 协议进、OpenAI 协议出」的渠道。此时请求会过
#   service/convert.go:ClaudeToOpenAIRequest，而该函数遍历 assistant 消息
#   content 块的 switch（约 150 行起）只有 text / image / tool_use / tool_result
#   四个 case，**没有 case "thinking"**。客户端辛苦回传的 thinking 块在这里被
#   静默丢弃，转出的 OpenAI 请求里既无 reasoning_content 也无 thinking 块，
#   于是上游按「带 tools 却没回传思维链」判定，返回 400。
#
#   对称地，响应侧 content 数组里也没有 thinking 块（本脚本第 1 步可见），
#   客户端从一开始就拿不到思维链，更无从回传。
#
#   为什么间歇性而非必然失败：同一模型名下挂了多个渠道，只有命中
#   「转 OpenAI 格式」的渠道才失败；命中直连官方 /anthropic/v1/messages
#   原生端点的渠道（deepseek 适配器 GetRequestURL 的 RelayFormatClaude 分支）
#   则正常。所以失败率 ≈ 坏渠道的权重占比，呈概率分布。
#
#   注意：失败率与请求体无关 —— 回传 thinking 块与剥掉它失败率相同。
#   这恰恰说明问题在转发层，客户端怎么构造消息都救不了。
#
# 为什么代码没动却突然开始报错：
#   400 由上游 DeepSeek 返回（报文里带 DeepSeek 自己的 request_id），
#   是上游收紧了 thinking + tools 的校验。中转站这个丢弃 thinking 块的缺陷
#   一直存在，只是此前上游不校验、不报错，于是从未暴露。
#
# 判定结论：上游收紧校验触发了中转站侧长期存在的协议转换缺陷。
#   不是官方的 bug，也不是昨晚谁改了中转站代码。
#
# 不改代码的临时规避（见文末「临时规避」段）。
#
# ============================== 用法 ==============================
#
# 配置从脚本同目录的 .env 读取（已被仓库根 .gitignore 的 `.env` 覆盖，不会进版本库）：
#
#   cp scripts/debug/.env.example scripts/debug/.env   # 然后填入两个 key
#   scripts/debug/repro-deepseek-reasoning-content.sh
#
# .env 内容形如：
#   OFF_KEY=sk-官方key
#   REL_KEY=sk-中转站key
#
# 环境变量优先级高于 .env，可临时覆盖单项：
#   N=40 scripts/debug/repro-deepseek-reasoning-content.sh
#
# 可配置项（.env 或环境变量皆可）：
#   OFF_KEY    DeepSeek 官方 key（必填）
#   REL_KEY    中转站 key（必填）
#   OFF_URL    官方地址，默认 https://api.deepseek.com
#   REL_URL    中转站地址，默认 https://zyapi.xmsxb.com
#   OFF_MODEL  官方模型名，默认 deepseek-flash
#   REL_MODEL  中转站模型名，默认 deepseek-v4.1-flash
#   N          每组采样次数，默认 20（失败是概率性的，样本太小会看不出来）
#
# 预期输出形态（确认问题仍存在）：
#   第 1 步  官方 含thinking=N 无thinking=0 ；中转站 含thinking=0 无thinking=N
#   第 2 步  官方两组全 ok ；中转站三组都有一定比例的 400_REASONING_CONTENT
#
# 修复后应当是：第 1 步中转站也 100% 含 thinking，第 2 步中转站全 ok。
#
# ============================ 临时规避 ============================
#
# 都不需要改代码、不需要重新发版：
#
# 1）渠道改走 DeepSeek 官方 Anthropic 原生端点（推荐）
#    把该模型的渠道类型设为 deepseek（而非 openai 兼容类型）。
#    deepseek 适配器在 Claude 格式下会直连 %s/anthropic/v1/messages，
#    完全绕开 ClaudeToOpenAIRequest 这段有缺陷的转换。
#    本脚本实测该路径 30/30 全绿，且响应 100% 带 thinking 块。
#
# 2）给渠道打开「透传请求体」开关
#    渠道编辑页 → 透传请求体（channel setting 里的 pass_through_body_enabled），
#    或全局 PassThroughRequestEnabled。开启后 claude_handler 走透传分支
#    （relay/claude_handler.go:135 的条件取反），请求体原样转发，不再经过
#    ClaudeToOpenAIRequest。代价：请求体不再被改写，依赖改写的功能同时失效。
#
# 3）先摘掉坏渠道
#    失败率 ≈ 坏渠道权重占比。把「Claude 进 / OpenAI 出」的那些 deepseek
#    thinking 渠道临时禁用或权重调零，只留原生端点渠道，可立刻止血。
#
# 不要让客户端去掉 tools 或关 thinking 来规避 —— 那是降级而非修复。
#
# 根治需改代码：在 service/convert.go 的 content 块 switch 里补 case "thinking"，
# 把 thinking 块映射为 OpenAI 侧的 reasoning_content 回传上游（请求侧），
# 响应侧同时确保 thinking 块透出给客户端。
#
# 注意：只读探测，不写任何数据；会消耗少量 token 配额。

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${ENV_FILE:-$SCRIPT_DIR/.env}"

# 读取同目录 .env。已存在的环境变量优先，便于临时覆盖单项。
# 不用 `set -a; source` —— 避免 .env 里的命令被执行，也避免引号/空格解析歧义。
if [[ -f "$ENV_FILE" ]]; then
  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"                      # 容忍 CRLF
    [[ "$line" =~ ^[[:space:]]*(#|$) ]] && continue
    [[ "$line" == export[[:space:]]* ]] && line="${line#export }"
    [[ "$line" =~ ^[[:space:]]*([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*=(.*)$ ]] || continue
    key="${BASH_REMATCH[1]}"
    val="${BASH_REMATCH[2]}"
    val="${val#"${val%%[![:space:]]*}"}"      # 去首部空白
    val="${val%"${val##*[![:space:]]}"}"      # 去尾部空白
    # 剥掉成对引号
    if [[ "$val" == \"*\" && ${#val} -ge 2 ]]; then
      val="${val:1:${#val}-2}"
    elif [[ "$val" == \'*\' && ${#val} -ge 2 ]]; then
      val="${val:1:${#val}-2}"
    fi
    [[ -n "${!key-}" ]] && continue           # 环境变量已设置则不覆盖
    printf -v "$key" '%s' "$val"
    export "${key?}"
  done < "$ENV_FILE"
fi

if [[ -z "${OFF_KEY-}" || -z "${REL_KEY-}" ]]; then
  cat >&2 <<MSG
缺少 key。请在 $ENV_FILE 里填好 OFF_KEY / REL_KEY：

  cp "$SCRIPT_DIR/.env.example" "$ENV_FILE"

或直接用环境变量传入：
  OFF_KEY=sk-xxx REL_KEY=sk-yyy $0
MSG
  exit 1
fi

OFF_URL="${OFF_URL:-https://api.deepseek.com}"
REL_URL="${REL_URL:-https://zyapi.xmsxb.com}"
OFF_MODEL="${OFF_MODEL:-deepseek-flash}"
REL_MODEL="${REL_MODEL:-deepseek-v4.1-flash}"
N="${N:-20}"

# 第 2 步的 python 片段通过环境变量读取这些配置
export OFF_KEY REL_KEY OFF_URL REL_URL OFF_MODEL REL_MODEL N

TOOLS='[{"name":"get_weather","description":"查询城市天气","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]'
USER_MSG='必须用 get_weather 工具查北京天气。'

# 官方的 Anthropic 兼容端点挂在 /anthropic 前缀下，中转站直接是根路径
ant_call() {
  # $1=messages 端点前缀 $2=key $3=model
  curl -s -m 120 "$1/v1/messages" \
    -H "x-api-key: $2" \
    -H 'anthropic-version: 2023-06-01' \
    -H 'Content-Type: application/json' \
    -d "$(cat <<EOF
{
  "model": "$3",
  "max_tokens": 1024,
  "thinking": {"type": "enabled", "budget_tokens": 1024},
  "messages": [{"role": "user", "content": "$USER_MSG"}],
  "tools": $TOOLS
}
EOF
)"
}

count_thinking() {
  # $1=端点前缀 $2=key $3=model $4=标签
  local with=0 without=0 err=0 i out
  for ((i = 0; i < N; i++)); do
    out=$(ant_call "$1" "$2" "$3")
    if grep -q '"error"' <<<"$out"; then
      err=$((err + 1))
    elif grep -q '"type":"thinking"' <<<"$out"; then
      with=$((with + 1))
    else
      without=$((without + 1))
    fi
  done
  printf '%-40s 含thinking=%-3d 无thinking=%-3d 报错=%d\n' "$4" "$with" "$without" "$err"
}

echo "=== 第 1 步：单轮请求，看响应里有没有 thinking 块（这是根因）==="
count_thinking "$OFF_URL/anthropic" "$OFF_KEY" "$OFF_MODEL" "官方 $OFF_MODEL"
count_thinking "$REL_URL" "$REL_KEY" "$REL_MODEL" "中转站 $REL_MODEL"

echo
echo "=== 第 2 步：多轮工具调用，统计 400 失败率 ==="

# 用官方跑出一个带 thinking + tool_use 的真实第一轮，作为两边共用的历史上下文，
# 保证对照组的请求体逐字节一致，差异只来自服务端。
turn1=$(ant_call "$OFF_URL/anthropic" "$OFF_KEY" "$OFF_MODEL")

python3 - "$turn1" <<'PY'
import collections
import json
import os
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor

turn1 = json.loads(sys.argv[1])
tool_use = next(b for b in turn1["content"] if b["type"] == "tool_use")

TOOLS = [{"name": "get_weather", "description": "查询城市天气",
          "input_schema": {"type": "object", "properties": {"city": {"type": "string"}},
                           "required": ["city"]}}]
U = {"role": "user", "content": "必须用 get_weather 工具查北京天气。"}
# 对照：完整回传 thinking 块 vs 客户端剥掉 thinking 块
A = {"role": "assistant", "content": turn1["content"]}
A_STRIPPED = {"role": "assistant",
              "content": [b for b in turn1["content"] if b["type"] != "thinking"]}
R = {"role": "user", "content": [{"type": "tool_result",
                                  "tool_use_id": tool_use["id"], "content": "北京 晴 12℃"}]}


def call(url, key, model, assistant_msg, stream):
    body = {"model": model, "max_tokens": 1024, "tools": TOOLS, "stream": stream,
            "thinking": {"type": "enabled", "budget_tokens": 1024},
            "messages": [U, assistant_msg, R]}
    out = subprocess.run(
        ["curl", "-s", "-m", "120", url, "-H", f"x-api-key: {key}",
         "-H", "anthropic-version: 2023-06-01", "-H", "Content-Type: application/json",
         "-d", json.dumps(body, ensure_ascii=False)],
        capture_output=True, text=True).stdout
    if "reasoning_content` in the thinking mode" in out:
        return "400_REASONING_CONTENT"
    return "ERR" if '"error"' in out[:200] else "ok"


n = int(os.environ["N"])
off_url = os.environ["OFF_URL"] + "/anthropic/v1/messages"
rel_url = os.environ["REL_URL"] + "/v1/messages"
off_model, rel_model = os.environ["OFF_MODEL"], os.environ["REL_MODEL"]
off_key, rel_key = os.environ["OFF_KEY"], os.environ["REL_KEY"]

cases = [
    ("官方  回传thinking  非流式", off_url, off_key, off_model, A, False),
    ("官方  剥掉thinking  非流式", off_url, off_key, off_model, A_STRIPPED, False),
    ("中转站 回传thinking 非流式", rel_url, rel_key, rel_model, A, False),
    ("中转站 剥掉thinking 非流式", rel_url, rel_key, rel_model, A_STRIPPED, False),
    ("中转站 回传thinking 流式", rel_url, rel_key, rel_model, A, True),
]
for tag, url, key, model, asst, stream in cases:
    with ThreadPoolExecutor(5) as ex:
        res = list(ex.map(lambda _: call(url, key, model, asst, stream), range(n)))
    print(f"{tag:28s} {dict(collections.Counter(res))}")
PY
