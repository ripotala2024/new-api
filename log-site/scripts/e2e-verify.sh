#!/usr/bin/env bash
# log-site 端到端管道验证：本地容器起中心 ClickHouse → 建表（复用生产 DDL）→
# 灌入含重复 request_id 的明细 → 断言 ReplacingMergeTree FINAL 去重生效 →
# 断言月度聚合（backfill_monthly.sql 重算口径）金额与明细 sum(quota) 一致。
#
# 设计修订 v2：不再有 consume_log_mv 物化视图，consume_log_monthly 唯一写入路径是
# backfill_monthly.sql（TRUNCATE consume_log_monthly + 从 consume_log FINAL 去重明细全量重算），
# 由 CronJob 定时触发（见 log-site/deploy/k8s/50_backfill-cronjob.yaml）。旧设计里同步物化视图
# 会在每次 INSERT 时对未去重的原始 block 聚合、导致重投虚高且不自愈；本脚本验证的是新设计下
# 「批内重复 + 跨批次重放」经 backfill 重算后金额仍与去重明细一致，不再有虚高问题。
#
# 用法: bash log-site/scripts/e2e-verify.sh
# 依赖: docker 或 podman（脚本自动探测），无需其他外部服务。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DDL_DIR="${SCRIPT_DIR}/../deploy/k8s/ddl"
BACKFILL_SQL="${SCRIPT_DIR}/backfill_monthly.sql"
CONTAINER_NAME="ch-e2e-$$"
CH_IMAGE="clickhouse/clickhouse-server:24-alpine"
HTTP_PORT="28123"

# docker/podman 二者取其一，避免在只有 podman 的机器上直接失败。
if command -v docker >/dev/null 2>&1; then
  DOCKER_BIN="docker"
elif command -v podman >/dev/null 2>&1; then
  DOCKER_BIN="podman"
else
  echo "SKIP: 未检测到 docker/podman，无法执行端到端验证" >&2
  exit 0
fi

cleanup() {
  "${DOCKER_BIN}" rm -f "${CONTAINER_NAME}" >/dev/null 2>&1 || true
}
trap cleanup EXIT

CH() {
  "${DOCKER_BIN}" exec -i "${CONTAINER_NAME}" clickhouse-client --database logs "$@"
}

echo "==> 启动临时 ClickHouse 容器 ${CONTAINER_NAME}"
"${DOCKER_BIN}" run -d --name "${CONTAINER_NAME}" -p "${HTTP_PORT}:8123" "${CH_IMAGE}" >/dev/null

echo "==> 等待 ClickHouse 就绪"
READY=0
for _ in $(seq 1 30); do
  if "${DOCKER_BIN}" exec -i "${CONTAINER_NAME}" clickhouse-client --query "SELECT 1" >/dev/null 2>&1; then
    READY=1
    break
  fi
  sleep 1
done
if [ "${READY}" -ne 1 ]; then
  echo "FAIL: ClickHouse 未能在超时时间内就绪" >&2
  exit 1
fi

echo "==> 建库并应用生产 DDL（与 init Job 一致，验证幂等）"
"${DOCKER_BIN}" exec -i "${CONTAINER_NAME}" clickhouse-client --query "CREATE DATABASE IF NOT EXISTS logs"
for f in "${DDL_DIR}"/0*.sql; do
  echo "  apply $(basename "${f}")"
  CH --multiquery < "${f}"
done
# 二次 apply 验证幂等（对应验收清单：中心 CH DDL 幂等，重复 apply 表结构不变）。
for f in "${DDL_DIR}"/0*.sql; do
  CH --multiquery < "${f}"
done

# 固定 created_at（而非每次调用 now()）：去重键 ORDER BY (site, created_at, request_id)
# 要求重投批次与首批的 created_at 完全相同才能被判定为同一行，用常量时间戳消除跨秒抖动风险。
# 取值为脚本启动时刻的当前时间，而非任意历史日期——表定义了 TTL created_at + INTERVAL 180 DAY，
# 用过旧的固定日期会导致刚插入的行被后台合并当场清掉，断言全部归零。
CREATED_AT="$(date -u '+%Y-%m-%d %H:%M:%S')"

echo "==> 灌入 5 条明细（含 1 条重复 request_id、1 条 type 越界行、1 条 type=6 行）"
# r1/r2：type=2，含 1 条重复 request_id，验证明细去重。
# r3：type=1（越界，backfill WHERE type IN (2,6) 应排除），quota=999 故意设大，
#     若被误计入月度聚合会立刻在 monthly_sum 断言中暴露。
# r4：type=6，覆盖 IN (2,6) 的第二个取值，验证不是只硬编码 type=2 才生效。
CH -q "
INSERT INTO consume_log
  (site, request_id, id, user_id, created_at, type, quota, prompt_tokens, completion_tokens)
VALUES
  ('zy-cn','r1',1,1,'${CREATED_AT}',2,10,5,5),
  ('zy-cn','r2',2,1,'${CREATED_AT}',2,20,8,8),
  ('zy-cn','r1',1,1,'${CREATED_AT}',2,10,5,5),
  ('zy-cn','r3',3,1,'${CREATED_AT}',1,999,1,1),
  ('zy-cn','r4',4,1,'${CREATED_AT}',6,50,2,2)
"

DETAIL_ROWS=$(CH -q "SELECT count() FROM consume_log FINAL")
DETAIL_SUM=$(CH -q "SELECT sum(quota) FROM consume_log FINAL")

echo "detail_rows=${DETAIL_ROWS} sum=${DETAIL_SUM}"

echo "==> 断言：重复 request_id 去重后仅剩 4 条明细（r1/r2/r3/r4，r1 重复行去重）"
test "${DETAIL_ROWS}" = "4"

echo "==> 断言：明细 sum(quota) = 1079（去重后 r1(10)+r2(20)+r3(999)+r4(50)，r3 仍计入明细层）"
test "${DETAIL_SUM}" = "1079"

echo "==> 首次重算月度聚合（backfill_monthly.sql：TRUNCATE + 从 FINAL 去重明细重算）"
CH --multiquery < "${BACKFILL_SQL}"
MONTHLY_SUM=$(CH -q "SELECT sum(total_quota) FROM consume_log_monthly")
echo "monthly_sum=${MONTHLY_SUM}"
echo "==> 断言：月度聚合 sum(total_quota) = 80（r1(10)+r2(20)+r4(50)，type=1 的 r3(999) 被 WHERE type IN (2,6) 排除）"
test "${MONTHLY_SUM}" = "80"

echo "==> 重投同批数据，断言明细 count/sum 不翻倍（ReplacingMergeTree 去重持续有效）"
CH -q "
INSERT INTO consume_log
  (site, request_id, id, user_id, created_at, type, quota, prompt_tokens, completion_tokens)
VALUES
  ('zy-cn','r1',1,1,'${CREATED_AT}',2,10,5,5),
  ('zy-cn','r2',2,1,'${CREATED_AT}',2,20,8,8),
  ('zy-cn','r3',3,1,'${CREATED_AT}',1,999,1,1),
  ('zy-cn','r4',4,1,'${CREATED_AT}',6,50,2,2)
"
REPLAY_ROWS=$(CH -q "SELECT count() FROM consume_log FINAL")
REPLAY_SUM=$(CH -q "SELECT sum(quota) FROM consume_log FINAL")
echo "after_replay_rows=${REPLAY_ROWS} after_replay_sum=${REPLAY_SUM}"
test "${REPLAY_ROWS}" = "4"
test "${REPLAY_SUM}" = "1079"

echo "==> 重投后再次重算月度聚合，断言权威口径金额仍与去重明细一致（无 MV，不虚高，type 越界行仍被排除）"
CH --multiquery < "${BACKFILL_SQL}"
MONTHLY_SUM_RECOMPUTED=$(CH -q "SELECT sum(total_quota) FROM consume_log_monthly")
echo "monthly_sum_recomputed=${MONTHLY_SUM_RECOMPUTED}"
test "${MONTHLY_SUM_RECOMPUTED}" = "80"

echo "E2E PASS"
