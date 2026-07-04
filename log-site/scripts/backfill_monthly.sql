-- log-site 月度聚合回填 / 校正：将 consume_log_monthly 重算为明细去重后的权威口径。
--
-- 用法：
--   clickhouse-client --host <ch-host> --database logs --multiquery < backfill_monthly.sql
--
-- 使用场景（二者共用同一份"重算"逻辑，天然幂等，可反复安全执行）：
-- 1. 物化视图 consume_log_mv 创建时间晚于明细已灌入：历史明细不会被物化视图自动补算，
--    需要跑本脚本一次性补齐。
-- 2. 【已在 e2e-verify.sh 中实测复现】consume_log_mv 是同步物化视图，在每次 INSERT 触发时
--    只对"本次写入的原始 block"聚合，不会等待 ReplacingMergeTree 后台合并去重。只要出现
--    批内重复 request_id，或 Vector 因崩溃/网络异常重放同一批明细（本管道设计上允许的
--    "至少一次投递"），consume_log_monthly 的实时累加值就会比明细去重后的真实金额虚高，
--    且不会随后台合并自动修正。因此 consume_log_monthly 的实时值只能当作近似值，
--    **月度账单等需要精确金额的场合，必须用本脚本重算后的结果为准**。
--
-- 幂等语义：先清空 consume_log_monthly 再从 consume_log FINAL（去重后的明细）全量重算，
-- 而不是 INSERT 累加——避免了"重复执行导致金额被再叠加一次"的旧版风险，任何时候重跑都会
-- 得到与当前明细一致的确定性结果。
--
-- 注意：
-- 1. GROUP BY 必须含 site（跨站 id 会重复，任何聚合都不得省略 site 条件）。
-- 2. FROM consume_log FINAL 保证按去重后的明细聚合，避免重复投递的明细被计入两次。
-- 3. TRUNCATE 与重新 INSERT 之间不是原子操作，运维执行本脚本期间应避免同时查询
--    consume_log_monthly（例如暂停对应 Metabase 看板刷新），避免读到清空后尚未重算完成的
--    中间状态；执行耗时随明细量增长，大数据量场景建议在低峰期操作。

TRUNCATE TABLE consume_log_monthly;

INSERT INTO consume_log_monthly
SELECT
    toStartOfMonth(created_at) AS month,
    site, user_id, model_name, `group`,
    sum(quota)             AS total_quota,
    count()                AS total_count,
    sum(prompt_tokens)     AS total_prompt_tokens,
    sum(completion_tokens) AS total_completion_tokens
FROM consume_log FINAL
WHERE type IN (2, 6)
GROUP BY month, site, user_id, model_name, `group`;
