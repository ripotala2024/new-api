-- FRT 物化列迁移 - 第 18 周
-- 时间范围: 2026-07-20 ~ 2026-07-26
-- 记录数: 31 条
-- 预计耗时: 1-3 分钟

-- ========================================
-- 步骤 1: 确保列已存在（幂等操作）
-- ========================================
ALTER TABLE logs ADD COLUMN IF NOT EXISTS frt_ms DOUBLE PRECISION;

-- ========================================
-- 步骤 2: 回填本周数据
-- ========================================
\echo '=== 回填第 18 周: 2026-07-20 ~ 2026-07-26 (31 条) ==='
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

-- ========================================
-- 步骤 3: 为本周创建索引
-- ========================================
\echo '=== 创建索引: 2026-07-20 ~ 2026-07-26 ==='
\timing on

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260720
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1784505600
  AND created_at < 1785110400;

\timing off

-- ========================================
-- 验证本周结果
-- ========================================
\echo ''
\echo '=== 验证第 18 周 ==='
SELECT
  COUNT(*) AS total_this_week,
  COUNT(frt_ms) AS backfilled_this_week,
  ROUND(COUNT(frt_ms) * 100.0 / COUNT(*), 2) AS coverage_percent
FROM logs
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1784505600
  AND created_at < 1785110400;
