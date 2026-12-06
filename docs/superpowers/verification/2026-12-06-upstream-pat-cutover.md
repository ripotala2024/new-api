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
