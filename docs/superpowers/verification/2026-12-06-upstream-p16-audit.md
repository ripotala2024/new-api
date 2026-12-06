# P16 — operational script migration disposition

Reviewed candidate 2b1d6f7572748f12a8bee0b386f4d89ea83bbb7b; main f95abcb3743dcf13b6eb5cfa65e44a5a140b1448. All 24 old paths below are intentionally retained as thin compatibility entries; main removed these paths. Read each actual wrapper; verified canonical target exists in full candidate tree. 21 targets match current main by blob and mode. No legacy duplicate implementation.

| Legacy path | Canonical target | Target status |
| --- | --- | --- |
| scripts/build.sh | scripts/manage/build.sh | Exact main blob/mode |
| scripts/cluster.sh | scripts/manage/cluster.sh | Exact main blob/mode |
| scripts/common.sh | scripts/manage/common.sh | Exact main blob/mode |
| scripts/gum-shim.sh | scripts/manage/gum-shim.sh | Exact main blob/mode |
| scripts/migrate.sh | scripts/manage/migrate.sh | Exact main blob/mode |
| scripts/ops.sh | scripts/manage/ops.sh | Exact main blob/mode |
| scripts/registry.sh | scripts/manage/registry.sh | Adapted; see below |
| scripts/service.sh | scripts/manage/service.sh | Adapted; see below |
| scripts/check_claude_latency.py | scripts/diagnostics/check_claude_latency.py | Exact main blob/mode |
| scripts/check_responses_cached_tokens.py | scripts/diagnostics/check_responses_cached_tokens.py | Exact main blob/mode |
| scripts/reproduce_quota_overdraft.py | scripts/diagnostics/reproduce_quota_overdraft.py | Exact main blob/mode |
| scripts/cos-backup.sh | scripts/backup/cos-backup.sh | Adapted; see below |
| scripts/newapi-pg-backup.sh | scripts/backup/newapi-pg-backup.sh | Exact main blob/mode |
| scripts/pg-archive-benchmark.sh | scripts/backup/pg-archive-benchmark.sh | Exact main blob/mode |
| scripts/pg-oss-transfer.sh | scripts/backup/pg-oss-transfer.sh | Exact main blob/mode |
| scripts/migrate_materialized_columns.sql | scripts/database/migrate_materialized_columns.sql | Exact main blob/mode |
| scripts/pg-channel-export.sh | scripts/database/pg-channel-export.sh | Exact main blob/mode |
| scripts/pg-channel-import.sh | scripts/database/pg-channel-import.sh | Exact main blob/mode |
| scripts/pg-cleanup-drop-zy.sh | scripts/maintenance/pg-cleanup-drop-zy.sh | Exact main blob/mode |
| scripts/pg-cleanup-keep-zy.sh | scripts/maintenance/pg-cleanup-keep-zy.sh | Exact main blob/mode |
| scripts/pg-migrate-exclude-zy.sh | scripts/maintenance/pg-migrate-exclude-zy.sh | Exact main blob/mode |
| scripts/pg-purge-monitor.sh | scripts/maintenance/pg-purge-monitor.sh | Exact main blob/mode |
| scripts/pg-purge-user39.NOTES.md | scripts/maintenance/pg-purge-user39.NOTES.md | Exact main blob/mode |
| scripts/pg-purge-user39.sh | scripts/maintenance/pg-purge-user39.sh | Exact main blob/mode |

Four additional script paths reviewed directly against main:
- scripts/manage/registry.sh: single web build replaces obsolete default/classic builds.
- scripts/manage/service.sh: retain upstream dev.sh init-env, explicit .env.local compose and process environment, error propagation, Redis port 6379; do not revert to old insecure defaults.
- scripts/backup/cos-backup.sh: canonical manage/common.sh source path.
- scripts/README.md: documents compatibility and correct K3s YAML location, preserves dry-run/explicit context requirements.

Thus 28 of P15's 154 historical path differences have source dispositions (126 remaining before further review). No operational script executed, especially no cleanup, migration, backup or deployment against production. Dry-run and isolated runtime acceptance still required; compatibility wrappers do not establish execution equivalence for non-CLI importers or SQL clients other than psql. No ancestry change. This is a documentation-only checkpoint, not new CI evidence. Draft/no-main-merge gate remains.
