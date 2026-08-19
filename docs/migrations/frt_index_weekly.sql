-- FRT 索引按周分批创建脚本
-- 自动生成日期: 2026-08-10
-- 数据范围: 2026-03-16 ~ 2026-08-16 (共 19 周)
-- 说明: 每周一个独立的部分索引，PostgreSQL 查询优化器会自动合并使用

-- 使用说明:
-- 1. 确保数据已经回填完成 (执行 frt_backfill_weekly.sql)
-- 2. 一次性执行: psql -U <user> -d <database> -f frt_index_weekly.sql
-- 3. 分批执行: 复制单个索引创建语句到 psql 执行
-- 4. 每个索引预计耗时: 0.5-2 分钟 (取决于数据量)
-- 5. CONCURRENTLY 关键字保证不阻塞写入

-- ========================================
-- 按周创建索引 (19 个独立索引)
-- ========================================

-- 索引 1: 2026-03-16 ~ 2026-03-22 (30,860 条记录)
\echo '=== 创建索引 1: 2026-03-16 ~ 2026-03-22 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260316
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1773619200
  AND created_at < 1774224000;
\timing off


-- 索引 2: 2026-03-23 ~ 2026-03-29 (197,306 条记录)
\echo '=== 创建索引 2: 2026-03-23 ~ 2026-03-29 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260323
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1774224000
  AND created_at < 1774828800;
\timing off


-- 索引 3: 2026-03-30 ~ 2026-04-05 (222,496 条记录)
\echo '=== 创建索引 3: 2026-03-30 ~ 2026-04-05 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260330
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1774828800
  AND created_at < 1775433600;
\timing off


-- 索引 4: 2026-04-06 ~ 2026-04-12 (208,690 条记录)
\echo '=== 创建索引 4: 2026-04-06 ~ 2026-04-12 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260406
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1775433600
  AND created_at < 1776038400;
\timing off


-- 索引 5: 2026-04-13 ~ 2026-04-19 (288,906 条记录)
\echo '=== 创建索引 5: 2026-04-13 ~ 2026-04-19 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260413
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1776038400
  AND created_at < 1776643200;
\timing off


-- 索引 6: 2026-04-20 ~ 2026-04-26 (263,201 条记录)
\echo '=== 创建索引 6: 2026-04-20 ~ 2026-04-26 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260420
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1776643200
  AND created_at < 1777248000;
\timing off


-- 索引 7: 2026-04-27 ~ 2026-05-03 (189,328 条记录)
\echo '=== 创建索引 7: 2026-04-27 ~ 2026-05-03 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260427
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1777248000
  AND created_at < 1777852800;
\timing off


-- 索引 8: 2026-05-04 ~ 2026-05-10 (178,928 条记录)
\echo '=== 创建索引 8: 2026-05-04 ~ 2026-05-10 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260504
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1777852800
  AND created_at < 1778457600;
\timing off


-- 索引 9: 2026-05-11 ~ 2026-05-17 (264,128 条记录)
\echo '=== 创建索引 9: 2026-05-11 ~ 2026-05-17 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260511
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1778457600
  AND created_at < 1779062400;
\timing off


-- 索引 10: 2026-05-18 ~ 2026-05-24 (196,131 条记录)
\echo '=== 创建索引 10: 2026-05-18 ~ 2026-05-24 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260518
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1779062400
  AND created_at < 1779667200;
\timing off


-- 索引 11: 2026-05-25 ~ 2026-05-31 (218,298 条记录)
\echo '=== 创建索引 11: 2026-05-25 ~ 2026-05-31 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260525
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1779667200
  AND created_at < 1780272000;
\timing off


-- 索引 12: 2026-06-01 ~ 2026-06-07 (189,957 条记录)
\echo '=== 创建索引 12: 2026-06-01 ~ 2026-06-07 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260601
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1780272000
  AND created_at < 1780876800;
\timing off


-- 索引 13: 2026-06-08 ~ 2026-06-14 (226,111 条记录)
\echo '=== 创建索引 13: 2026-06-08 ~ 2026-06-14 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260608
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1780876800
  AND created_at < 1781481600;
\timing off


-- 索引 14: 2026-06-15 ~ 2026-06-21 (194,718 条记录)
\echo '=== 创建索引 14: 2026-06-15 ~ 2026-06-21 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260615
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1781481600
  AND created_at < 1782086400;
\timing off


-- 索引 15: 2026-06-22 ~ 2026-06-28 (250,840 条记录)
\echo '=== 创建索引 15: 2026-06-22 ~ 2026-06-28 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260622
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1782086400
  AND created_at < 1782691200;
\timing off


-- 索引 16: 2026-06-29 ~ 2026-07-05 (289,752 条记录)
\echo '=== 创建索引 16: 2026-06-29 ~ 2026-07-05 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260629
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1782691200
  AND created_at < 1783296000;
\timing off


-- 索引 17: 2026-07-06 ~ 2026-07-12 (83,485 条记录)
\echo '=== 创建索引 17: 2026-07-06 ~ 2026-07-12 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260706
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1783296000
  AND created_at < 1783900800;
\timing off


-- 索引 18: 2026-07-20 ~ 2026-07-26 (31 条记录)
\echo '=== 创建索引 18: 2026-07-20 ~ 2026-07-26 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260720
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1784505600
  AND created_at < 1785110400;
\timing off


-- 索引 19: 2026-08-10 ~ 2026-08-16 (2 条记录)
\echo '=== 创建索引 19: 2026-08-10 ~ 2026-08-16 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260810
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1786320000
  AND created_at < 1786924800;
\timing off


-- ========================================
-- 验证索引创建结果
-- ========================================
\echo ''
\echo '=== 索引创建完成，验证结果 ==='
SELECT
  schemaname,
  tablename,
  indexname,
  pg_size_pretty(pg_relation_size(indexrelid)) AS index_size,
  idx_scan AS times_used
FROM pg_indexes
JOIN pg_stat_user_indexes USING (schemaname, tablename, indexname)
WHERE tablename = 'logs'
  AND indexname LIKE 'idx_logs_frt_w%'
ORDER BY indexname;

\echo ''
\echo '=== 总索引大小 ==='
SELECT
  pg_size_pretty(SUM(pg_relation_size(indexrelid))) AS total_index_size
FROM pg_stat_user_indexes
WHERE tablename = 'logs'
  AND indexname LIKE 'idx_logs_frt_w%';
