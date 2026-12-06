# P8: wallet schema width consistency

Baseline 3ada8af6f683939316770a4136c2825f2f582193; no main merge, production DDL or CI dispatch.

- Both private main f95abcb3 and original sync 46eee882 declare four wallet columns as type:int. Official upstream main also requires 64-bit wallet columns before migration. The candidate's schema and guard therefore disagree. Explicit bigint tags on exactly quota, used_quota, aff_quota, aff_history; repeat the existing guard after AutoMigrate. Preserve the intentional manual-upgrade requirement and existing override semantics; do not enable the override.
- Extend existing three-dialect schema stability fixture with a uniquely named disposable table, real column metadata inspection for PostgreSQL/MySQL, >32-bit values, and repeated migration checks. SQLite verifies values without assuming type affinity metadata equals PostgreSQL. No fixture accesses or alters a production users table.
- Document offline preflight, backup, reviewed widening DDL, restart and rollback boundaries in the independent acceptance gate. Old deployment schema and actual DDL duration are unverified. No Go tests, real database upgrade or full build executed in this turn. Keep Draft.
