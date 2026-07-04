#!/bin/sh
# 每轮：从中心 CH 反推本站已入库 max(id) 作为游标，增量拉本地 PG 新行，输出 NDJSON。
# 幂等自校正——游标以 CH 实际入库位置为准，崩溃/重启不漏读；重叠由 CH 去重键收敛。
set -eu
: "${SITE_NAME:?SITE_NAME required}"
: "${LOCAL_PG_DSN:?LOCAL_PG_DSN required}"
: "${CENTRAL_CH_ENDPOINT:?CENTRAL_CH_ENDPOINT required}"
LIMIT="${POLL_LIMIT:-5000}"

# 1) 按站反推游标（必须带 site 过滤：跨站 id 会重复）。CH 查询失败则跳过本轮，下周期重试。
if ! cursor=$(curl -sS --max-time 10 --data-binary \
  "SELECT ifNull(max(id),0) FROM logs.consume_log WHERE site='${SITE_NAME}'" \
  "${CENTRAL_CH_ENDPOINT}" 2>/dev/null); then
  exit 0
fi
# 查询成功但返回空/非数字 => 该站确实无数据（或首次启动），安全清零。
case "$cursor" in ''|*[!0-9]*) cursor=0 ;; esac

# 2) 本地 PG 增量取新行，每行一条 JSON = 一个事件（NDJSON）
psql "${LOCAL_PG_DSN}" -t -A -v ON_ERROR_STOP=1 -c \
"SELECT row_to_json(t) FROM (
   SELECT * FROM logs
   WHERE id > ${cursor} AND type IN (2,6)
   ORDER BY id
   LIMIT ${LIMIT}
 ) t"
