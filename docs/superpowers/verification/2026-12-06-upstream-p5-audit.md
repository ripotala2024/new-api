# P5: synchronous quota guard and CI entry repair

Baseline 5cec37b1123eeb68908d5afef2e9383134969840. No main merge or CI dispatch.

## Source defects and repair

- P4's workflow had a truncated single-quoted Redis test regexp followed by duplicated PostgreSQL/MySQL/schema steps. Rebuilt it from the pre-P4 workflow, retaining all original fixture steps once, with a Redis service and an explicit closed test regexp. Do not count an undispatched workflow as passing.
- In synchronous mode, cache success previously caused an unconditional SQL delta. A cache rebuilt from an old snapshot or lagging another pod's durable debit could approve 3 against cache 10 while SQL had only 2. The durable update now has a balance condition; known insufficient funds return false, missing records remain errors, and the existing optimistic cache compensation is retained. The guard is local to limited-user/token reservations; no batch behavior or environment setting changed. Added a regression for the stale-high cache case, including exact-boundary success, durable used_quota and both user/token paths.

## Remaining G5 blockers

- Batch wallet and token deltas still live in process memory before flush. Cold cache rehydration (including eviction, expiry, or Redis restart) can authorize against SQL before another pod flushes. A local barrier or longer TTL does not solve this. Do not use batch mode in a deployment acceptance claim until durable accounting is resolved; no production configuration changed.
- Even non-batch cache errors and DB outcomes may be ambiguous; cache false negatives, asynchronous delta duplication, deletion/recreation and ambiguous commit/retry behavior need separate tests. This guard alone is not end-to-end exactly-once settlement. Department quota, unlimited token settlement, quota adjustments, refunds and reconciliation are separate paths.
- A durable solution should either synchronously persist all balance-affecting writes while using Redis as advisory cache, or introduce a persistent idempotent reservation journal and atomic shared-state protocol. Both affect throughput and require a reviewed decision, rollout drain of old in-memory deltas, multi-pod fault tests and load measurements. Do not claim that merely disabling batching at runtime drains other pods.

No Go compilation or test execution in this turn; exact branch and CI evidence to be recorded in PR. Keep Draft, no main merge, no deployment, and no CI without user quota approval.
