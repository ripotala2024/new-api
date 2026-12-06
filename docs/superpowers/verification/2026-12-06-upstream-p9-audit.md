# P9: restore PostgreSQL migration idempotency and statistics gate

Baseline d1f207ac18847756437cdae2cdc574b925c5590c. Rebuilt the malformed migration_dialector.go from original sync 46eee882 (blob f560409373d43947b8dbb3227d97c2fa9d7cb927), retaining its MySQL decimal default, PG CHAR length and unique constraint code. Reapplied the intended private float aliases and cast-default normalization using literal replacements, avoiding duplicate declarations and malformed regex. Existing tests for real differences remain.

Expanded the rollback-only PostgreSQL fixture: genuine varchar widening, 8192 generated rows, one targeted ANALYZE, pg_stats presence for four columns, natural request_id index plan, and three consecutive unchanged-schema AutoMigrate passes without any re-ANALYZE. Includes existing stub tests in the targeted CI regexp and path filters. Actual database tests and full restart verification remain pending. No production DDL, no automatic ANALYZE, no main merge or CI dispatch.
