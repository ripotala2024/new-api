-- log-site 月度聚合回填 / 校正：将 consume_log_monthly 重算为明细去重后的权威口径。
--
-- 用法：
--   clickhouse-client --host <ch-host> --database logs --multiquery < backfill_monthly.sql
--
-- 设计修订 v2：consume_log_monthly 没有物化视图，本脚本是该表的**唯一写入路径**，由
-- log-site/deploy/k8s/50_backfill-cronjob.yaml 的 CronJob 定时触发（默认每小时）。
--
-- 使用场景（天然幂等，可反复安全执行）：
-- 1. 定时刷新：CronJob 周期性重算，让月度表跟上最新明细（默认延迟 = CronJob 周期）。
-- 2. 【已在 e2e-verify.sh 中实测复现】采集链是"至少一次投递"，Vector 因崩溃/网络异常可能
--    重放同一批明细；明细表 ReplacingMergeTree 按 (site,created_at,request_id) 去重可收敛，
--    但若月度表改用同步物化视图实时聚合，聚合 grain 不含 request_id，无法对重投去重，会导致
--    金额虚高且不自愈——这正是弃用物化视图、改为本脚本纯 backfill 重算的原因。
-- 3. 中心 CH 重建后从各站全量重扫回灌完成后，手动跑一次本脚本重建月度表。
--
-- 幂等语义：先清空 consume_log_monthly 再从 consume_log FINAL（去重后的明细）全量重算，
-- 而不是 INSERT 累加——任何时候重跑都会得到与当前明细一致的确定性结果。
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
