# Analytics P1A/P1B implementation status

Authorization commit: 793452f41a770755ca477a1bf2220ccfaa58e378.
Scope: approved P1 implementation slices, not P1 completion.

| Item | Status |
|---|---|
| Approved configuration and app pacing primitive | Code and tests added |
| Go DuckDB driver + Parquet round-trip | Code and test added; amd64 CI build and synthetic smoke PASS |
| Durable checksum-only manifest/CURRENT prototype | Go checksum-only fixture tests PASS; offline real subprocess-exit/restart tests PASS in CI 45935991903; production semantic validation pending |
| Mandatory Redis | Explicit isolated smoke added; Bundle cache and Redis fault scenarios pending |
| 1C1GiB / 4 MB/s evidence probe | Unit tests PASS; actual device mapping and throughput pending |
| Isolated CI | Workflow added, branch-only, no publication or production access |
| 7d/30d/8M and multiple real rounds | NOT_RUN: real snapshots not supplied |
| Asia/Shanghai mixed-day and local incremental day bucket semantic prototype | Added offline fixture reference; true Parquet incremental and PG semantics pending |
| Full log parity, permission grain, late-update capture, physical incremental maintenance | Pending P1A |
| CGO image amd64/arm64, go.sum | amd64 build/smoke PASS; resolved go.mod/go.sum committed; arm64 pending |
| P2+ / API / Portal / production | Not authorized; no implementation |

Test machine procedure: run phase1_low_resource.py --output artifacts/p1-resource.json from inside the same constrained cgroup used for the existing phase3_real.py matrix/incremental commands. Use actual mirror manifests and PG baseline. Record cgroup before/after counters plus process metrics and map io.max devices to the PVC. The probe does not enforce I/O, attest device mapping, or prove measured throughput. Hard CPU and memory smoke is not a continuous-load acceptance. Capture elapsed duration, bytes, peak RSS/cgroup memory, observed device I/O and IOPS, spill, queue wait, correction and fresh-data lag. Never generate scale labels from synthetic data. Existing G1-H3 fixtures remain unchanged. No production PG/Redis connections.

Local environment lacks network access to Go module proxy, Docker runtime and Python duckdb package. Native integration and container results cannot be declared PASS from source alone. Review CI and retrieve resolved dependency files before claiming reproducible build. Further P1A/P1B work is needed.

Second slice: phase1_mixed_rollup.py uses explicit source identity (including source_id=0), mixed complete and partial Asia/Shanghai days, exact RequestState merge under the simplified simulator metrics, COW dirty-day updates, and explicit restricted/filter fallback to facts. It refuses unsupported scopes and is not a production storage implementation. The original UTC DailyRollup now refuses unrestricted aggregate use for restricted contexts. Golden SQL/card/complete log comparison, physical Parquet writes, long-history correction capture and scale testing remain pending.

CI evidence (observed completed success): https://github.com/ripotala2024/new-api/actions/runs/45934906102 and https://github.com/ripotala2024/new-api/actions/runs/45935034851. Both ran unit tests, native Go build, Docker image build and isolated 1 CPU/1 GiB Redis/Parquet smoke. Synthetic evidence only. New checkpoint generation protocol and process exit/restart regression are a separate pending CI slice.

Third/fourth slice: physical Go/DuckDB Parquet narrow-fact COW experiment (bounded explicit authoritative batch, source identity, China business day, dirty old/new day versions, exact persisted read-back, old/new fixture row comparison, duplicate no-op). Candidate never publishes itself; synthetic smoke explicitly publishes via existing manifest prototype. Actual key lookup still scans old files; current snapshot verification hashes all referenced files; full log schema, source polling, exact production rollups, tombstones, hot micro-shards and application I/O integration remain open. New CI results must be observed before PASS is recorded.

Low-resource scale gate added: explicit 7d/30d/8m, actual raw SHA/count/range, current cgroup limits, per-device I/O counter deltas and OOM evidence; same-snapshot timing/reconcile wrapper, no-input status NOT_RUN, missing references INCOMPLETE, complete evidence EVIDENCE_READY_FOR_REVIEW (never overall PASS). Child runner now avoids PIPE deadlock, times out and fails on missing/failed profiles. Real inputs still unavailable.

Source audit and offline list predicate contract: [phase1-log-compatibility.md](phase1-log-compatibility.md) documents four categories, source DB placement/updates, actual admin/self filtering/order and security requirements, existing deprecated routes and CSV differences. New Go logcontract fixture tests use real DuckDB for all four list categories and fail-closed scopes. scripts/analytics-source-schema.sql is a metadata-only isolated PG inventory. No claim of actual log projection/detail, card, export or full parity; actual database layout and golden samples are still blockers.

Observed CI evidence: 45935991903 completed success (actual Python subprocess exit/restart regression, image and constrained smoke); 45936109269 job completed success (actual Go Parquet COW smoke under 1 CPU/1 GiB, changed=1, dirty days=2, reused files=1, written files=1, written rows=2, key lookup files=3, no-op replay verified). Source module lock extracted from the successful CI's explicit dependency-only output and committed; subsequent builds use -mod=readonly and tidy -diff. These results are synthetic fixture evidence, not full log/stat parity or real 4 MB/s sync acceptance. 45936220988 Python and Go tests/build observed success, container smoke was pending at review. Four-category logcontract new tests pending next CI.

Additional P1B pacing slice: limits.Copy implements bounded combined application read/write reservation and records actual/charged bytes, read/write operations and elapsed time; unit tests cover data integrity, pacing, short writes and cancellation. Container smoke adds actual local file transfer at configured budget. Native DuckDB I/O and physical device limits are not controlled by this primitive; actual sync still pending. No PG connector or online code added.
