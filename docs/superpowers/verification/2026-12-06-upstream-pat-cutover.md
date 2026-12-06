# November upstream authentication cutover (integration candidate)

Status: source audit; final CI and live isolated acceptance pending. Do not change production credentials until the upgraded endpoint is available and the owner explicitly approves rotation.

## Upstream behavior that changes existing integrations

- Dashboard credentials now include scoped personal access tokens (PAT, prefix `nap_`), with SHA-256 fingerprint storage, explicit scopes, optional expiry, security verification on creation, and live owner role checks. Relay API keys are separate credentials and are not dashboard PATs.
- On the first start, the upgraded database records `LegacyAccessTokenRetireAt` once (first startup + 30 days); subsequent restarts/nodes reuse the recorded value. Legacy users.access_token credentials stop working after that deadline. Do not extend the deadline or bypass verification. Read the actual deadline on the target deployment.
- Existing Ops station SK + UID and Analytics admin SK values must be inventoried and replaced with appropriately scoped PATs on upgraded stations. The bearer header stays compatible; an explicitly provided New-Api-User must match the verified PAT owner. A missing header is allowed by modern dashboard clients.
- Do not rotate relay-channel API keys solely because of the dashboard PAT change. The upstream usage-by-request-id route remains TokenAuthReadOnly, constrained to the relay token owner.

## Private management routes (minimum route scope; account role/other guards still apply)

| Capability | Scope |
|---|---|
| Read all logs, statistics, failed usage recovery, CSV export | log:read |
| Log archive insertion and historical cleanup (root only) | ops:write |
| Usage reconciliation and manual adjustment | billing:write |
| Read users and groups | user:read |
| Read/edit token records | api_key:read / api_key:write |
| SQL query/template read (still subject to IP whitelist and controller checks) | ops:read |
| SQL execute/template mutation | ops:write |
| System option read/write (root only) | option:read / option:write |
| Channel operations | corresponding channel permission scope and account authorization |

Choose grants per station and service feature, not one indiscriminate root grant. Inventory analytics embedding, balance management, log archive, SQL templates, alerting and other callers separately. Test legacy/new station coexistence, correct/incorrect UID, expiry, revoked scope, role demotion, and end-to-end Ops/Analytics access in an isolated environment. Keep raw PATs out of logs, repository, chat and screenshots. A read-only PAT must never authorize a write merely because its owner is root.

## PAT-EMBED-E2E source implementation

Candidate uses a source-bound 60-second authorization receipt issued by New API's existing AdminAuth and scope policy, then redeemed against Analytics' fixed PostgreSQL, checked against live owner/PAT/scope/expiry and consumed once in Redis. This avoids a new shared secret or configurable authentication origin. Source PAT never goes to Analytics. Read-only bills use log:read, write also requires billing:write plus Ops bill-write RBAC; root-only error overview additionally requires ops:read, governance/delivery ops:write. Keep the legacy path only for pre-PAT sources or before the actual retirement deadline. See analytics-site/docs/embed-configuration.md for rollout and source read privileges. The three-service change adds an AutoMigrate table; all affected migrations and old/new coexistence must be verified before merge.

Automated regressions added: controller/analytics_embed_grant_test.go (real AdminAuth + SQLite scope and retirement contract); ops-site/internal/shell/server/analytics_source_grant_test.go (same station routing, no downgrade, no redirect, no credential reflection); analytics-site/qa/embed-pat-fixture.sql + embed-pat-e2e.py (real isolated source PG/Redis/HTTP contract, after existing legacy fixture tests in analytics-mirror.yml). These are complementary, NOT a substitute for the real end-to-end acceptance in #47. No build/test execution yet.

## Real three-service acceptance runner (not executed)

Run `node ops-site/qa/analytics-ui/pat-cutover-e2e.mjs` against a freshly provisioned disposable upgraded deployment of the SAME candidate SHA. No mocks. Keep all secrets in the test process environment, not CLI arguments, shell history, screenshots, traces or reports. The runner never changes the retirement deadline or station configuration. Prepare these prerequisites separately:

- Upgrade a copy of synthetic pre-upgrade data; start New API through the normal migration. Set its recorded legacy-retirement option to the past ONLY in the disposable fixture and restart/reload according to the actual upstream behavior. Preserve a previously valid legacy SK for negative assertions. Seed a completed bill date with nonzero usage in the Analytics mirror, wait for snapshot readiness, and use a fresh bill scope (no existing jobs).
- Create two PATs owned by the same enabled fixture root: read has only log:read, write has log:read + billing:write. Configure two Ops station entries with these respective credentials, the same New API origin and same Analytics origin. Create a reader with read access to overview/logs/rank/bills, and a writer with bill write access. No standalone Analytics login cookie.
- Environment prefix `PAT_EMBED_E2E_`: ACK=isolated-retired-fixture; NEW_API, OPS, ANALYTICS (exact origins; Analytics target must use trusted HTTPS per the current station registry; New API/Ops may use trusted HTTPS or loopback HTTP); UID, READ_PAT, WRITE_PAT, LEGACY_SK, READ_STATION, WRITE_STATION, READER_USER, READER_PASSWORD, WRITER_USER, WRITER_PASSWORD, BILL_DATE (YYYY-MM-DD), BILL_USER_ID, PG_SERVICE (libpq service for the dedicated fixture source PG with read-only access to receipt records). Use `OPS_BROWSER_MODULE_DIR` containing playwright-core, `CHROME_BIN` and installed psql. Use a dedicated libpq service definition and its password file or service-file credentials. The runner passes an explicit service connection, strips inherited PG connection overrides except service/passfile paths, forces read-only, and removes acceptance secrets from the psql child environment. Do not set DEBUG/PWDEBUG or enable browser tracing.
- The runner checks actual management calls, legacy rejection, real issuer scope/UID/page/parent/bill-write binding and both receipt/ticket replay denial, four rendered embedded pages with real exchange, /me and successful data requests (both warm-cache and cold-job responses), verifies newly minted source receipt fingerprint matches the PAT used for direct management API immediately at exchange before expiry/cleanup, checks both sides of bill authorization, creates one new nonempty fixture bill, checks read-only preview/download/mutation fences, then voids/deletes only the new fixture bill using the authorized writer. Failure is nonzero and can leave a fixture bill for inspection; discard the isolated deployment instead of reusing production data.
- This core runner complements the service-level negative tests. Complete remaining merge-gate cases (cross-source, expired/revoked PAT, scope changes, owner demotion/disable, inference credential, root pages, replay, legacy coexistence and existing-session lifetime), migration/rollback, PG privileges and full build/tests on the same final SHA. No PASS evidence exists yet. Run with fresh fixture per attempt. Never weaken assertions solely to make the gate pass.

Restricted PG access note: do not grant a previously restricted Analytics reader blanket access to options or other secret-bearing tables just to enable cutover. If current source privileges do not suffice, a DBA-reviewed narrow authorization interface or equivalent isolation is an additional deployment gate. Root-capable existing source connections do not require widening privileges. Do not change production privileges as part of the merge.

Follow-up source review: the Ops ticket client now suppresses arbitrary upstream error text and credential-reflecting ticket fields for both legacy and PAT stations (known legacy error codes remain compatible). Error-attribution background delivery deduplicates only after a station has independently obtained its own authorized delivery session; a read-only PAT registered earlier for the same Analytics origin no longer suppresses the authorized delivery station. A failed/ambiguous claim is still never retried via another station in the same cycle. Foreground explicit station routing remains unchanged. Targeted regression tests added, pending execution.
