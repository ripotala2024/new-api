# P1 source audit: complete log migration inventory

Reviewed source at 3c303276546b0615411c550359cb87f42da17124. This is the migration evidence plan, NOT feature completion. The offline Go logcontract package covers list predicates/order on synthetic DuckDB tables only. All four categories must be matched against real snapshot golden results later.

| Category | Existing source | Source key / creation window | Correction discovery | Read contract |
|---|---|---|---|---|
| Common | model.Log via LOG_DB, logs | id + created_at seconds; site/source_id identity | No generic updated_at; recent reread, usage reconciliation and history sweep | Admin time/id descending, self id descending, explicit model/user LIKE, token/group/channel/request/upstream/IP, stream_error materialized, types 1..6 and all excludes 7 |
| Login | model.LoginLog via LOG_DB, login_logs | id + created_at seconds | No generic updated_at; retention and corrections verified separately | Admin time/id descending, self id descending, login_method/IP, admin username LIKE |
| Drawing | model.Midjourney via DB, midjourneys expected GORM table | id + submit_time; verify unit and table in actual schema | Mutable status/progress/results, no universal updated_at in struct; pending task recheck plus history | id descending, mj_id and admin channel_id; existing image-forward URL policy |
| Task | model.Task via DB, tasks expected GORM table | id + created_at for creation, submit_time for list | updated_at exists; verify mutation paths and monotonic update/watermark | id descending, task_id/platform/status/action, admin channel_id, self user_id scope |

LOG_DB and DB may be different physical databases. User approved exactly one PostgreSQL source; inspect actual deployment and table placement before P2. A missing table, separate database or incompatible schema is a blocker, not permission to silently connect a second database. The provided source-schema.sql reads information_schema only on an explicitly selected isolated database; it does not create indexes or dump sensitive values.

## Output/field safety and known compatibility differences

- Common self: model/log.go formatUserLogs blanks channel_name, removes admin_info/audit_info/stream_status from Other and reassigns display id. Never use display id as source identity. The old Count applies Limit(10000); actual API totals/limit need golden verification, not an assumed SQL count cap.
- Login self: formatUserLoginLogs removes admin_info/audit_info and reassigns display id. Both require trusted user_id before aggregation.
- Task self: model query omits channel_id; controller tasksToDto maps response, never returns TaskPrivateData. Do not copy private_data as detail payload (contains Key). Derive only permitted result metadata through explicit field projection; user-facing URLs/media need authorization and expiry testing.
- Drawing: controller rewrites image URL if MjForwardUrlEnabled. Preserve access checks; do not directly expose unrestricted upstream URLs.
- Existing /api/log/search and /api/log/self/search are deprecated stubs, not functionality requiring a new search route. Actual list filters implement search. Keep old stub compatibility until caller inventory confirms unused.
- Legacy common export differs from list: model filter uses LIKE directly; username equality, order id DESC, no upstream_request_id filter. Preserve existing export semantics in compatibility tests; align new export filters only as a documented enhancement. Existing CSV header 24 columns and billing/Anthropic/cache/ratio rules in controller/log_export_test.go are the golden reference.
- Admin logs stats omit request_id/IP from their accepted params; do not claim identical filters with the list until explicit contract decision. Distinguish RPM/TPM snapshot time from real-time. Exact percentiles and all type counts remain open.
- Offline list plan rejects unknown scopes, unapproved filters, invalid wildcards and legacy type=7 (use separate login category); requires explicit half-open window. Source APIs may silently ignore some invalid input or allow type=7. New safer behavior is an intentional compatibility difference pending UI/API approval.
- No raw request/response or credentials are copied into the analytic fixture. Real full details require allowlists, field-level authorization and sanitization; the offline predicate test is not that security implementation.

## Remaining golden cases before migration

1. Compare actual per-category ID set/order/page totals, filters, timestamps and nulls against source API at a fixed cutoff; verify updated drawing/task and use-time corrections.
2. Admin/self projection and detail/CSV/media authorization, masked credentials and malicious content, column visibility, stable pagination and cursor expiry.
3. Exact existing log statistic card fields, all types/stream error/FRT/percentiles, error code -> IP -> rows and full five-dimensional rollup/Token details with same snapshot.
4. Verify task/log source correction coverage beyond 300 seconds; confirm PG source inventory and one-source constraint before any online development.
