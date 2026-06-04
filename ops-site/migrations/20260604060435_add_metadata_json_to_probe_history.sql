-- Story 1.4: 渠道详情元数据比对
-- 为 probe_history 表添加 metadata_json 列，存储上游元数据（models 列表等）

-- SQLite 不支持 ALTER COLUMN，只能 ADD COLUMN
-- TEXT 类型在 SQLite/MySQL/PostgreSQL 均兼容
ALTER TABLE probe_history ADD COLUMN metadata_json TEXT DEFAULT '';
