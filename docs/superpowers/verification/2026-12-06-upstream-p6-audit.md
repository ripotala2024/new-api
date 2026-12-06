# P6: bounded quota fix and upstream ownership

Baseline 83f3c4438bf306d49ad37e305be680a6eccd7e40. No CI dispatch, main merge or production deployment.

Source comparison of official QuantumNous/new-api main, sync baseline 46eee882, private main f95abcb3, and common ancestor ca86f03f: asynchronous Redis changes and process-local batching predate this integration. Official main also contains the newer cache-first reservation path. Private department accounting and reconciliation are separate. P4/P5 protect against cache failure fallback in batch mode and stale-high cache in synchronous reservations, respectively.

P6 preserves the existing batch contract; only synchronous wallet debit and token credit/debit now schedule asynchronous cache changes after a database write returns without error. This avoids a cache mutation on an explicitly failed write. The user credit path already does this. It is not a proof of cache/SQL atomicity, durable commit certainty, row existence, or exactly-once settlement. Added a GORM fault-injection regression with distinct credit/debit tokens and a bounded async observation window; included in the existing scoped CI entry. Tests are not executed in this turn.

Historical architecture is tracked in #87. No unapproved persistent queue, runtime flag change, or blanket retry of ambiguous SQL errors. Redis atomic reservation against a shared live key does not by itself approve two over-limit requests; the unsafe examples require stale hydration/fallback or failed persistence. A genuine batch-durable fix remains a separate design and acceptance gate. Preserve the human independent-environment and explicit merge approval requirements in PR #47.
