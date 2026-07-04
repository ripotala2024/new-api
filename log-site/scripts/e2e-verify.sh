#!/usr/bin/env bash
# log-site 端到端管道验证：本地容器起中心 ClickHouse → 建表（复用生产 DDL）→
# 灌入含重复 request_id 的明细 → 断言 ReplacingMergeTree FINAL 去重生效 →
# 断言月度聚合（backfill_monthly.sql 重算口径）金额与明细 sum(quota) 一致。
#
# 实测结论（本脚本同时用于回归验证这一点）：consume_log_mv 是同步物化视图，INSERT 触发时
# 只对本次写入的原始 block 聚合，不等待 ReplacingMergeTree 后台去重合并。批内重复或跨批次
# 重放会让 consume_log_monthly 的实时累加值虚高且不会自动修正，因此月度金额的权威口径必须
# 用 backfill_monthly.sql（TRUNCATE + 从 FINAL 重算）得到，本脚本的月度断言即验证该重算口径。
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

echo "==> 灌入 3 条明细（含 1 条重复 request_id）"
CH -q "
INSERT INTO consume_log
  (site, request_id, id, user_id, created_at, type, quota, prompt_tokens, completion_tokens)
VALUES
  ('zy-cn','r1',1,1,'${CREATED_AT}',2,10,5,5),
  ('zy-cn','r2',2,1,'${CREATED_AT}',2,20,8,8),
  ('zy-cn','r1',1,1,'${CREATED_AT}',2,10,5,5)
"

DETAIL_ROWS=$(CH -q "SELECT count() FROM consume_log FINAL")
DETAIL_SUM=$(CH -q "SELECT sum(quota) FROM consume_log FINAL")
MONTHLY_SUM_LIVE=$(CH -q "SELECT sum(total_quota) FROM consume_log_monthly")

echo "detail_rows=${DETAIL_ROWS} sum=${DETAIL_SUM} monthly_sum_live=${MONTHLY_SUM_LIVE}"

echo "==> 断言：重复 request_id 去重后仅剩 2 条明细"
test "${DETAIL_ROWS}" = "2"

echo "==> 断言：明细 sum(quota) = 30（去重后 r1(10) + r2(20)）"
test "${DETAIL_SUM}" = "30"

echo "==> 重投同批数据，断言 count 不翻倍（ReplacingMergeTree 去重持续有效）"
CH -q "
INSERT INTO consume_log
  (site, request_id, id, user_id, created_at, type, quota, prompt_tokens, completion_tokens)
VALUES
  ('zy-cn','r1',1,1,'${CREATED_AT}',2,10,5,5),
  ('zy-cn','r2',2,1,'${CREATED_AT}',2,20,8,8)
"
REPLAY_ROWS=$(CH -q "SELECT count() FROM consume_log FINAL")
REPLAY_SUM=$(CH -q "SELECT sum(quota) FROM consume_log FINAL")
echo "after_replay_rows=${REPLAY_ROWS} after_replay_sum=${REPLAY_SUM}"
test "${REPLAY_ROWS}" = "2"
test "${REPLAY_SUM}" = "30"

echo "==> 重算月度聚合（backfill_monthly.sql：TRUNCATE + 从 FINAL 重算），断言权威口径金额与明细一致"
# 重投批次触发了 consume_log_mv 的同步聚合，实时 monthly_sum_live 此时已虚高（预期现象，
# 见脚本头部注释），验证 backfill_monthly.sql 重算后能纠正为与明细去重后一致的权威值。
CH --multiquery < "${BACKFILL_SQL}"
MONTHLY_SUM_RECOMPUTED=$(CH -q "SELECT sum(total_quota) FROM consume_log_monthly")
echo "monthly_sum_recomputed=${MONTHLY_SUM_RECOMPUTED}"
test "${MONTHLY_SUM_RECOMPUTED}" = "30"

echo "E2E PASS"
