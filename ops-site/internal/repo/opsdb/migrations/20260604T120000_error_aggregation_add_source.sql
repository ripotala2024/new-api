-- 增加 source 字段
ALTER TABLE error_aggregation ADD COLUMN source TEXT NOT NULL DEFAULT 'mainstation';

-- 删除旧索引
DROP INDEX IF EXISTS idx_error_aggr_channel_window;

-- 创建新 UNIQUE 索引（包含 source）
CREATE UNIQUE INDEX IF NOT EXISTS idx_error_aggr_unique
ON error_aggregation(channel_id, error_code, window_start, source);

-- 查询优化索引（按 source + 时间排序）
CREATE INDEX IF NOT EXISTS idx_error_aggr_source_time
ON error_aggregation(source, window_start DESC);

-- 渠道详情页按时间窗查询的复合索引
CREATE INDEX IF NOT EXISTS idx_error_aggr_channel_time
ON error_aggregation(channel_id, window_start DESC);

-- 创建 cron_watermark 表
CREATE TABLE IF NOT EXISTS cron_watermark (
    job_name TEXT PRIMARY KEY,
    last_ts DATETIME NOT NULL,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
