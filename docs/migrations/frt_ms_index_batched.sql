-- FRT 索引创建脚本（分批创建版本）
-- 用途：按时间分区创建部分索引，降低单次索引创建负载
-- 策略：按季度/月份分批创建，每批独立索引互不影响
-- 注意：使用 CONCURRENTLY 不阻塞写入，但会消耗额外CPU和IO

-- ========================================
-- 背景说明
-- ========================================
-- 为什么要分批创建索引？
-- 1. 单个大索引（540万条）创建时间长（10-15分钟），资源占用高
-- 2. 分批创建可以：
--    - 降低单次资源峰值
--    - 分散到不同时间段执行
--    - 出问题可以只重建失败的批次
--    - 利用 PostgreSQL 的部分索引特性
--
-- 原理：PostgreSQL 查询优化器可以同时使用多个部分索引（Bitmap Index Scan）

-- ========================================
-- 步骤 1: 按季度创建索引（推荐方案）
-- ========================================
-- 优势：
--   - 每个索引覆盖约 130 万条记录
--   - 单次创建时间约 3-5 分钟
--   - 查询时 PostgreSQL 自动合并多个索引

-- Q2 2026 (2026-04-01 ~ 2026-06-30)
\echo '=== 创建索引：2026 Q2 (Apr-Jun) ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_2026q2
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= extract(epoch from '2026-04-01'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-07-01'::timestamp)::bigint;
\timing off

-- Q3 2026 (2026-07-01 ~ 2026-08-31)
\echo '=== 创建索引：2026 Q3 (Jul-Sep) ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_2026q3
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= extract(epoch from '2026-07-01'::timestamp)::bigint
  AND created_at < extract(epoch from '2026-10-01'::timestamp)::bigint;
\timing off

-- Q1 2026 及之前的历史数据（如果有）
\echo '=== 创建索引：2026 Q1 及之前 (Before Apr) ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_2026q1_before
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at < extract(epoch from '2026-04-01'::timestamp)::bigint;
\timing off

-- 当前季度（滚动窗口，未来数据）
\echo '=== 创建索引：当前季度及未来数据 ==='
\timing on
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_current
ON logs (created_at, frt_ms)
WHERE is_stream = true
  AND frt_ms IS NOT NULL
  AND created_at >= extract(epoch from '2026-10-01'::timestamp)::bigint;
\timing off

-- ========================================
-- 步骤 2: 按月创建索引（更细粒度方案，可选）
-- ========================================
-- 说明：如果按季度创建仍然觉得压力大，可以改为按月创建
-- 每个索引覆盖约 40-50 万条记录，单次创建约 1-2 分钟

-- 2026-04
-- \echo '=== 创建索引：2026-04 ==='
-- CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_202604
-- ON logs (created_at, frt_ms)
-- WHERE is_stream = true
--   AND frt_ms IS NOT NULL
--   AND created_at >= extract(epoch from '2026-04-01'::timestamp)::bigint
--   AND created_at < extract(epoch from '2026-05-01'::timestamp)::bigint;

-- 2026-05
-- \echo '=== 创建索引：2026-05 ==='
-- CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_202605
-- ON logs (created_at, frt_ms)
-- WHERE is_stream = true
--   AND frt_ms IS NOT NULL
--   AND created_at >= extract(epoch from '2026-05-01'::timestamp)::bigint
--   AND created_at < extract(epoch from '2026-06-01'::timestamp)::bigint;

-- ...（其他月份类似，按需添加）

-- ========================================
-- 验证索引创建结果
-- ========================================
\echo '=== 验证索引列表 ==='
SELECT
  schemaname,
  tablename,
  indexname,
  pg_size_pretty(pg_relation_size(indexrelid)) AS index_size,
  idx_scan AS times_used,
  indexdef
FROM pg_indexes
JOIN pg_stat_user_indexes USING (schemaname, tablename, indexname)
WHERE tablename = 'logs'
  AND indexname LIKE '%frt%'
ORDER BY indexname;

-- ========================================
-- 步骤 3: 性能验证
-- ========================================
\echo '=== 性能测试：最近 7 天查询 ==='
\timing on
EXPLAIN (ANALYZE, BUFFERS)
SELECT
  COALESCE(AVG(frt_ms), 0) frt_avg,
  COALESCE(MIN(frt_ms), 0) frt_min,
  COALESCE(MAX(frt_ms), 0) frt_max
FROM logs
WHERE is_stream = true AND type = 2
  AND created_at >= extract(epoch from now() - interval '7 days')::bigint;
\timing off

-- 预期执行计划：
-- BitmapOr
--   -> Bitmap Index Scan on idx_logs_frt_current  (当前数据)
--   -> Bitmap Index Scan on idx_logs_frt_2026q3   (如果跨季度)

-- ========================================
-- 索引维护建议
-- ========================================
-- 1. 定期清理旧索引（可选）
--    如果数据有保留期限（如只保留 6 个月），可以删除过期分区的索引：
--    DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_2026q1_before;

-- 2. 新季度自动创建索引
--    可以写成定时任务，每个季度初自动创建新索引：
--    CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_2026q4
--    ON logs (created_at, frt_ms)
--    WHERE is_stream = true AND frt_ms IS NOT NULL
--      AND created_at >= extract(epoch from '2026-10-01'::timestamp)::bigint
--      AND created_at < extract(epoch from '2027-01-01'::timestamp)::bigint;

-- 3. 监控索引使用情况
--    定期检查哪些索引被使用，哪些可以删除：
--    SELECT indexname, idx_scan, last_idx_scan
--    FROM pg_stat_user_indexes
--    WHERE tablename = 'logs' AND indexname LIKE '%frt%'
--    ORDER BY idx_scan;

-- ========================================
-- 回滚方案
-- ========================================
-- 删除所有分批创建的索引
-- DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_2026q2;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_2026q3;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_2026q1_before;
-- DROP INDEX CONCURRENTLY IF EXISTS idx_logs_frt_current;

-- ========================================
-- 执行建议
-- ========================================
-- 方案 A：一次性执行（推荐，总耗时约 10-15 分钟）
--   psql -U <user> -d <database> -f frt_ms_index_batched.sql

-- 方案 B：分批执行（极度谨慎场景）
--   第一天凌晨：创建 Q2 索引
--   第二天凌晨：创建 Q3 索引
--   第三天凌晨：创建历史和当前索引

-- 方案 C：按月执行（超细粒度控制）
--   取消步骤1的注释，启用步骤2，每天创建一个月的索引

-- ========================================
-- 与全量索引的对比
-- ========================================
-- 全量单索引方案：
--   CREATE INDEX idx_logs_stream_created_frt ON logs (created_at, frt_ms)
--   WHERE is_stream = true AND frt_ms IS NOT NULL;
--
--   优势：管理简单，查询计划简单
--   劣势：创建时间长（10-15分钟），资源峰值高
--
-- 分批索引方案（本脚本）：
--   优势：降低单次资源峰值，可中断恢复，灵活清理旧数据
--   劣势：索引数量多（4个），管理复杂度稍高
--
-- 推荐：生产环境数据量大且持续增长 → 使用分批方案
--      测试环境或数据量稳定 → 使用全量方案
