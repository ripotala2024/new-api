-- FRT 物化列迁移脚本（分批执行版本）
-- 用途：优化流式请求首字时间（First Response Time）统计查询性能
-- 策略：按周分批回填，降低单次执行负载
-- 注意：可以分多天执行，每次只需 1-3 分钟

-- ========================================
-- 步骤 1: 添加物化列（瞬间完成）
-- ========================================
ALTER TABLE logs ADD COLUMN IF NOT EXISTS frt_ms DOUBLE PRECISION;

COMMENT ON COLUMN logs.frt_ms IS '流式请求首次响应时间（毫秒）。物化列，从 other JSON 的 frt 字段提取，用于加速统计查询。仅流式请求有值。';

-- ========================================
-- 步骤 2: 回填历史数据（分批执行）
-- ========================================
-- 说明：按周分批回填，每次执行一周的数据
-- 优势：
--   1. 单次执行时间短（1-3分钟/周）
--   2. 可以在不同时间段分批执行
--   3. 出现问题可以随时停止
--   4. 降低数据库瞬时负载

-- 查询数据时间范围（用于规划分批策略）
SELECT
  to_timestamp(MIN(created_at))::date AS earliest_date,
  to_timestamp(MAX(created_at))::date AS latest_date,
  COUNT(*) AS total_stream_logs,
  COUNT(*) FILTER (WHERE (other != '' AND other != '{}' AND other::json ? 'frt')) AS logs_with_frt
FROM logs
WHERE is_stream = true AND type = 2;

-- ----------------------------------------
-- 回填脚本生成器（根据实际数据范围调整）
-- ----------------------------------------
-- 假设数据从 2026-03-01 到 2026-08-10，共 23 周

-- 第 1 周：2026-03-01 ~ 2026-03-07
\echo '=== 回填第 1 周：2026-03-01 ~ 2026-03-07 ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-03-01'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-03-08'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 2 周：2026-03-08 ~ 2026-03-14
\echo '=== 回填第 2 周：2026-03-08 ~ 2026-03-14 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-03-08'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-03-15'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 3 周：2026-03-15 ~ 2026-03-21
\echo '=== 回填第 3 周：2026-03-15 ~ 2026-03-21 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-03-15'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-03-22'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 4 周：2026-03-22 ~ 2026-03-28
\echo '=== 回填第 4 周：2026-03-22 ~ 2026-03-28 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-03-22'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-03-29'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 5 周：2026-03-29 ~ 2026-04-04
\echo '=== 回填第 5 周：2026-03-29 ~ 2026-04-04 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-03-29'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-04-05'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 6 周：2026-04-05 ~ 2026-04-11
\echo '=== 回填第 6 周：2026-04-05 ~ 2026-04-11 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-04-05'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-04-12'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 7 周：2026-04-12 ~ 2026-04-18
\echo '=== 回填第 7 周：2026-04-12 ~ 2026-04-18 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-04-12'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-04-19'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 8 周：2026-04-19 ~ 2026-04-25
\echo '=== 回填第 8 周：2026-04-19 ~ 2026-04-25 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-04-19'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-04-26'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 9 周：2026-04-26 ~ 2026-05-02
\echo '=== 回填第 9 周：2026-04-26 ~ 2026-05-02 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-04-26'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-05-03'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 10 周：2026-05-03 ~ 2026-05-09
\echo '=== 回填第 10 周：2026-05-03 ~ 2026-05-09 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-05-03'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-05-10'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 11 周：2026-05-10 ~ 2026-05-16
\echo '=== 回填第 11 周：2026-05-10 ~ 2026-05-16 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-05-10'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-05-17'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 12 周：2026-05-17 ~ 2026-05-23
\echo '=== 回填第 12 周：2026-05-17 ~ 2026-05-23 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-05-17'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-05-24'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 13 周：2026-05-24 ~ 2026-05-30
\echo '=== 回填第 13 周：2026-05-24 ~ 2026-05-30 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-05-24'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-05-31'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 14 周：2026-05-31 ~ 2026-06-06
\echo '=== 回填第 14 周：2026-05-31 ~ 2026-06-06 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-05-31'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-06-07'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 15 周：2026-06-07 ~ 2026-06-13
\echo '=== 回填第 15 周：2026-06-07 ~ 2026-06-13 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-06-07'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-06-14'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 16 周：2026-06-14 ~ 2026-06-20
\echo '=== 回填第 16 周：2026-06-14 ~ 2026-06-20 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-06-14'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-06-21'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 17 周：2026-06-21 ~ 2026-06-27
\echo '=== 回填第 17 周：2026-06-21 ~ 2026-06-27 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-06-21'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-06-28'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 18 周：2026-06-28 ~ 2026-07-04
\echo '=== 回填第 18 周：2026-06-28 ~ 2026-07-04 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-06-28'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-07-05'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 19 周：2026-07-05 ~ 2026-07-11
\echo '=== 回填第 19 周：2026-07-05 ~ 2026-07-11 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-07-05'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-07-12'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 20 周：2026-07-12 ~ 2026-07-18
\echo '=== 回填第 20 周：2026-07-12 ~ 2026-07-18 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-07-12'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-07-19'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 21 周：2026-07-19 ~ 2026-07-25
\echo '=== 回填第 21 周：2026-07-19 ~ 2026-07-25 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-07-19'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-07-26'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 22 周：2026-07-26 ~ 2026-08-01
\echo '=== 回填第 22 周：2026-07-26 ~ 2026-08-01 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-07-26'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-08-02'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 第 23 周：2026-08-02 ~ 2026-08-10（最后一周）
\echo '=== 回填第 23 周：2026-08-02 ~ 2026-08-10 ==='
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= extract(epoch from '2026-08-02'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-08-11'::timestamp)::bigint
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

\timing off

-- 验证回填结果
SELECT
  COUNT(*) AS total_stream_logs,
  COUNT(frt_ms) AS logs_with_frt,
  ROUND(COUNT(frt_ms) * 100.0 / COUNT(*), 2) AS coverage_percent
FROM logs
WHERE is_stream = true AND type = 2;

-- ========================================
-- 步骤 3: 创建索引（保持原样，不分批）
-- ========================================
-- 说明：索引创建使用 CONCURRENTLY 已经不阻塞写入，无需分批
-- 预计耗时：10-15 分钟

\echo '=== 创建索引 1：idx_logs_frt_ms ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_ms
ON logs (frt_ms)
WHERE is_stream = true AND frt_ms IS NOT NULL;

\echo '=== 创建索引 2：idx_logs_stream_created_frt ==='
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_stream_created_frt
ON logs (created_at, frt_ms)
WHERE is_stream = true AND frt_ms IS NOT NULL;
\timing off

-- 验证索引创建
SELECT
  schemaname,
  tablename,
  indexname,
  indexdef
FROM pg_indexes
WHERE tablename = 'logs'
  AND indexname LIKE '%frt%';

-- ========================================
-- 步骤 4: 性能验证（可选）
-- ========================================
\timing on

-- 新方案：物化列（预期快 5-7 倍）
EXPLAIN ANALYZE
SELECT
  COALESCE(AVG(frt_ms), 0) frt_avg,
  COALESCE(MIN(frt_ms), 0) frt_min,
  COALESCE(MAX(frt_ms), 0) frt_max
FROM logs
WHERE is_stream = true AND type = 2
  AND created_at >= extract(epoch from now() - interval '7 days')::bigint;

\timing off

-- ========================================
-- 执行建议
-- ========================================
-- 1. 一次性执行全部：
--    psql -U <user> -d <database> -f frt_ms_column_migration_batched.sql
--
-- 2. 分多天执行（推荐）：
--    第一天：执行步骤1（添加列）+ 回填第1-5周
--    第二天：回填第6-10周
--    第三天：回填第11-15周
--    第四天：回填第16-20周
--    第五天：回填第21-23周 + 创建索引
--
-- 3. 手动执行单周（灵活控制）：
--    复制单个 UPDATE 语句到 psql 执行
--
-- ========================================
-- 回滚方案
-- ========================================
-- DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_ms;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_logs_stream_created_frt;
-- ALTER TABLE logs DROP COLUMN IF EXISTS frt_ms;
