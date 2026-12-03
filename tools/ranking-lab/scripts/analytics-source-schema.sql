-- Offline source inventory only. Run on the authorized isolated PostgreSQL
-- database; no table reads, no DDL, no DSN/secret output. Inspect schema names.
BEGIN TRANSACTION READ ONLY;
SET LOCAL statement_timeout = '5s';
SELECT table_schema, table_name, column_name, data_type, is_nullable
FROM information_schema.columns
WHERE table_schema NOT IN ('pg_catalog','information_schema')
  AND table_name IN ('logs','login_logs','midjourneys','tasks','channels','users','usage_reconciliations')
ORDER BY table_schema,table_name,ordinal_position;
COMMIT;
