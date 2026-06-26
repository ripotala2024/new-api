# Code Review: Channel Error Aggregation (Stories 2.1-2.3)

**Date**: 2026-06-04  
**Reviewer**: gstack-review (AI-assisted)  
**Branch**: `worktree-channel-error-aggregation`  
**Commits**: e560b914b → 1435c6939

---

## Executive Summary

**Verdict**: ✅ **APPROVED** (with post-fixes applied)

Two-pass review completed:
1. **Critical Pass**: 1 blocker (missing LatestTimestamp field)
2. **Adversarial Pass**: 8 issues (semantic correctness + production safety)

All 9 issues fixed and verified. Code is production-ready.

---

## Review Passes

### Pass 1: Critical Review (Fix-First)

**Findings**: 1 blocker

- **[BLOCKER] Missing LatestTimestamp field**: `error_aggregation_repo.go` Upsert always updated LatestSample because comparison `existing.LatestTimestamp < agg.LatestTimestamp` was always true (zero-value vs any time). Added field to AggregatedError struct and DB model.

**Status**: ✅ Fixed in commit `a0c8f4c5b`

### Pass 2: Adversarial Review

**Findings**: 8 issues (3 P0 semantic + 5 P1 safety/hygiene)

#### P0 — Semantic Correctness

1. **[P0] error_parser: map iteration order non-determinism**
   - Location: `error_parser.go:25`
   - Impact: High-rate error bursts split into multiple low-count buckets due to random error_code assignment
   - Fix: Replaced map with priority-ordered slice

2. **[P0] aggregator: LatestTimestamp field missing** (duplicate from Pass 1, included for completeness)
   - Location: `aggregator.go:49`
   - Impact: Sample update condition always true
   - Fix: Added LatestTimestamp to AggregatedError

#### P1 — Production Safety

3. **[P1] mainstation source: OOM risk on first-run backfill**
   - Location: `source_mainstation.go:50`
   - Impact: 24h backfill with high error rate could exhaust memory
   - Fix: Added Limit(10000) + log warn when hit

4. **[P1] mainstation source: time range boundary mismatch**
   - Location: `source_mainstation.go:44`
   - Impact: Boundary-second duplicate counting (mainstation [since, until) vs probe (since, until])
   - Fix: Changed to (since, until] for consistency

5. **[P1] sources: sample field unbounded**
   - Location: `source_mainstation.go:67`, `source_probe.go:54`
   - Impact: SQLite WAL bloat from large content fields
   - Fix: Truncated to 500 bytes

6. **[P1] main.go: mainstation PG conn pool unbounded**
   - Location: `cmd/ops-site/main.go:89`
   - Impact: Multi-instance ops-site could exhaust main station PG connections
   - Fix: Added MaxOpen=2, ConnMaxIdleTime=5min

7. **[P1] main.go: mainstation job timeout too short**
   - Location: `cmd/ops-site/main.go:145`
   - Impact: First-run backfill could timeout before completing
   - Fix: Increased from 60s to 5min

#### P1 — Operational Hygiene

8. **[P1] migration: missing IF NOT EXISTS**
   - Location: `migrations/20260604T120000_error_aggregation_add_source.sql:10,14`
   - Impact: Startup failures on partial-rollback re-execution
   - Fix: Added IF NOT EXISTS to all CREATE INDEX

9. **[P1] dead branches: common.UsingMySQL checks**
   - Location: `error_aggregation_repo.go:78`, `cron_watermark.go:57`
   - Impact: Misleading code suggesting MySQL support when ops-site is SQLite-only
   - Fix: Removed unused branches

**Status**: ✅ All fixed in commit `1435c6939`

---

## Verification

### Tests
- ✅ 23/23 tests passing in `internal/job/erroraggr`
- ✅ 35/35 tests passing across `internal/job`, `internal/repo`, `internal/handler/errors`
- ✅ aggregator_test updated for LatestTimestamp field

### Build
- ✅ Go build success
- ✅ TypeScript type check success

### Migration
- ✅ SQLite schema verified (source field + indexes + cron_watermark table)

---

## Architecture Review

### Strengths

1. **Unified Data Model**: `source` field elegantly unifies mainstation + probe errors in single table
2. **Time Window Alignment**: `time.Truncate(5 * time.Minute)` ensures cross-instance consistency
3. **Idempotency Design**: UNIQUE constraint + ON CONFLICT + transaction-wrapped watermark
4. **Three-Tier Error Parsing**: other JSON → content regex → "unknown" fallback maximizes extraction coverage
5. **Clean Layering**: Job → Source → Parser → Aggregator → Repo separation

### Areas of Concern (Now Addressed)

1. ~~Map iteration order~~ → Fixed with priority slice
2. ~~Missing timestamp tracking~~ → Fixed with LatestTimestamp field
3. ~~Unbounded queries~~ → Fixed with Limit(10000)
4. ~~Connection pool exhaustion~~ → Fixed with MaxOpen=2
5. ~~Migration safety~~ → Fixed with IF NOT EXISTS

---

## Test Coverage

| Component | Coverage | Notes |
|-----------|----------|-------|
| error_parser | ✅ Comprehensive | 7 regex patterns + JSON + fallback |
| aggregator | ✅ Comprehensive | Time windows + grouping + sources |
| source_mainstation | ❌ Mock-based | Requires sqlexec mock |
| source_probe | ❌ Mock-based | Requires repo mock |
| job | ❌ Integration | Requires full deps |
| repo | ✅ Unit | CRUD + upsert idempotency |

**Recommendation**: Add integration tests for jobs (already noted in plan Task 18).

---

## API Design Review

**GET /api/errors**

Strengths:
- Clean filter params (channel_id, source, time range)
- Standard pagination
- Proper DTO separation

Potential Future Enhancements:
- Aggregation level parameter (5min / 1h / 1d)
- Error code filter (e.g., `?error_code=timeout,rate_limit`)
- Count threshold filter (e.g., `?min_count=10`)

---

## Frontend Review

**Components**: ErrorPanel, ErrorTrendChart, ErrorListTable

Strengths:
- TanStack Query for data fetching
- Recharts stacked bar chart (industry standard)
- Time range + source filter tabs

Minor Notes:
- ErrorTrendChart data transformation is client-side (acceptable for <1000 records)
- No debouncing on time range changes (acceptable for infrequent user action)

---

## Security Review

✅ **No SQL injection risks**: All queries use parameterized statements  
✅ **No XSS risks**: React auto-escapes, sample field displayed as text  
✅ **No authorization bypass**: API requires valid JWT (existing middleware)  
✅ **No rate limiting needed**: Read-only endpoint with pagination  

---

## Performance Considerations

### Current Design (Acceptable for MVP)

- 5-minute windows = ~288 records/channel/day
- 100 channels × 7 days = ~200K rows (SQLite handles well)
- Indexes on (source, window_start) optimize common queries

### Future Optimizations (If Needed)

1. **Partitioning**: Monthly partitions if data exceeds 1M rows
2. **Aggregation**: Pre-compute hourly/daily rollups
3. **Caching**: Redis cache for "last 24h" queries (30s TTL)

---

## Deployment Checklist

- [x] Migration SQL idempotent (IF NOT EXISTS added)
- [x] Backward-compatible (new columns have defaults)
- [x] Cron jobs registered in main.go
- [x] Connection pool configured
- [x] Tests passing
- [x] Build successful

---

## Conclusion

Stories 2.1-2.3 implementation is **production-ready** after applying 9 fixes across 2 review passes.

**Key Achievements**:
- Unified architecture for mainstation + probe errors
- Robust idempotency and time window design
- Comprehensive error parsing with fallback
- Clean separation of concerns

**Next Steps** (per original plan):
- Story 2.4: Frontend integration into channel detail page
- Story 2.5: End-to-end testing with real data
- (Optional) Story 2.6: Probe error aggregation enhancement

**Approver**: Ready to merge to main after final QA confirmation.

---

**Review Completed**: 2026-06-04  
**Final Commit**: 1435c6939
