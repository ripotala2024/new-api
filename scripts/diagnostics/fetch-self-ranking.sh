#!/usr/bin/env bash
# fetch-self-ranking.sh — 批量拉取 /api/log/self/ranking 并保留完整请求日志
#
# 用法：
#   ./scripts/diagnostics/fetch-self-ranking.sh                          # 默认 10-20 ~ 10-27
#   ./scripts/diagnostics/fetch-self-ranking.sh 2026-10-20 2026-10-27
#   SCOPE=model ./scripts/diagnostics/fetch-self-ranking.sh              # 换维度
#   INCLUDE_MODELS=true ./scripts/diagnostics/fetch-self-ranking.sh      # 带模型明细
#
# 凭据取自项目根 .env：RANKING_ACCESS_TOKEN / RANKING_USER_ID
#
# 服务端强制单日查询，所以按天循环；全局并发上限只有 2，因此全程串行并对
# 429 退避重试。
set -uo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/../.." || exit 1

BASE_URL="${BASE_URL:-https://zyapi.xmsxb.com}"
START="${1:-2026-10-20}"
END="${2:-2026-10-27}"
SCOPE="${SCOPE:-token}"
PAGE_SIZE="${PAGE_SIZE:-100}"
INCLUDE_MODELS="${INCLUDE_MODELS:-false}"
HTTP_TIMEOUT="${HTTP_TIMEOUT:-300}"
EP="$BASE_URL/api/log/self/ranking"

envget() { [ -f .env ] && grep "^$1=" .env | tail -1 | cut -d= -f2- | tr -d '\r'; }
TOKEN="${RANKING_ACCESS_TOKEN:-$(envget RANKING_ACCESS_TOKEN)}"
USER_ID="${RANKING_USER_ID:-$(envget RANKING_USER_ID)}"

RED=$'\033[0;31m'; GRN=$'\033[0;32m'; YLW=$'\033[1;33m'; DIM=$'\033[2m'; NC=$'\033[0m'

if [ -z "$TOKEN" ] || [ -z "$USER_ID" ]; then
    echo "${RED}✗ .env 缺 RANKING_ACCESS_TOKEN / RANKING_USER_ID${NC}"
    exit 2
fi
command -v jq >/dev/null || { echo "${RED}✗ 缺少 jq${NC}"; exit 2; }

# ---- 输出目录 ----
OUT="${OUT:-./tmp/ranking-$START~$END}"
mkdir -p "$OUT/raw"
REQLOG="$OUT/requests.log"   # 每次请求一行：时间 状态 耗时 URL
: > "$REQLOG"

echo "区间 $START ~ $END   scope=$SCOPE   page_size=$PAGE_SIZE   明细=$INCLUDE_MODELS"
echo "输出 $OUT"

# next_day <YYYY-MM-DD> —— macOS 与 GNU date 两种写法都兼容
next_day() {
    date -v+1d -j -f %F "$1" +%F 2>/dev/null || date -d "$1 +1 day" +%F
}

# fetch <day> <page> <outfile> —— 串行请求 + 429 退避重试，
# 把请求流水写进 REQLOG。返回 0 表示拿到了 success:true 的响应。
fetch() {
    local day="$1" page="$2" dest="$3"
    local url="$EP?scope=$SCOPE&start_date=$day&end_date=$day&page=$page&page_size=$PAGE_SIZE&include_models=$INCLUDE_MODELS"
    local attempt=1 code took msg

    while [ "$attempt" -le 5 ]; do
        # 响应体落盘而非进变量：后面 jq 直接读文件，大响应也不占内存。
        #
        # 超时放到 300s：数据量大的用户冷查询实测可达 40s+（缓存未命中时
        # 走全量聚合），客户端先断开只会白占服务端 42 秒的信号量——请求仍在
        # 跑完并写缓存，重试反而更慢。宁可等，不要提前断。
        read -r code took < <(curl -sS -m "$HTTP_TIMEOUT" \
            -H "Authorization: Bearer $TOKEN" -H "New-Api-User: $USER_ID" \
            "$url" -o "$dest" -w '%{http_code} %{time_total}')

        printf '%s\t%s\t%ss\t第%d次\t%s\n' \
            "$(date '+%F %T')" "$code" "$took" "$attempt" \
            "${url/$EP/}" >> "$REQLOG"

        if [ "$code" = "200" ] && [ "$(jq -r '.success' "$dest" 2>/dev/null)" = "true" ]; then
            return 0
        fi

        msg=$(jq -r '.message // "非 JSON 响应"' "$dest" 2>/dev/null)
        # 并发上限（全站只有 2，含他人的导出请求）属可重试，退避后再来
        if [ "$code" = "429" ] || [[ "$msg" == *busy* ]]; then
            echo "    ${YLW}429 并发上限，${attempt}0s 后重试${NC}"
            sleep $((attempt * 10))
            attempt=$((attempt + 1))
            continue
        fi
        # 其余失败（400 参数错、401 鉴权错、SQL 错）重试无意义
        echo "    ${RED}失败 http=$code: $msg${NC}"
        return 1
    done
    echo "    ${RED}重试 5 次仍失败${NC}"
    return 1
}

# ---- 按天串行翻页 ----
DAY="$START"
DAYS=0; ROWS=0; FAILED=""

while :; do
    page=1
    day_rows=0
    while :; do
        dest="$OUT/raw/${DAY}_p${page}.json"
        printf '%s p%d ' "$DAY" "$page"
        if ! fetch "$DAY" "$page" "$dest"; then
            FAILED="$FAILED ${DAY}p${page}"
            break
        fi

        n=$(jq -r '.data | length' "$dest")
        total=$(jq -r '.pagination.total' "$dest")
        pages=$(jq -r '.pagination.total_pages' "$dest")
        printf '%s→ %d 行 (total=%s, 共%s页)%s\n' "$DIM" "$n" "$total" "$pages" "$NC"

        day_rows=$((day_rows + n))
        # 翻到空页或最后一页就停；两个条件都判，避免 total 口径变化时死循环
        [ "$n" -eq 0 ] && break
        [ "$page" -ge "$pages" ] && break
        page=$((page + 1))
    done

    ROWS=$((ROWS + day_rows))
    DAYS=$((DAYS + 1))

    [ "$DAY" = "$END" ] && break
    DAY=$(next_day "$DAY")
    # 跑过头的保护：日期算错时不至于无限请求下去
    [ "$DAYS" -gt 400 ] && { echo "${RED}✗ 超过 400 天，日期区间可能有误${NC}"; break; }
done

# ---- 合并与汇总 ----
# 逐日明细：带上日期，便于后续按天分析
jq -s '[.[] | select(.success == true) | .data[]]' "$OUT"/raw/*.json \
    > "$OUT/all-rows.json" 2>/dev/null

for f in "$OUT"/raw/*.json; do
    d=$(basename "$f" | cut -d_ -f1)
    jq --arg day "$d" '[.data[]? | {day: $day} + .]' "$f" 2>/dev/null
done | jq -s 'add // []' > "$OUT/by-day.json"

# 跨日汇总：同一令牌把 8 天的数据加总，按消耗倒序
jq '[group_by(.name)[] | {
      name: .[0].name,
      group: .[0].group,
      quota: (map(.quota) | add),
      original_quota: (map(.original_quota) | add),
      total_tokens: (map(.total_tokens) | add),
      request_count: (map(.request_count) | add),
      error_count: (map(.error_count) | add),
      days: length
    }] | sort_by(-.quota)' "$OUT/all-rows.json" > "$OUT/summary.json"

# CSV 方便直接丢进表格
{
    echo "名称,分组,消耗quota,原价quota,总token,请求数,错误数,出现天数"
    jq -r '.[] | [.name, .group, .quota, (.original_quota | floor),
                  .total_tokens, .request_count, .error_count, .days]
           | @csv' "$OUT/summary.json"
} > "$OUT/summary.csv"

echo
echo "${GRN}完成${NC} ${DAYS} 天，累计 ${ROWS} 行，请求 $(wc -l < "$REQLOG" | tr -d ' ') 次"
[ -n "$FAILED" ] && echo "${RED}失败分页:${FAILED}${NC}"
echo "  原始响应  $OUT/raw/*.json"
echo "  请求日志  $REQLOG"
echo "  逐日明细  $OUT/by-day.json"
echo "  跨日汇总  $OUT/summary.json  /  summary.csv"
echo
echo "${YLW}消耗 Top 10${NC}"
jq -r '.[:10][] | "  \(.quota)\t\(.request_count) 次\t\(.name)"' "$OUT/summary.json" \
    | column -t -s $'\t'

[ -z "$FAILED" ] || exit 1
