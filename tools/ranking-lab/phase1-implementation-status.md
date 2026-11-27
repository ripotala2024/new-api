# Analytics P1A/P1B implementation status

Authorization commit: 793452f41a770755ca477a1bf2220ccfaa58e378.
Scope: first safe, testable slice only, not P1 completion.

| Item | Status |
|---|---|
| Approved configuration and app pacing primitive | Code and tests added |
| Go DuckDB driver + Parquet round-trip | Code and test added; native build pending CI |
| Durable checksum-only manifest/CURRENT prototype | Code and fixture tests added; real kill/restart and full semantic validation pending |
| Mandatory Redis | Explicit isolated smoke added; Bundle cache and Redis fault scenarios pending |
| 1C1GiB / 4 MB/s evidence probe | Code and fixture tests added; actual device mapping and throughput pending |
| Isolated CI | Workflow added, branch-only, no publication or production access |
| 7d/30d/8M and multiple real rounds | NOT_RUN: real snapshots not supplied |
| Full log parity, Asia/Shanghai rollup, permission filtering, late-update capture, true local incremental maintenance | Pending P1A |
| CGO image amd64/arm64, go.sum | Pending network-enabled verification; CI starts amd64 only |
| P2+ / API / Portal / production | Not authorized; no implementation |

Test machine procedure: run phase1_low_resource.py --output artifacts/p1-resource.json from inside the same constrained cgroup used for the existing phase3_real.py matrix/incremental commands. Use actual mirror manifests and PG baseline. Record cgroup before/after counters plus process metrics and map io.max devices to the PVC. The probe does not enforce I/O, attest device mapping, or prove measured throughput. Hard CPU and memory smoke is not a continuous-load acceptance. Capture elapsed duration, bytes, peak RSS/cgroup memory, observed device I/O and IOPS, spill, queue wait, correction and fresh-data lag. Never generate scale labels from synthetic data. Existing G1-H3 fixtures remain unchanged. No production PG/Redis connections.

Local environment lacks network access to Go module proxy, Docker runtime and Python duckdb package. Native integration and container results cannot be declared PASS from source alone. Review CI and retrieve resolved dependency files before claiming reproducible build. Further P1A/P1B work is needed.
