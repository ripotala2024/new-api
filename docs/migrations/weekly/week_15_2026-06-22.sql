-- FRT 物化列迁移 - 第 15 周
-- 时间范围: 2026-06-22 ~ 2026-06-28
-- 记录数: 250840 条
-- 预计耗时: 1-3 分钟

-- ========================================
-- 步骤 1: 确保列已存在（幂等操作）
-- ========================================
ALTER TABLE logs ADD COLUMN IF NOT EXISTS frt_ms DOUBLE PRECISION;

-- ========================================
-- 步骤 2: 回填本周数据
-- ========================================
\echo '=== 回填第 15 周: 2026-06-22 ~ 2026-06-28 (250840 条) ==='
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

-- ========================================
-- 步骤 3: 为本周创建索引
-- ========================================
\echo '=== 创建索引: 2026-06-22 ~ 2026-06-28 ==='
\timing on

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_w20260622
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= 1782086400
  AND created_at < 1782691200;

\timing off

-- ========================================
-- 验证本周结果
-- ========================================
\echo ''
\echo '=== 验证第 15 周 ==='
SELECT
  COUNT(*) AS total_this_week,
  COUNT(frt_ms) AS backfilled_this_week,
  ROUND(COUNT(frt_ms) * 100.0 / COUNT(*), 2) AS coverage_percent
FROM logs
WHERE is_stream = true
  AND type = 2
  AND created_at >= 1782086400
  AND created_at < 1782691200;
