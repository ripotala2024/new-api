-- Compatibility entry point for psql. Canonical script: scripts/database/migrate_materialized_columns.sql
\set ON_ERROR_STOP on
\ir database/migrate_materialized_columns.sql
