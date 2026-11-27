# analytics-site · P1B offline foundation

Authorized in PR #15, design in [V1.1](../tools/ranking-lab/design-analytics-site.md). No HTTP server, PostgreSQL connector, live synchronization, Portal, release, or production deployment exists here. The eventual React/Tailwind Vite bundle will be embedded at P4; do not create a placeholder online UI now.

- Config validates 120/300 seconds, 4,000,000 B/s, Asia/Shanghai, one DuckDB thread. IOPS is not approved yet (0 = disabled; 100 app ops/s remains candidate).
- Limits: bounded application pacing primitive, not wired to DuckDB internal I/O; not physical IOPS enforcement.
- DuckDB driver + local 100-row Parquet round-trip; checksum-only manifest/CURRENT prototype, single caller writer, no production semantic gate or GC.
- Redis required for explicit isolated smoke; no keys are flushed; no production configuration. Redis resource budget is independent.
- P1 dependency versions and checksums are pinned in go.mod/go.sum from successful isolated CI 45936109269 (amd64). Subsequent CI enforces read-only module builds and tidy consistency; arm64 still needs native validation.

Run in an isolated network-enabled development checkout:
```sh
cd analytics-site
go mod download
go mod verify
go mod tidy -diff
go test -mod=readonly ./...
go build -mod=readonly -o bin/analytics-site ./cmd/analytics-site
bin/analytics-site check
# start dedicated test Redis separately; never point this at production:
ANALYTICS_TEST_REDIS_URL=redis://127.0.0.1:6379/15 bin/analytics-site smoke
docker build -t analytics-site:p1-local .
docker run --rm --cpus=1 --memory=1g analytics-site:p1-local check
```

CI only builds/tests this branch and uses an isolated Redis service; no registry push. The smoke is synthetic evidence, not 1C1GiB continuous load or I/O acceptance. P2+ requires separate approval.

### Physical delta experiment

The smoke now also builds three immutable Parquet day files, applies a corrected event moving across a China-day boundary, reuses an untouched day, compares every narrow fixture row in the old and new manifest, and verifies no-op replay. The bounded (<=1000 rows) authoritative batch and staging use DuckDB SQL; old files are scanned for matching event identities, and checksum validation still reads all referenced files. No source discovery, tombstones, full log/rollup contract, hot micro-shards, production I/O pacing or scale guarantee is implemented by this experiment.

### Application I/O pacing fixture

The smoke now copies a 1 MiB synthetic file through the configured combined read/write token pacing budget (4,000,000 B/s by default), charging before each bounded read and write, with byte/op/duration metrics and checksum comparison. Partial writes and cancellation are tested. This proves a reusable paced application stream primitive only. DuckDB native COPY, filesystem writeback/fsync, Parquet source discovery and verification are not rate-controlled by this primitive. Do not claim actual sync disk or physical IOPS acceptance; P2 integration and real resource tests remain mandatory.
