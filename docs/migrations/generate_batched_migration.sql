-- FRT 物化列迁移脚本生成器
-- 用途：根据实际数据时间范围，自动生成按周/按月分批的迁移脚本
-- 使用方法：
--   1. 执行本脚本查看数据范围和批次划分
--   2. 根据输出的 SQL 语句逐批执行

-- ========================================
-- 步骤 1: 添加物化列（立即执行，<1秒）
-- ========================================
ALTER TABLE logs ADD COLUMN IF NOT EXISTS frt_ms DOUBLE PRECISION;

COMMENT ON COLUMN logs.frt_ms IS '流式请求首次响应时间（毫秒）。物化列，从 other JSON 的 frt 字段提取，用于加速统计查询。仅流式请求有值。';

-- ========================================
-- 步骤 2: 分析数据时间范围
-- ========================================
\echo '=== 数据时间范围分析 ==='

WITH data_range AS (
  SELECT
    to_timestamp(MIN(created_at)) AS start_time,
    to_timestamp(MAX(created_at)) AS end_time,
    COUNT(*) AS total_stream_logs,
    COUNT(*) FILTER (WHERE (other != '' AND other != '' AND other::json ? 'frt')) AS logs_with_frt,
    COUNT(*) FILTER (WHERE frt_ms IS NOT NULL) AS logs_backfilled
  FROM logs
  WHERE is_stream = true AND type = 2
),
week_stats AS (
  SELECT
    date_trunc('week', to_timestamp(created_at))::date AS week_start,
    COUNT(*) AS week_count
  FROM logs
  WHERE is_stream = true AND type = 2
  GROUP BY date_trunc('week', to_timestamp(created_at))
  ORDER BY week_start
)
SELECT
  dr.start_time::date AS earliest_date,
  dr.end_time::date AS latest_date,
  EXTRACT(EPOCH FROM (dr.end_time - dr.start_time)) / 86400 AS days_span,
  dr.total_stream_logs,
  dr.logs_with_frt,
  dr.logs_backfilled,
  ROUND(dr.logs_backfilled * 100.0 / NULLIF(dr.total_stream_logs, 0), 2) AS backfill_percent,
  (SELECT COUNT(*) FROM week_stats) AS total_weeks,
  (SELECT ROUND(AVG(week_count)) FROM week_stats) AS avg_logs_per_week
FROM data_range dr;

-- ========================================
-- 步骤 3: 按周生成回填脚本（复制下面的 SQL 执行）
-- ========================================
\echo ''
\echo '=== 按周分批回填脚本生成 ==='
\echo '提示：复制下面的 UPDATE 语句，逐周执行'
\echo ''

-- 生成按周分批的 UPDATE 语句
SELECT
  ROW_NUMBER() OVER (ORDER BY week_start) AS batch_no,
  week_start,
  (week_start + INTERVAL '6 days')::date AS week_end,
  log_count,
  format(
    E'-- 批次 %s: %s ~ %s (%s 条记录)\n' ||
    E'\\echo ''=== 批次 %s: %s ~ %s ==='';\n' ||
    E'\\timing on\n' ||
    'UPDATE logs\n' ||
    'SET frt_ms = CAST(other::json->>''frt'' AS DOUBLE PRECISION)\n' ||
    'WHERE is_stream = true\n' ||
    '  AND type = 2\n' ||
    '  AND created_at >= %s\n' ||
    '  AND created_at < %s\n' ||
    '  AND (other != '''' AND other != ''{}'')\n' ||
    '  AND other::json ? ''frt''\n' ||
    '  AND frt_ms IS NULL;\n' ||
    E'\\timing off\n',
    ROW_NUMBER() OVER (ORDER BY week_start),
    week_start,
    (week_start + INTERVAL '6 days')::date,
    log_count,
    ROW_NUMBER() OVER (ORDER BY week_start),
    week_start,
    (week_start + INTERVAL '6 days')::date,
    EXTRACT(EPOCH FROM week_start)::bigint,
    EXTRACT(EPOCH FROM week_start + INTERVAL '7 days')::bigint
  ) AS sql_statement
FROM (
  SELECT
    date_trunc('week', to_timestamp(created_at))::date AS week_start,
    COUNT(*) AS log_count
  FROM logs
  WHERE is_stream = true AND type = 2
  GROUP BY date_trunc('week', to_timestamp(created_at))
  HAVING COUNT(*) > 0
  ORDER BY week_start
) weeks;

-- ========================================
-- 步骤 4: 按月生成回填脚本（可选，如果觉得按周太细）
-- ========================================
\echo ''
\echo '=== 按月分批回填脚本生成（可选） ==='
\echo '提示：如果数据量大且均匀分布，可以改用按月分批'
\echo ''

SELECT
  ROW_NUMBER() OVER (ORDER BY month_start) AS batch_no,
  month_start,
  (month_start + INTERVAL '1 month' - INTERVAL '1 day')::date AS month_end,
  log_count,
  format(
    E'-- 批次 %s: %s 月 (%s 条记录)\n' ||
    E'\\echo ''=== 批次 %s: %s 月 ==='';\n' ||
    E'\\timing on\n' ||
    'UPDATE logs\n' ||
    'SET frt_ms = CAST(other::json->>''frt'' AS DOUBLE PRECISION)\n' ||
    'WHERE is_stream = true\n' ||
    '  AND type = 2\n' ||
    '  AND created_at >= %s\n' ||
    '  AND created_at < %s\n' ||
    '  AND (other != '''' AND other != ''{}'')\n' ||
    '  AND other::json ? ''frt''\n' ||
    '  AND frt_ms IS NULL;\n' ||
    E'\\timing off\n',
    ROW_NUMBER() OVER (ORDER BY month_start),
    TO_CHAR(month_start, 'YYYY-MM'),
    log_count,
    ROW_NUMBER() OVER (ORDER BY month_start),
    TO_CHAR(month_start, 'YYYY-MM'),
    EXTRACT(EPOCH FROM month_start)::bigint,
    EXTRACT(EPOCH FROM month_start + INTERVAL '1 month')::bigint
  ) AS sql_statement
FROM (
  SELECT
    date_trunc('month', to_timestamp(created_at))::date AS month_start,
    COUNT(*) AS log_count
  FROM logs
  WHERE is_stream = true AND type = 2
  GROUP BY date_trunc('month', to_timestamp(created_at))
  HAVING COUNT(*) > 0
  ORDER BY month_start
) months;

-- ========================================
-- 步骤 5: 生成索引创建脚本（按季度）
-- ========================================
\echo ''
\echo '=== 索引创建脚本生成（按季度分批） ==='
\echo '提示：等所有数据回填完成后，再执行索引创建'
\echo ''

WITH quarters AS (
  SELECT DISTINCT
    date_trunc('quarter', to_timestamp(created_at))::date AS quarter_start,
    (date_trunc('quarter', to_timestamp(created_at)) + INTERVAL '3 months')::date AS quarter_end,
    COUNT(*) AS log_count
  FROM logs
  WHERE is_stream = true AND type = 2
  GROUP BY date_trunc('quarter', to_timestamp(created_at))
  ORDER BY quarter_start
)
SELECT
  format(
    E'-- 索引: %s 季度 (%s ~ %s, %s 条记录)\n' ||
    E'\\echo ''=== 创建索引: %s 季度 ==='';\n' ||
    E'\\timing on\n' ||
    'CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_frt_%s\n' ||
    'ON logs (created_at, frt_ms)\n' ||
    'WHERE is_stream = true\n' ||
    '  AND frt_ms IS NOT NULL\n' ||
    '  AND created_at >= %s\n' ||
    '  AND created_at < %s;\n' ||
    E'\\timing off\n',
    TO_CHAR(quarter_start, 'YYYY-Q'),
    quarter_start,
    quarter_end - INTERVAL '1 day',
    log_count,
    TO_CHAR(quarter_start, 'YYYY-Q'),
    TO_CHAR(quarter_start, 'YYYY"q"Q'),
    EXTRACT(EPOCH FROM quarter_start)::bigint,
    EXTRACT(EPOCH FROM quarter_end)::bigint
  ) AS sql_statement
FROM quarters;

-- ========================================
-- 使用说明
-- ========================================
\echo ''
\echo '=== 使用说明 ==='
\echo '1. 执行本脚本查看数据范围和批次划分'
\echo '2. 复制上面生成的 UPDATE 语句，保存为 frt_backfill_batched.sql'
\echo '3. 逐批执行回填（可以分多天执行）'
\echo '4. 回填完成后，复制索引创建语句，保存为 frt_index_batched.sql'
\echo '5. 执行索引创建脚本'
\echo ''
\echo '手动执行单批示例：'
\echo '  psql -U <user> -d <database> -c "<复制单条UPDATE语句>"'
\echo ''
\echo '一次性执行所有批次：'
\echo '  psql -U <user> -d <database> -f frt_backfill_batched.sql'
\echo ''
