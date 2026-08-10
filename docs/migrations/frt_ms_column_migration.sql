-- FRT 物化列迁移脚本
-- 用途：优化流式请求首字时间（First Response Time）统计查询性能
-- 预计执行时间：15-20分钟（540万条记录）
-- 注意：使用 CONCURRENTLY 创建索引，不会阻塞写入

-- ========================================
-- 步骤 1: 添加物化列（瞬间完成）
-- ========================================
ALTER TABLE logs ADD COLUMN IF NOT EXISTS frt_ms DOUBLE PRECISION;

COMMENT ON COLUMN logs.frt_ms IS '流式请求首次响应时间（毫秒）。物化列，从 other JSON 的 frt 字段提取，用于加速统计查询。仅流式请求有值。';

-- ========================================
-- 步骤 2: 回填历史数据（预计 2-3 分钟）
-- ========================================
-- 说明：只回填流式日志且 other 中有 frt 字段的记录
UPDATE logs
SET frt_ms = CAST(other::json->>'frt' AS DOUBLE PRECISION)
WHERE is_stream = true
  AND type = 2
  AND (other != '' AND other != '{}')
  AND other::json ? 'frt'
  AND frt_ms IS NULL;

-- 验证回填结果
SELECT
  COUNT(*) AS total_stream_logs,
  COUNT(frt_ms) AS logs_with_frt,
  ROUND(COUNT(frt_ms) * 100.0 / COUNT(*), 2) AS coverage_percent
FROM logs
WHERE is_stream = true AND type = 2;

-- ========================================
-- 步骤 3: 创建索引（预计 10-15 分钟）
-- ========================================
-- 注意：使用 CONCURRENTLY 避免阻塞写入，但需要更长时间

-- 索引 1：按 frt_ms 值索引（用于 MIN/MAX/AVG 查询）
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_ms
ON logs (frt_ms)
WHERE is_stream = true AND frt_ms IS NOT NULL;

-- 索引 2：复合索引（用于时间范围 + frt 统计的组合查询）
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_stream_created_frt
ON logs (created_at, frt_ms)
WHERE is_stream = true AND frt_ms IS NOT NULL;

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
-- 对比旧方案和新方案的查询性能

\timing on

-- 旧方案：JSON 解析（预期较慢）
EXPLAIN ANALYZE
SELECT
  COALESCE(AVG(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'frt' AS DOUBLE PRECISION) END), 0) frt_avg,
  COALESCE(MIN(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'frt' AS DOUBLE PRECISION) END), 0) frt_min,
  COALESCE(MAX(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'frt' AS DOUBLE PRECISION) END), 0) frt_max
FROM logs
WHERE is_stream = true AND type = 2
  AND created_at >= extract(epoch from now() - interval '7 days')::bigint;

-- 新方案：物化列（预期快 7-10 倍）
EXPLAIN ANALYZE
SELECT
  COALESCE(AVG(frt_ms), 0) frt_avg,
  COALESCE(MIN(frt_ms), 0) frt_min,
  COALESCE(MAX(frt_ms), 0) frt_max
FROM logs
WHERE is_stream = true AND type = 2
  AND created_at >= extract(epoch from now() - interval '7 days')::bigint;

-- ========================================
-- 回滚方案（如需撤销迁移）
-- ========================================
-- 注意：只在确认需要回滚时执行

-- 删除索引
-- DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_ms;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_logs_stream_created_frt;

-- 删除列
-- ALTER TABLE logs DROP COLUMN IF EXISTS frt_ms;

-- ========================================
-- 性能提升预期
-- ========================================
-- 测试环境（349万条记录）：
--   - 旧方案：37.8秒（103万条） / 预计 120秒+（全量）
--   - 新方案：5.4秒（103万条） / 预计 17秒（全量）
--   - 提升：7倍
--
-- 生产环境（540万条记录，最近7天36万条查询）：
--   - 旧方案：9.5秒
--   - 新方案：预计 1-2秒
--   - 提升：5-7倍
