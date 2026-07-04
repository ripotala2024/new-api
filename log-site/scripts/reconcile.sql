-- log-site 对账探针：比对某站某日中心 ClickHouse 已入库明细数与业务站本地 PG 明细数。
-- 用法（运维定时任务，按站按日调度）：
--   clickhouse-client --host <ch-host> --database logs \
--     --param_site='zy-cn' --param_day='2024-01-15' \
--     --query "$(cat reconcile.sql)"
--
-- 关键约束：GROUP BY 必须含 site（跨站 id 会重复，任何聚合/关联都不得省略 site 条件）。

-- 步骤 1：中心 CH 端 —— 某站某日已入库明细数（FINAL 保证统计口径为去重后结果）。
SELECT site, toDate(created_at) AS d, count() AS ch_rows
FROM consume_log FINAL
WHERE site = {site:String} AND toDate(created_at) = {day:Date}
GROUP BY site, d;

-- 步骤 2：业务站本地 PG 端 —— 同站同日的明细数，与上一步 ch_rows 比对。
-- 在对应业务站数据库执行（非 CH）：
--   SELECT count(*) AS pg_rows
--   FROM logs
--   WHERE site = '<同一个 site>'
--     AND type IN (2, 6)
--     AND created_at >= '<day> 00:00:00'
--     AND created_at <  '<day + 1 day> 00:00:00';

-- 判定规则：
--   ch_rows == pg_rows                      => 已对齐，正常。
--   ch_rows <  pg_rows，差值随时间推移趋零   => Vector 在途延迟（scan_interval 范围内），正常。
--   ch_rows <  pg_rows，差值持续 > 0 不收敛  => 触发告警，参见 operations.md 故障处置。
--   ch_rows >  pg_rows                       => 异常（游标/去重键失效或误跨站关联），立即排查。
