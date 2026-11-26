#!/usr/bin/env bash
# test-self-ranking.sh — GET /api/log/self/ranking 接口验收
#
# 用法：
#   ./scripts/diagnostics/test-self-ranking.sh              # 查 zyapi，今天
#   ./scripts/diagnostics/test-self-ranking.sh 2026-08-19   # 指定日期
#
# 凭据从项目根 .env 读取（.env 已在 .gitignore 中），需要两项：
#   RANKING_ACCESS_TOKEN=<个人设置页生成的系统访问令牌，不是渠道令牌 sk-xxx>
#   RANKING_USER_ID=<该令牌对应的用户 id>
set -uo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/../.." || exit 1

BASE_URL="${BASE_URL:-https://zyapi.xmsxb.com}"
DAY="${1:-$(date +%F)}"
EP="$BASE_URL/api/log/self/ranking"

# 只精确取需要的两个键，不整体 source .env：
# 一是避免把 SQL_DSN、registry 密码等无关凭据灌进环境；
# 二是 `. <(...)` 从进程替换读取时 bash 会丢掉最后一行。
envget() { [ -f .env ] && grep "^$1=" .env | tail -1 | cut -d= -f2- | tr -d '\r'; }
TOKEN="${RANKING_ACCESS_TOKEN:-$(envget RANKING_ACCESS_TOKEN)}"
UID_="${RANKING_USER_ID:-$(envget RANKING_USER_ID)}"

RED=$'\033[0;31m'; GRN=$'\033[0;32m'; YLW=$'\033[1;33m'; DIM=$'\033[2m'; NC=$'\033[0m'
PASS=0; FAIL=0; SKIP=0; BODY=""; CODE=""

if [ -z "$TOKEN" ] || [ -z "$UID_" ]; then
    echo "${RED}✗ 请在 .env 里补上：${NC}"
    echo "  RANKING_ACCESS_TOKEN=<系统访问令牌>"
    echo "  RANKING_USER_ID=<用户 id>"
    exit 2
fi

# ---- 工具 ----

# get <query> —— 带合法认证头发请求，结果写入 CODE / BODY
get() {
    local raw
    raw=$(curl -sS -m 60 -w $'\n%{http_code}' \
        -H "Authorization: Bearer $TOKEN" -H "New-Api-User: $UID_" \
        "$EP?$1" 2>&1)
    CODE="${raw##*$'\n'}"
    BODY="${raw%$'\n'*}"
}

jqv()  { printf '%s' "$BODY" | jq -r "$1" 2>/dev/null; }
ok()   { PASS=$((PASS+1)); printf '  %s✓%s %s\n' "$GRN" "$NC" "$1"; }
bad()  { FAIL=$((FAIL+1)); printf '  %s✗%s %s\n' "$RED" "$NC" "$1"
         printf '      %shttp=%s body=%s%s\n' "$DIM" "$CODE" "${BODY:0:200}" "$NC"; }
skip() { SKIP=$((SKIP+1)); printf '  %s-%s %s\n' "$YLW" "$NC" "$1"; }
eq()   { [ "$1" = "$2" ] && ok "$3" || bad "$3（期望 $2，实际 $1）"; }

echo "$EP  日期=$DAY  用户=$UID_"
Q="scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=50"

# ---- 预检：凭据不通就别往下跑，否则后面全是噪音 ----
get "$Q"
if [ "$(jqv '.success')" != "true" ]; then
    echo "${RED}✗ 凭据不可用: http=$CODE ${BODY:0:200}${NC}"
    exit 2
fi
TOTAL=$(jqv '.pagination.total'); TOTAL=${TOTAL//[^0-9]/}; TOTAL=${TOTAL:-0}
echo "${GRN}✓ 连通，total=$TOTAL${NC}"

# ---- 1. 认证 ----
echo "${YLW}1. 认证${NC}"

CODE=$(curl -sS -m 30 -o /dev/null -w '%{http_code}' "$EP?$Q")
eq "$CODE" "401" "无认证头 → 401"

CODE=$(curl -sS -m 30 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $TOKEN" "$EP?$Q")
eq "$CODE" "401" "缺 New-Api-User → 401"

CODE=$(curl -sS -m 30 -o /dev/null -w '%{http_code}' \
    -H "Authorization: Bearer $TOKEN" -H "New-Api-User: $((UID_ + 99999))" "$EP?$Q")
eq "$CODE" "401" "New-Api-User 与令牌不匹配 → 401"

# 令牌无效走业务失败路径：200 + success:false。客户端最容易误判的一处
BODY=$(curl -sS -m 30 -H "Authorization: Bearer bad-$RANDOM" -H "New-Api-User: $UID_" "$EP?$Q")
CODE=200
eq "$(jqv '.success')" "false" "令牌无效 → 200+success:false（必须判 body）"

# ---- 2. scope ----
echo "${YLW}2. scope${NC}"

for s in token group model; do
    get "scope=$s&start_date=$DAY&end_date=$DAY&page=1&page_size=50"
    eq "$(jqv '.success')" "true" "scope=$s 允许"
done
for s in user channel bogus; do
    get "scope=$s&start_date=$DAY&end_date=$DAY&page=1&page_size=50"
    eq "$CODE/$(jqv '.message')" "400/invalid scope" "scope=$s 拒绝"
done
get "start_date=$DAY&end_date=$DAY&page=1"
eq "$CODE" "400" "缺 scope → 400"

# ---- 3. 时间范围（分页模式强校验，防全表扫描）----
echo "${YLW}3. 时间范围${NC}"

NEXT=$(date -v+1d -j -f %F "$DAY" +%F 2>/dev/null || date -d "$DAY +1 day" +%F)

get "scope=token&page=1"
eq "$CODE" "400" "缺 start_date/end_date → 400"

get "scope=token&start_date=$DAY&page=1"
eq "$CODE" "400" "只给 start_date → 400"

get "scope=token&start_date=$DAY%2010%3A00%3A00&end_date=$DAY%2023%3A59%3A59&page=1"
eq "$CODE" "400" "start_date 非 00:00:00 → 400"

get "scope=token&start_date=$DAY&end_date=$NEXT&page=1"
eq "$CODE" "400" "跨度超一天 → 400（拉长周期须按天循环）"

get "scope=token&start_date=2026%2F08%2F19&end_date=$DAY&page=1"
eq "$CODE" "400" "非法日期格式 → 400"

# 单日三种等价写法必须取到同一区间，否则按天翻页会重复计数
sig() { printf '%s|%s' "$(jqv '.pagination.total')" \
        "$(jqv '.data[0] | "\(.name):\(.quota)"')"; }

if [ "$TOTAL" = "0" ]; then
    skip "无数据，三种等价写法无法比对"
else
    get "scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=50"; A=$(sig)
    get "scope=token&start_date=$DAY%2000%3A00%3A00&end_date=$DAY%2023%3A59%3A59&page=1&page_size=50"; B=$(sig)
    get "scope=token&start_date=$DAY%2000%3A00%3A00&end_date=$NEXT%2000%3A00%3A00&page=1&page_size=50"; C=$(sig)
    eq "$B" "$A" "纯日期 == 显式 00:00:00~23:59:59"
    eq "$C" "$A" "次日 00:00:00 归一到 23:59:59"
fi

# ---- 4. 响应结构与分页 ----
echo "${YLW}4. 响应结构与分页${NC}"

get "$Q"
eq "$(jqv '.data | type')" "array" "data 是数组"
eq "$(jqv '.pagination.page')" "1" "pagination.page 回显"
eq "$(jqv '.pagination.page_size')" "50" "pagination.page_size 回显"

PAGES=$(jqv '.pagination.total_pages'); PAGES=${PAGES//[^0-9]/}; PAGES=${PAGES:-0}

if [ "$TOTAL" = "0" ]; then
    skip "无数据，跳过排序/字段/翻页断言"
else
    eq "$PAGES" "$(( (TOTAL + 49) / 50 ))" "total_pages == ceil(total/page_size)"
    eq "$(jqv '[.data[].quota] | . == (sort | reverse)')" "true" "data 按 quota 倒序"
    eq "$(jqv '.data[0] | ["name","quota","original_quota","prompt_tokens",
        "completion_tokens","total_tokens","request_count","error_count",
        "error_rate","avg_use_time"] - keys | join(",")')" "" "首行字段齐全"
fi

get "scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=0"
eq "$(jqv '.pagination.page_size')" "50" "page_size=0 回退 50"
get "scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=500"
eq "$(jqv '.pagination.page_size')" "100" "page_size>100 截断 100"

# page<=0 退化非分页模式：无 pagination 字段，时间校验也不生效
get "scope=token&start_date=$DAY&end_date=$DAY&page=0"
eq "$(jqv '.success')/$(jqv 'has("pagination")')" "true/false" "page=0 退化非分页模式"

# 翻页不重不漏：逐页翻的结果须等于单页一次取到的
if [ "$TOTAL" -le 2 ]; then
    skip "数据不足（total=${TOTAL}），跳过翻页一致性"
else
    get "scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=2"
    TWO=$(jqv '[.data[] | "\(.name):\(.quota)"] | join("|")')
    get "scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=1"
    P1=$(jqv '.data[0] | "\(.name):\(.quota)"'); T1=$(jqv '.pagination.total')
    get "scope=token&start_date=$DAY&end_date=$DAY&page=2&page_size=1"
    P2=$(jqv '.data[0] | "\(.name):\(.quota)"'); T2=$(jqv '.pagination.total')

    eq "$P1|$P2" "$TWO" "逐页翻与单页取一致（无重复/遗漏）"
    eq "$T2" "$T1" "total 翻页过程中稳定"

    # 越界页须返回空数组而非报错，否则客户端循环无法终止
    get "scope=token&start_date=$DAY&end_date=$DAY&page=$((PAGES + 5))&page_size=50"
    eq "$(jqv '.success')/$(jqv '.data | length')" "true/0" "越界页返回空数组"
fi

# ---- 5. include_models ----
echo "${YLW}5. include_models${NC}"

get "scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=50&include_models=true"
HAS=$(jqv '.data[0] | has("model_details")')

if [ "$HAS" != "true" ]; then
    skip "首行无 model_details（无数据或该行纯错误日志），跳过明细断言"
else
    ok "scope=token&include_models=true 返回 model_details"

    # 明细求和须等于主行 quota。明细按 (token_id, group) 聚合而主行多了
    # token_name，令牌改名的历史日志会让同键多行共享明细，先排除再比。
    DUP=$(jqv '[.data[] | "\(.id)/\(.group)"] | length - (unique | length)')
    if [ "$DUP" != "0" ]; then
        skip "存在 (id,group) 重复行（令牌改名历史），明细求和不适用"
    else
        # quota=0 的行（纯错误日志）没有明细，排除
        DIFFS=$(jqv '[.data[] | select(.quota != 0)
            | select((.model_details // [] | map(.quota) | add // 0) != .quota)
            | "\(.name):主\(.quota)≠明细\(.model_details // [] | map(.quota) | add // 0)"] | join("; ")')
        [ -z "$DIFFS" ] && ok "各行 model_details.quota 求和 == 主行 quota" \
                        || bad "明细与主行金额不一致: ${DIFFS:0:200}"
    fi

    # 只有字面量 true 开启；1/TRUE 均视为关闭
    for v in 1 TRUE yes; do
        get "scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=50&include_models=$v"
        eq "$(jqv '.data[0] | has("model_details")')" "false" "include_models=$v 视为关闭"
    done
fi

# 非 token 维度静默忽略，不得报错
get "scope=model&start_date=$DAY&end_date=$DAY&page=1&page_size=50&include_models=true"
eq "$(jqv '.success')" "true" "scope=model 下 include_models 静默忽略"

# ---- 6. 数据隔离 ----
echo "${YLW}6. 数据隔离${NC}"

if [ "$TOTAL" = "0" ]; then
    skip "无数据，越权用例无法验证"
else
    # 普通用户只能看自己：传 username 想窥探他人必须无效
    get "$Q"; SELF=$(sig)
    get "$Q&username=admin"
    eq "$(sig)" "$SELF" "传 username 不改变结果（无法窥探他人）"

    get "scope=token&start_date=$DAY&end_date=$DAY&page=1&page_size=100"
    N=$(jqv '[.data[].user_name] | map(select(. != null and . != "")) | unique | length')
    [ "${N:-0}" -le 1 ] && ok "返回行仅含单一用户" \
                        || bad "出现 $N 个不同 user_name，疑似越权"
fi

# ---- 7. 并发限流（服务端信号量默认 2）----
echo "${YLW}7. 并发限流${NC}"

TMP=$(mktemp -d)
for i in 1 2 3 4 5; do
    curl -sS -m 60 -o /dev/null -w '%{http_code}' \
        -H "Authorization: Bearer $TOKEN" -H "New-Api-User: $UID_" \
        "$EP?$Q&include_models=true" > "$TMP/$i" 2>/dev/null &
done
wait
CODES=$(cat "$TMP"/* | tr '\n' ' '); rm -rf "$TMP"

# 只认 200（放行）与 429（被挡）；其他码说明并发下出了岔子
BADC=""
for c in $CODES; do
    case "$c" in 200|429) ;; *) BADC="$BADC $c" ;; esac
done
[ -z "$BADC" ] && ok "并发 5 次状态码均为 200/429（${CODES}）" \
               || bad "并发下非预期状态码:${BADC}（全部: ${CODES}）"
case "$CODES" in
    *429*) echo "    ${DIM}已触发并发上限，客户端须串行翻页 + 退避重试${NC}" ;;
esac

printf '\n%s通过 %d  失败 %d  跳过 %d%s\n' "$YLW" "$PASS" "$FAIL" "$SKIP" "$NC"
[ "$FAIL" -eq 0 ] || exit 1
