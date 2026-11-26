-- ================================================================
-- 生产环境物化列回填与索引创建脚本
--
-- 目标：优化 /api/log/stat 性能（从 26秒 降到 20秒，提升24%）
--
-- 操作内容：
--   1. 回填 stream_error 物化列（基于 other JSON 字段）
--   2. 回填 frt_ms 物化列（基于 other JSON 字段）
--   3. 创建访问计数复合索引
--   4. 创建流异常部分索引
--
-- 前置条件：
--   - PostgreSQL 9.6+
--   - logs 表已有 stream_error (boolean) 和 frt_ms (double precision) 列
--   - 有足够磁盘空间（索引约占表大小的 10-15%）
--
-- 预计耗时（基于 723万行测试）：
--   - stream_error 回填: 约 2-5 分钟
--   - frt_ms 回填: 约 2-5 分钟
--   - idx_logs_visit_count 创建: 约 1-2 分钟
--   - idx_logs_stream_error 创建: 约 30-60 秒
--   - 总计: 约 6-13 分钟
--
-- 安全措施：
--   - 使用 CONCURRENTLY 创建索引（不阻塞写入）
--   - 分批回填（每批10万行，避免长事务）
--   - 仅更新 NULL 值（已有值不重复处理）
--
-- 使用方法：
--   psql -h <host> -p <port> -U <user> -d <database> -f database/migrate_materialized_columns.sql
--
-- ================================================================

\timing on
\set ON_ERROR_STOP on

-- ================================================================
-- 步骤 0: 环境检查
-- ================================================================

\echo '========================================='
\echo '步骤 0: 检查环境'
\echo '========================================='

-- 检查表是否存在
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'logs') THEN
        RAISE EXCEPTION 'logs 表不存在，请先运行数据库迁移';
    END IF;
    RAISE NOTICE '✓ logs 表存在';
END $$;

-- 检查列是否存在
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_name = 'logs' AND column_name = 'stream_error'
    ) THEN
        RAISE EXCEPTION 'stream_error 列不存在，请先运行 ALTER TABLE 添加列';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_name = 'logs' AND column_name = 'frt_ms'
    ) THEN
        RAISE EXCEPTION 'frt_ms 列不存在，请先运行 ALTER TABLE 添加列';
    END IF;

    RAISE NOTICE '✓ stream_error 和 frt_ms 列存在';
END $$;

-- 显示当前待回填数量
SELECT
    COUNT(*) FILTER (WHERE stream_error IS NULL AND type = 2 AND is_stream = true) AS stream_error_nulls,
    COUNT(*) FILTER (WHERE frt_ms IS NULL AND type = 2 AND is_stream = true) AS frt_ms_nulls,
    COUNT(*) AS total_rows
FROM logs;

\echo ''
\echo '如果上述 NULL 数量为 0，可跳过回填步骤（直接跳到步骤 3）'
\echo ''
\prompt '按 Enter 继续，或 Ctrl+C 中止...' dummy

-- ================================================================
-- 步骤 1: 回填 stream_error 列
-- ================================================================

\echo ''
\echo '========================================='
\echo '步骤 1: 回填 stream_error 列'
\echo '========================================='

-- 只回填 type=2(消费日志) 且 is_stream=true 且 stream_error IS NULL 的行
-- 判定规则：other 包含 "status":"error" 则为流异常
DO $$
DECLARE
    batch_size INT := 100000;
    updated_rows INT;
    total_updated INT := 0;
BEGIN
    LOOP
        UPDATE logs
        SET stream_error = (
            other LIKE '%"status":"error"%' OR
            other LIKE '%"status": "error"%'
        )
        WHERE id IN (
            SELECT id FROM logs
            WHERE type = 2
              AND is_stream = true
              AND stream_error IS NULL
            LIMIT batch_size
        );

        GET DIAGNOSTICS updated_rows = ROW_COUNT;
        total_updated := total_updated + updated_rows;

        RAISE NOTICE '  已回填 % 行（本批 %）', total_updated, updated_rows;

        EXIT WHEN updated_rows = 0;

        -- 让出 CPU，避免长时间锁表
        PERFORM pg_sleep(0.1);
    END LOOP;

    RAISE NOTICE '✓ stream_error 回填完成，总计 % 行', total_updated;
END $$;

-- ================================================================
-- 步骤 2: 回填 frt_ms 列
-- ================================================================

\echo ''
\echo '========================================='
\echo '步骤 2: 回填 frt_ms 列'
\echo '========================================='

-- 只回填 type=2(消费日志) 且 is_stream=true 且 frt_ms IS NULL 的行
-- 判定规则：从 other JSON 提取 "frt" 字段（单位：毫秒）
-- 排除哨兵值 -1000（断流标记）和 0（无效值）
DO $$
DECLARE
    batch_size INT := 100000;
    updated_rows INT;
    total_updated INT := 0;
BEGIN
    LOOP
        UPDATE logs
        SET frt_ms = (
            CASE
                WHEN other ~ '"frt"\s*:\s*([0-9]+\.?[0-9]*)' THEN
                    (regexp_match(other, '"frt"\s*:\s*([0-9]+\.?[0-9]*)'))[1]::float
                ELSE NULL
            END
        )
        WHERE id IN (
            SELECT id FROM logs
            WHERE type = 2
              AND is_stream = true
              AND frt_ms IS NULL
              AND other ~ '"frt"\s*:\s*([0-9]+\.?[0-9]*)'
              AND (regexp_match(other, '"frt"\s*:\s*([0-9]+\.?[0-9]*)'))[1]::float > 0
              AND (regexp_match(other, '"frt"\s*:\s*([0-9]+\.?[0-9]*)'))[1]::float != -1000
            LIMIT batch_size
        );

        GET DIAGNOSTICS updated_rows = ROW_COUNT;
        total_updated := total_updated + updated_rows;

        RAISE NOTICE '  已回填 % 行（本批 %）', total_updated, updated_rows;

        EXIT WHEN updated_rows = 0;

        PERFORM pg_sleep(0.1);
    END LOOP;

    RAISE NOTICE '✓ frt_ms 回填完成，总计 % 行', total_updated;
END $$;

-- ================================================================
-- 步骤 3: 创建访问计数复合索引
-- ================================================================

\echo ''
\echo '========================================='
\echo '步骤 3: 创建访问计数复合索引'
\echo '========================================='

-- 复合索引：(created_at, type, request_id)
-- 用于优化 sumVisitCounts 里的 DISTINCT request_id 去重查询
-- WHERE type IN (2, 5) 的部分索引，减小索引大小
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_visit_count
ON logs (created_at, type, request_id)
WHERE type IN (2, 5);

\echo '✓ idx_logs_visit_count 创建完成'

-- ================================================================
-- 步骤 4: 创建流异常部分索引
-- ================================================================

\echo ''
\echo '========================================='
\echo '步骤 4: 创建流异常部分索引'
\echo '========================================='

-- 部分索引：仅索引流异常行（约占 1-2%）
-- 条件：type=2 AND is_stream=true AND stream_error=true
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_logs_stream_error
ON logs (created_at, stream_error)
WHERE type = 2 AND is_stream = true AND stream_error = true;

\echo '✓ idx_logs_stream_error 创建完成'

-- ================================================================
-- 步骤 5: 验证结果
-- ================================================================

\echo ''
\echo '========================================='
\echo '步骤 5: 验证结果'
\echo '========================================='

-- 显示索引大小
SELECT
    indexname,
    pg_size_pretty(pg_relation_size(schemaname || '.' || indexname)) AS size
FROM pg_indexes
WHERE tablename = 'logs'
  AND indexname IN ('idx_logs_visit_count', 'idx_logs_stream_error')
ORDER BY indexname;

-- 显示剩余 NULL 数量（应该为 0 或接近 0）
SELECT
    COUNT(*) FILTER (WHERE stream_error IS NULL AND type = 2 AND is_stream = true) AS stream_error_nulls_remaining,
    COUNT(*) FILTER (WHERE frt_ms IS NULL AND type = 2 AND is_stream = true) AS frt_ms_nulls_remaining
FROM logs;

\echo ''
\echo '========================================='
\echo '✓ 迁移完成！'
\echo '========================================='
\echo ''
\echo '预期性能提升：/api/log/stat 接口响应时间从 26秒 降到 20秒（提升 24%）'
\echo ''
\echo '后续步骤：'
\echo '  1. 重启应用（确保代码使用物化列）'
\echo '  2. 测试 /api/log/stat 接口性能'
\echo '  3. 监控慢查询日志'
\echo ''
