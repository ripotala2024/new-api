# Redis / batch usage-reconciliation gate fix

Date: 2026-12-04

## Scope

This note records the fix for PR #47's delivery blocker: non-zero usage reconciliation (the ops-site billing anomaly backfill path) was rejected whenever Redis quota caching or in-memory batch quota updates were enabled.

The normal request-time `estimate_token_billing=false` path is unchanged. This change is for an already written consume log whose upstream usage must be corrected and whose financial delta can be a refund or an additional charge.

## Root cause

The old guard in `model/log_usage_reconciliation.go` rejected every non-zero correction when `common.RedisEnabled` or `common.BatchUpdateEnabled` was true. The guard was a local safety rule in this repository. It was not an upstream New API feature and it was not the November channel switch that disables request-time token pre-consumption.

The reason for the rule was real:

- the financial rows are updated in a SQL transaction;
- Redis quota reservations and the batch updater live outside that transaction;
- a process crash between those operations could lose or replay a cache-side delta;
- a stale Redis snapshot could be repopulated while the SQL correction was being committed.

## Fix

The financial receipt remains the source of truth. A unique request ID makes the SQL correction idempotent; a duplicate request returns the stored receipt and never applies the money operation a second time.

For Redis-enabled corrections:

1. A short-lived user quota fence and the existing token mutation fence are set before the balance updates.
2. Redis reservation and delta Lua scripts refuse to mutate a fenced user/token cache. They return a cache miss, so the normal code path falls back to a conditional SQL update.
3. User/token/dept cache snapshots are invalidated while the transaction is protected by the fences.
4. The SQL balance changes and the receipt commit together.
5. After commit, the cache projection is marked applied and the fences are released. If Redis is unavailable or projection fails, the receipt records `pending`/`failed`, retains the error and attempt count, and a master-node background worker retries only cache invalidation. It never repeats the financial SQL correction.

For batch-enabled corrections, the existing in-memory batch writers take the read side of a barrier. Reconciliation takes the write side, flushes pending batch deltas, and performs the direct SQL correction while ordinary batch writers are excluded. This removes the race between the batch map and the correction.

The receipt stores the token key and department identity before commit, so cache recovery does not need to repeat the money operation or depend on a token still existing.

## Files changed

- `model/log_usage_reconciliation.go`: removed the blanket non-zero Redis/batch rejection; added durable cache-sync state and Redis fencing around the SQL correction.
- `model/usage_reconciliation_cache_sync.go`: added retryable post-commit cache projection and status recording.
- `model/quota_reserve.go`: added user/token quota fences to Redis reservation/delta scripts.
- `model/user_auth_cache.go` and `model/user_cache.go`: prevent a fenced user cache from being read or repopulated with a stale quota.
- `model/token_cache.go`: guard token cache reads and cache initialization with the mutation fence.
- `model/utils.go`: serialized reconciliation with the existing batch updater.
- `service/usage_reconciliation_sync.go` and `service/system_task.go`: start the retry worker on the master node.
- `service/usage_reconciliation.go`: distinguish committed financial state from pending cache projection in the response.
- `model/log_usage_reconciliation_test.go`: replaced the old batch safety-gate assertion with a batch-mode correction test.

The existing `model/main.go` AutoMigrate list already includes `UsageReconciliation`; the new receipt fields therefore migrate through the existing model migration path.

## Verification

- Upstream usage reconciliation database fixtures: passed on the PR head.
- Read-only catch-up preview, K3s distribution, ops embedding, embedded session cache and analytics mirror workflows: passed on the PR head.
- Backend CI: root/relaykit/tokenkit vet, build and test passed.
- Frontend CI: typecheck passed; Vitest completed 218 files and 2,663 tests successfully, then the GitHub job was cancelled by the existing long-running test timeout. This is an acceptance/infrastructure follow-up, not a reconciliation failure.
- No main branch, `sync/upstream-2026-11`, PR #46, or production deployment was changed.

## Remaining boundary

The generic batch updater is still an in-process map with periodic flushing. This patch serializes reconciliation with that updater and flushes pending entries before the correction, but it does not turn every ordinary batch delta into a durable cross-process queue. That is a separate broader reliability project.

The cache recovery contract is durable at-least-once projection with idempotent invalidation; the SQL receipt is the exactly-once financial boundary. The PR remains Draft until the full CI and human acceptance gates are complete.
