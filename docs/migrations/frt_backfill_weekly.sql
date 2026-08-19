-- FRT 物化列按周分批回填脚本
-- 自动生成日期: 2026-08-10
-- 数据范围: 2026-03-16 ~ 2026-08-16 (共 19 周)
-- 总记录数: 3,492,028 条流式日志

-- 使用说明:
-- 1. 一次性执行: psql -U <user> -d <database> -f frt_backfill_weekly.sql
-- 2. 分批执行: 复制单个批次的 UPDATE 语句到 psql 执行
-- 3. 每批次预计耗时: 1-3 分钟 (取决于数据量)

-- ========================================
-- 前置步骤: 确保列已存在
-- ========================================
ALTER TABLE logs ADD COLUMN IF NOT EXISTS frt_ms DOUBLE PRECISION;
COMMENT ON COLUMN logs.frt_ms IS '流式请求首次响应时间（毫秒）。物化列，从 other JSON 的 frt 字段提取，用于加速统计查询。仅流式请求有值。';

-- ========================================
-- 批次 1-19: 按周回填
-- ========================================

-- 批次 1: 2026-03-16 ~ 2026-03-22 (30,860 条记录)
\echo '=== 批次 1: 2026-03-16 ~ 2026-03-22 (30,860 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1773619200
  AND created_at < 1774224000
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 2: 2026-03-23 ~ 2026-03-29 (197,306 条记录)
\echo '=== 批次 2: 2026-03-23 ~ 2026-03-29 (197,306 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1774224000
  AND created_at < 1774828800
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 3: 2026-03-30 ~ 2026-04-05 (222,496 条记录)
\echo '=== 批次 3: 2026-03-30 ~ 2026-04-05 (222,496 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1774828800
  AND created_at < 1775433600
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 4: 2026-04-06 ~ 2026-04-12 (208,690 条记录)
\echo '=== 批次 4: 2026-04-06 ~ 2026-04-12 (208,690 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1775433600
  AND created_at < 1776038400
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 5: 2026-04-13 ~ 2026-04-19 (288,906 条记录)
\echo '=== 批次 5: 2026-04-13 ~ 2026-04-19 (288,906 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1776038400
  AND created_at < 1776643200
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 6: 2026-04-20 ~ 2026-04-26 (263,201 条记录)
\echo '=== 批次 6: 2026-04-20 ~ 2026-04-26 (263,201 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1776643200
  AND created_at < 1777248000
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 7: 2026-04-27 ~ 2026-05-03 (189,328 条记录)
\echo '=== 批次 7: 2026-04-27 ~ 2026-05-03 (189,328 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1777248000
  AND created_at < 1777852800
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 8: 2026-05-04 ~ 2026-05-10 (178,928 条记录)
\echo '=== 批次 8: 2026-05-04 ~ 2026-05-10 (178,928 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1777852800
  AND created_at < 1778457600
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 9: 2026-05-11 ~ 2026-05-17 (264,128 条记录)
\echo '=== 批次 9: 2026-05-11 ~ 2026-05-17 (264,128 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1778457600
  AND created_at < 1779062400
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 10: 2026-05-18 ~ 2026-05-24 (196,131 条记录)
\echo '=== 批次 10: 2026-05-18 ~ 2026-05-24 (196,131 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1779062400
  AND created_at < 1779667200
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 11: 2026-05-25 ~ 2026-05-31 (218,298 条记录)
\echo '=== 批次 11: 2026-05-25 ~ 2026-05-31 (218,298 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1779667200
  AND created_at < 1780272000
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 12: 2026-06-01 ~ 2026-06-07 (189,957 条记录)
\echo '=== 批次 12: 2026-06-01 ~ 2026-06-07 (189,957 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1780272000
  AND created_at < 1780876800
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 13: 2026-06-08 ~ 2026-06-14 (226,111 条记录)
\echo '=== 批次 13: 2026-06-08 ~ 2026-06-14 (226,111 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1780876800
  AND created_at < 1781481600
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 14: 2026-06-15 ~ 2026-06-21 (194,718 条记录)
\echo '=== 批次 14: 2026-06-15 ~ 2026-06-21 (194,718 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1781481600
  AND created_at < 1782086400
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 15: 2026-06-22 ~ 2026-06-28 (250,840 条记录)
\echo '=== 批次 15: 2026-06-22 ~ 2026-06-28 (250,840 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1782086400
  AND created_at < 1782691200
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 16: 2026-06-29 ~ 2026-07-05 (289,752 条记录)
\echo '=== 批次 16: 2026-06-29 ~ 2026-07-05 (289,752 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1782691200
  AND created_at < 1783296000
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 17: 2026-07-06 ~ 2026-07-12 (83,485 条记录)
\echo '=== 批次 17: 2026-07-06 ~ 2026-07-12 (83,485 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1783296000
  AND created_at < 1783900800
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 18: 2026-07-20 ~ 2026-07-26 (31 条记录)
\echo '=== 批次 18: 2026-07-20 ~ 2026-07-26 (31 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1784505600
  AND created_at < 1785110400
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- 批次 19: 2026-08-10 ~ 2026-08-16 (2 条记录)
\echo '=== 批次 19: 2026-08-10 ~ 2026-08-16 (2 条) ==='
\timing on
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1786320000
  AND created_at < 1786924800
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;
\timing off


-- ========================================
-- 验证回填结果
-- ========================================
\echo ''
\echo '=== 回填完成，验证结果 ==='
SELECT
  COUNT(*) AS total_stream_logs,
  COUNT(frt_ms) AS logs_with_frt_ms,
  ROUND(COUNT(frt_ms) * 100.0 / COUNT(*), 2) AS coverage_percent
FROM logs
WHERE is_stream = true AND type = 2;
