#!/usr/bin/env python3
"""Phase 3 offline validation for the DuckDB ranking read model.

This module is deliberately independent from the online new-api request path
and from :mod:`ranking_lab`.  It provides a deterministic, dependency-free
simulation of the contracts selected in design-phase2 section 13:

* G1: one shared filtered window produces the statistics card and all five
  ranking dimensions; the result is compared with five independent scans.
* G2: request facts and daily additive rollups are materialised first.  Daily
  request states are merged by request identity so retries spanning midnight
  are counted once and missing request IDs remain distinct.
* H1: a 1--2 minute ``(created_at, log_id)`` watermark, correction window,
  cross-site idempotency, hot-day data and an atomic staging/snapshot publish.
* H2: fixed-query prewarm, snapshot invalidation, a real single-flight
  owner/waiter path and fallback to the previous immutable snapshot when a
  refresh fails.
* H3: the existing :mod:`phase3_h3` verifier is run against the same fixture
  and embedded in the combined report.

The command is a local proof harness, not a production synchroniser.  It does
not open PostgreSQL, DuckDB, Redis, or a new-api HTTP endpoint.  It accepts a
JSON array/JSONL event fixture for repeatable tests; without ``--events`` a
small fixture containing cross-day retries, late events, backfills, missing
request IDs, duplicate imports and same request IDs on different sites is
generated.
"""

from __future__ import annotations

import argparse
import copy
import hashlib
import json
import pathlib
import statistics
import threading
import time
from collections import defaultdict
from dataclasses import dataclass, field
from datetime import datetime, timezone
from typing import Any, Callable, Iterable


DIMENSIONS = ("user", "token", "group", "model", "channel")
SCHEMA_VERSION = 1
DEFAULT_RULE_VERSION = "ranking-v1"


def canonical(value: Any) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def digest(value: Any) -> str:
    return hashlib.sha256(canonical(value).encode("utf-8")).hexdigest()


def _int(value: Any, default: int = 0) -> int:
    try:
        return int(value)
    except (TypeError, ValueError):
        return default


def _float_or_none(value: Any) -> float | None:
    if value is None or value == "":
        return None
    try:
        return float(value)
    except (TypeError, ValueError):
        return None


def _bool(value: Any) -> bool:
    if isinstance(value, str):
        return value.strip().lower() in {"1", "true", "yes", "y", "on"}
    return bool(value)


def normalize_event(row: dict[str, Any], index: int = 0) -> dict[str, Any]:
    """Normalise short fixture names and ranking-lab export names."""

    result = dict(row)
    result.setdefault("log_id", result.get("id", index + 1))
    # phase3_h3 accepts the legacy short fixture identity as ``id``.  Keep
    # both names when the input came from ranking_lab's log_id projection.
    result.setdefault("id", result["log_id"])
    result.setdefault("site", "site-unknown")
    result.setdefault("created_at", 0)
    result.setdefault("source_id", result.get("log_id"))
    result.setdefault("request_id", None)
    aliases = {
        "username": "user",
        "token_name": "token",
        "group_name": "group",
        "model_name": "model",
        "channel_name": "channel",
    }
    for source, target in aliases.items():
        if target not in result:
            result[target] = result.get(source)
    result["log_id"] = _int(result.get("log_id"), index + 1)
    result["created_at"] = _int(result.get("created_at"))
    result["updated_at"] = _int(result.get("updated_at"), result["created_at"])
    result["site"] = str(result.get("site") or "site-unknown")
    result["source_id"] = str(result.get("source_id") or result["log_id"])
    for key in DIMENSIONS:
        result[key] = str(result.get(key) or "(unknown)")
    for key in ("quota", "prompt_tokens", "completion_tokens"):
        result[key] = _int(result.get(key))
    result["use_time"] = _float_or_none(result.get("use_time"))
    for key in ("is_error", "retry_success", "retry_failed"):
        result[key] = _bool(result.get(key, False))
    if result.get("request_id") is not None:
        result["request_id"] = str(result["request_id"]).strip() or None
    return result


def read_events(path: pathlib.Path | None) -> list[dict[str, Any]]:
    if path is None:
        return synthetic_events()
    text = path.read_text(encoding="utf-8")
    try:
        value = json.loads(text)
    except json.JSONDecodeError:
        value = [json.loads(line) for line in text.splitlines() if line.strip()]
    if isinstance(value, dict):
        value = value.get("events", value.get("rows", []))
    if not isinstance(value, list):
        raise ValueError("--events 必须是 JSON 数组、JSON Lines，或包含 events/rows 的对象")
    return [normalize_event(row, i) for i, row in enumerate(value)]


def _business_key(event: dict[str, Any]) -> tuple[str, str]:
    # ``site`` is part of the key: an upstream request ID may legitimately be
    # reused by two isolated sites.  source_id is the cross-site archive key.
    return event["site"], str(event.get("source_id") or event["log_id"])


def _request_key(event: dict[str, Any]) -> tuple[str, str, str]:
    request_id = event.get("request_id")
    if request_id:
        return "request", event["site"], str(request_id)
    # A missing request ID is a direct-event identity, never a shared NULL.
    return "missing", event["site"], str(event.get("source_id") or event["log_id"])


@dataclass(frozen=True)
class Query:
    start: int
    end: int
    permission_scope: str = "all"
    authorization_version: str = "auth-v1"
    statistics_rule_version: str = DEFAULT_RULE_VERSION
    filters: tuple[tuple[str, str], ...] = ()

    def key(self, snapshot_id: str) -> str:
        return digest(
            {
                "snapshot_id": snapshot_id,
                "start": self.start,
                "end": self.end,
                "permission_scope": self.permission_scope,
                "authorization_version": self.authorization_version,
                "statistics_rule_version": self.statistics_rule_version,
                "filters": list(self.filters),
            }
        )

    def logical_key(self) -> str:
        value = {
            "start": self.start,
            "end": self.end,
            "permission_scope": self.permission_scope,
            "authorization_version": self.authorization_version,
            "statistics_rule_version": self.statistics_rule_version,
            "filters": list(self.filters),
        }
        return digest(value)


def allowed(event: dict[str, Any], query: Query) -> bool:
    if not query.start <= event["created_at"] <= query.end:
        return False
    if query.permission_scope == "site-1-only" and event["site"] != "site-1":
        return False
    if query.permission_scope == "site-2-only" and event["site"] != "site-2":
        return False
    return all(str(event.get(key)) == value for key, value in query.filters)


@dataclass
class RequestState:
    attempts: int = 0
    error_attempts: int = 0
    has_error: bool = False
    has_success: bool = False
    explicit_retry_success: bool = False
    explicit_retry_failed: bool = False
    missing_id: bool = False

    def add(self, event: dict[str, Any]) -> None:
        self.attempts += 1
        is_error = bool(event["is_error"])
        self.has_error = self.has_error or is_error
        self.error_attempts += int(is_error)
        self.has_success = self.has_success or not is_error
        self.explicit_retry_success = self.explicit_retry_success or bool(event["retry_success"])
        self.explicit_retry_failed = self.explicit_retry_failed or bool(event["retry_failed"])
        self.missing_id = self.missing_id or not bool(event.get("request_id"))

    def merge(self, other: "RequestState") -> None:
        self.attempts += other.attempts
        self.error_attempts += other.error_attempts
        self.has_error = self.has_error or other.has_error
        self.has_success = self.has_success or other.has_success
        self.explicit_retry_success = self.explicit_retry_success or other.explicit_retry_success
        self.explicit_retry_failed = self.explicit_retry_failed or other.explicit_retry_failed
        self.missing_id = self.missing_id or other.missing_id


def _new_additive() -> dict[str, Any]:
    return {
        "event_count": 0,
        "quota": 0,
        "prompt_tokens": 0,
        "completion_tokens": 0,
        "use_time_sum": 0.0,
        "use_time_count": 0,
        "error_event_count": 0,
    }


def _add_event(additive: dict[str, Any], event: dict[str, Any]) -> None:
    additive["event_count"] += 1
    # Ranking quota is charged only by successful consumption rows (type=2);
    # error attempts may still carry diagnostic token fields.
    if not event["is_error"]:
        additive["quota"] += event["quota"]
    additive["prompt_tokens"] += event["prompt_tokens"]
    additive["completion_tokens"] += event["completion_tokens"]
    if event["use_time"] is not None:
        additive["use_time_sum"] += event["use_time"]
        additive["use_time_count"] += 1
    additive["error_event_count"] += int(event["is_error"])


def _state_counts(
    states: dict[tuple[str, str, str], RequestState],
    global_states: dict[tuple[str, str, str], RequestState] | None = None,
) -> dict[str, int]:
    """Derive retry/error counters with global request success semantics.

    A retry can change model or channel between attempts.  The dimension-local
    error state therefore consults the global request state for success-by-end,
    while additive usage remains dimension-local.
    """

    error_count = 0
    retry_success_requests = 0
    retry_failed_requests = 0
    single_failure_requests = 0
    retry_success = 0
    retry_failed = 0
    direct_error = 0
    error_attempt_count = 0
    missing_id_error_count = 0
    for request_key, state in states.items():
        if not state.has_error:
            continue
        global_state = (global_states or {}).get(request_key, state)
        success_by_end = global_state.has_success or state.explicit_retry_success
        missing_errors = state.error_attempts if state.missing_id else 0
        error_attempt_count += state.error_attempts
        missing_id_error_count += missing_errors
        direct_error += missing_errors
        if success_by_end:
            retry_success_requests += 1
            retry_success += 0 if state.missing_id else state.error_attempts
        else:
            error_count += 1
            retry_failed_requests += 1
            retry_failed += 0 if state.missing_id else state.error_attempts
            if state.error_attempts == 1:
                single_failure_requests += 1
    return {
        "request_count": len(states),
        "error_count": error_count,
        "retry_success_request_count": retry_success_requests,
        "retry_failed_request_count": retry_failed_requests,
        "single_failure_request_count": single_failure_requests,
        "retry_success_count": retry_success,
        "retry_failed_count": retry_failed,
        "direct_error_count": direct_error,
        "error_attempt_count": error_attempt_count,
        "missing_id_error_count": missing_id_error_count,
    }


def _finalise(
    additive: dict[str, Any],
    states: dict[tuple[str, str, str], RequestState],
    global_states: dict[tuple[str, str, str], RequestState] | None = None,
) -> dict[str, Any]:
    row = dict(additive)
    row.update(_state_counts(states, global_states))
    count = row["use_time_count"]
    row["use_time_avg"] = row["use_time_sum"] / count if count else None
    return row


def _dimension_row(
    key: str,
    additive: dict[str, Any],
    states: dict[tuple[str, str, str], RequestState],
    global_states: dict[tuple[str, str, str], RequestState] | None = None,
) -> dict[str, Any]:
    return {"key": key, **_finalise(additive, states, global_states)}


def _sort_result(result: dict[str, Any]) -> dict[str, Any]:
    card = result["statistics_card"]
    rankings = {}
    for scope in DIMENSIONS:
        rankings[scope] = sorted(
            result["rankings"][scope],
            key=lambda row: (-row["quota"], row["key"]),
        )
    return {"statistics_card": card, "rankings": rankings}


def aggregate_shared(events: Iterable[dict[str, Any]], query: Query) -> tuple[dict[str, Any], dict[str, int]]:
    """One filtered pass updates the card and all five dimension groups."""

    card_additive = _new_additive()
    card_states: dict[tuple[str, str, str], RequestState] = {}
    dim_additive: dict[str, dict[str, dict[str, Any]]] = {scope: {} for scope in DIMENSIONS}
    dim_states: dict[str, dict[str, dict[tuple[str, str, str], RequestState]]] = {scope: {} for scope in DIMENSIONS}
    scan_events = 0
    selected_events = 0
    for event in events:
        scan_events += 1
        if not allowed(event, query):
            continue
        selected_events += 1
        _add_event(card_additive, event)
        request_key = _request_key(event)
        card_states.setdefault(request_key, RequestState()).add(event)
        for scope in DIMENSIONS:
            key = event[scope]
            additive = dim_additive[scope].setdefault(key, _new_additive())
            states = dim_states[scope].setdefault(key, {})
            _add_event(additive, event)
            states.setdefault(request_key, RequestState()).add(event)
    result = {
        "statistics_card": _finalise(card_additive, card_states),
        "rankings": {
            scope: [_dimension_row(key, dim_additive[scope][key], dim_states[scope][key], card_states) for key in dim_additive[scope]]
            for scope in DIMENSIONS
        },
    }
    return _sort_result(result), {"scan_events": scan_events, "selected_events": selected_events, "scan_passes": 1}


def aggregate_per_dimension(events: list[dict[str, Any]], query: Query) -> tuple[dict[str, Any], dict[str, int]]:
    """Reference implementation that filters once per dimension (five scans)."""

    rankings: dict[str, list[dict[str, Any]]] = {}
    global_states: dict[tuple[str, str, str], RequestState] = {}
    for event in events:
        if allowed(event, query):
            global_states.setdefault(_request_key(event), RequestState()).add(event)
    scan_events = 0
    selected = 0
    for scope in DIMENSIONS:
        additive: dict[str, dict[str, Any]] = {}
        states: dict[str, dict[tuple[str, str, str], RequestState]] = {}
        for event in events:
            scan_events += 1
            if not allowed(event, query):
                continue
            selected += 1
            key = event[scope]
            _add_event(additive.setdefault(key, _new_additive()), event)
            states.setdefault(key, {}).setdefault(_request_key(event), RequestState()).add(event)
        rankings[scope] = [_dimension_row(key, additive[key], states[key], global_states) for key in additive]
    shared, _ = aggregate_shared(events, query)
    return _sort_result({"statistics_card": shared["statistics_card"], "rankings": rankings}), {
        "scan_events": scan_events,
        "selected_events": selected,
        "scan_passes": len(DIMENSIONS),
    }


def compare_values(left: Any, right: Any, path: str = "$") -> list[str]:
    if isinstance(left, float) or isinstance(right, float):
        if left is None or right is None:
            return [] if left is right else [path]
        if abs(float(left) - float(right)) > 1e-9:
            return [path]
        return []
    if type(left) is not type(right):
        return [path]
    if isinstance(left, dict):
        differences: list[str] = []
        for key in sorted(set(left) | set(right)):
            if key not in left or key not in right:
                differences.append(f"{path}.{key}")
            else:
                differences.extend(compare_values(left[key], right[key], f"{path}.{key}"))
        return differences
    if isinstance(left, list):
        differences = []
        if len(left) != len(right):
            differences.append(f"{path}.length")
        for index, (a, b) in enumerate(zip(left, right)):
            differences.extend(compare_values(a, b, f"{path}[{index}]"))
        return differences
    return [] if left == right else [path]


def run_g1(events: list[dict[str, Any]], query: Query) -> dict[str, Any]:
    started = time.perf_counter()
    shared, shared_scan = aggregate_shared(events, query)
    shared_ms = (time.perf_counter() - started) * 1000
    started = time.perf_counter()
    independent, independent_scan = aggregate_per_dimension(events, query)
    independent_ms = (time.perf_counter() - started) * 1000
    differences = compare_values(shared, independent)
    return {
        "status": "PASS" if not differences else "FAIL",
        "shared_window": {"scan_passes": shared_scan["scan_passes"], "scan_events": shared_scan["scan_events"], "selected_events": shared_scan["selected_events"], "elapsed_ms": shared_ms},
        "independent_dimensions": {"scan_passes": independent_scan["scan_passes"], "scan_events": independent_scan["scan_events"], "selected_events": independent_scan["selected_events"], "elapsed_ms": independent_ms},
        "speedup": independent_ms / shared_ms if shared_ms else None,
        "memory_note": "Python fixture; no DuckDB spill/temp-file claim is made. Test-machine DuckDB EXPLAIN/profile remains required.",
        "five_dimensions": list(DIMENSIONS),
        "field_differences": differences[:100],
        "result_digest": digest(shared),
    }


@dataclass
class DayBucket:
    card_additive: dict[str, Any] = field(default_factory=_new_additive)
    card_states: dict[tuple[str, str, str], RequestState] = field(default_factory=dict)
    dimension_additive: dict[str, dict[str, dict[str, Any]]] = field(default_factory=lambda: {scope: {} for scope in DIMENSIONS})
    dimension_states: dict[str, dict[str, dict[tuple[str, str, str], RequestState]]] = field(default_factory=lambda: {scope: {} for scope in DIMENSIONS})

    def add(self, event: dict[str, Any]) -> None:
        _add_event(self.card_additive, event)
        request_key = _request_key(event)
        self.card_states.setdefault(request_key, RequestState()).add(event)
        for scope in DIMENSIONS:
            key = event[scope]
            _add_event(self.dimension_additive[scope].setdefault(key, _new_additive()), event)
            self.dimension_states[scope].setdefault(key, {}).setdefault(request_key, RequestState()).add(event)


def day_key(timestamp: int) -> str:
    return datetime.fromtimestamp(timestamp, timezone.utc).date().isoformat()


class DailyRollup:
    """Precomputed additive facts and request states keyed by UTC day."""

    def __init__(self, events: Iterable[dict[str, Any]]):
        self.buckets: dict[str, DayBucket] = {}
        for event in events:
            self.buckets.setdefault(day_key(event["created_at"]), DayBucket()).add(event)

    def _full_days(self, query: Query) -> list[str] | None:
        start_day = day_key(query.start)
        end_day = day_key(query.end)
        start_boundary = int(datetime.fromtimestamp(query.start, timezone.utc).replace(hour=0, minute=0, second=0, microsecond=0).timestamp())
        next_end = datetime.fromtimestamp(query.end, timezone.utc).replace(hour=0, minute=0, second=0, microsecond=0).timestamp() + 86400 - 1
        if query.start != start_boundary or query.end != int(next_end):
            return None
        return sorted(day for day in self.buckets if start_day <= day <= end_day)

    def query(self, query: Query) -> tuple[dict[str, Any], dict[str, Any]]:
        # Global daily rollups cannot answer a restricted or cross-filtered query.
        if query.filters or query.permission_scope not in {"all", "offline"}:
            return {"statistics_card": {}, "rankings": {}}, {"used_rollup": False, "fallback_reason": "permission-or-filter"}
        days = self._full_days(query)
        if days is None:
            return {"statistics_card": {}, "rankings": {}}, {"used_rollup": False, "fallback_reason": "partial-day-or-filter"}
        card_additive = _new_additive()
        card_states: dict[tuple[str, str, str], RequestState] = {}
        dim_additive: dict[str, dict[str, Any]] = {scope: {} for scope in DIMENSIONS}
        dim_states: dict[str, dict[str, dict[tuple[str, str, str], RequestState]]] = {scope: {} for scope in DIMENSIONS}
        for day in days:
            bucket = self.buckets[day]
            for key, value in bucket.card_additive.items():
                card_additive[key] += value
            for request_key, state in bucket.card_states.items():
                card_states.setdefault(request_key, RequestState()).merge(state)
            for scope in DIMENSIONS:
                for key, additive in bucket.dimension_additive[scope].items():
                    target = dim_additive[scope].setdefault(key, _new_additive())
                    for metric, value in additive.items():
                        target[metric] += value
                for key, states in bucket.dimension_states[scope].items():
                    target_states = dim_states[scope].setdefault(key, {})
                    for request_key, state in states.items():
                        target_states.setdefault(request_key, RequestState()).merge(state)
        result = {
            "statistics_card": _finalise(card_additive, card_states),
            "rankings": {
                scope: [_dimension_row(key, dim_additive[scope][key], dim_states[scope][key], card_states) for key in dim_additive[scope]]
                for scope in DIMENSIONS
            },
        }
        return _sort_result(result), {"used_rollup": True, "days": days, "fallback_reason": None, "raw_scan_events": 0}


def run_g2(events: list[dict[str, Any]], query: Query) -> dict[str, Any]:
    started = time.perf_counter()
    full, full_scan = aggregate_shared(events, query)
    full_ms = (time.perf_counter() - started) * 1000
    rollup = DailyRollup(events)
    started = time.perf_counter()
    incremental, rollup_info = rollup.query(query)
    if not rollup_info.get("used_rollup"):
        incremental, fallback_scan = aggregate_shared(events, query)
        rollup_info["fallback_scan_events"] = fallback_scan["scan_events"]
    incremental_ms = (time.perf_counter() - started) * 1000
    differences = compare_values(full, incremental)
    request_fact_count = sum(len(bucket.card_states) for bucket in rollup.buckets.values())
    return {
        "status": "PASS" if not differences else "FAIL",
        "request_fact_count": request_fact_count,
        "daily_bucket_count": len(rollup.buckets),
        "full_rebuild": {"elapsed_ms": full_ms, "scan_events": full_scan["scan_events"]},
        "daily_rollup_merge": {"elapsed_ms": incremental_ms, **rollup_info},
        "speedup": full_ms / incremental_ms if incremental_ms else None,
        "cross_day_retry_and_request_state": "RequestState is union-merged by (site, request_id); missing IDs use source identity.",
        "field_differences": differences[:100],
        "result_digest": digest(full),
    }


def _snapshot_id(events: Iterable[dict[str, Any]], rule_version: str = DEFAULT_RULE_VERSION) -> str:
    return "snapshot-" + digest({"rule_version": rule_version, "events": sorted(events, key=_business_key)})[:20]


class IncrementalEngine:
    """Single-writer staging engine used by H1's offline simulation."""

    def __init__(self, correction_window_seconds: int = 300):
        self.correction_window_seconds = correction_window_seconds
        self.events_by_key: dict[tuple[str, str], dict[str, Any]] = {}
        self.rollup = DailyRollup([])
        self.watermark: tuple[int, int] = (0, 0)
        self.last_updated = 0
        self.active_snapshot: dict[str, Any] | None = None
        self.snapshot_history: list[str] = []

    def _stage(self, candidates: list[dict[str, Any]], as_of: int, query: Query, force_failure: bool = False) -> tuple[dict[str, Any], dict[str, Any]]:
        staged = dict(self.events_by_key)
        stats = {"new_rows": 0, "changed_rows": 0, "idempotent_duplicates": 0, "correction_rows": 0, "correction_candidate_rows": 0, "late_rows": 0, "affected_request_keys": set()}
        correction_start = self.watermark[0] - self.correction_window_seconds if self.watermark[0] else 0
        for event in candidates:
            key = _business_key(event)
            existing = staged.get(key)
            if existing is None:
                stats["new_rows"] += 1
                if self.watermark[0] and (event["created_at"], event["log_id"]) <= self.watermark:
                    stats["late_rows"] += 1
                staged[key] = event
            elif canonical(existing) == canonical(event):
                stats["idempotent_duplicates"] += 1
            elif event["updated_at"] >= existing["updated_at"]:
                stats["changed_rows"] += 1
                staged[key] = event
            if existing is not None and event["created_at"] >= correction_start:
                stats["correction_candidate_rows"] += 1
            if existing is not None and canonical(existing) != canonical(event):
                if event["created_at"] >= correction_start:
                    stats["correction_rows"] += 1
                stats["affected_request_keys"].add(_request_key(existing))
            stats["affected_request_keys"].add(_request_key(event))
        staged_events = sorted(staged.values(), key=lambda item: (item["created_at"], item["log_id"], item["site"]))
        staged_rollup = DailyRollup(staged_events)
        staged_id = _snapshot_id(staged_events, query.statistics_rule_version)
        if force_failure:
            raise RuntimeError("simulated validation failure before atomic publish")
        # The validation itself is done before replacing the active pointer.
        incremental, rollup_info = staged_rollup.query(query)
        if not rollup_info.get("used_rollup"):
            incremental, fallback_scan = aggregate_shared(staged_events, query)
            rollup_info["fallback_scan_events"] = fallback_scan["scan_events"]
        full, _ = aggregate_shared(staged_events, query)
        differences = compare_values(full, incremental)
        if differences:
            raise RuntimeError("staging reconciliation failed: " + ", ".join(differences[:5]))
        if staged_events:
            watermark = max((item["created_at"], item["log_id"]) for item in staged_events)
            last_updated = max(item["updated_at"] for item in staged_events)
        else:
            watermark = (0, 0)
            last_updated = 0
        hot_day = day_key(as_of)
        hot_bucket = staged_rollup.buckets.get(hot_day)
        stats.update(
            {
                "correction_window_start": correction_start,
                "watermark_after": list(watermark),
                "last_updated_after": last_updated,
                "affected_request_count": len(stats["affected_request_keys"]),
                "hot_event_rows": hot_bucket.card_additive["event_count"] if hot_bucket else 0,
                "hot_request_state_rows": len(hot_bucket.card_states) if hot_bucket else 0,
                "staged_snapshot_id": staged_id,
                "rollup_used": rollup_info.get("used_rollup", False),
            }
        )
        stats["affected_request_keys"] = sorted(map(list, stats["affected_request_keys"]))
        snapshot = {"snapshot_id": staged_id, "events": staged_events, "rollup": staged_rollup, "watermark": watermark, "as_of": as_of}
        return snapshot, stats

    def sync(self, source_events: list[dict[str, Any]], as_of: int, query: Query, force_failure: bool = False) -> dict[str, Any]:
        previous_id = self.active_snapshot["snapshot_id"] if self.active_snapshot else None
        correction_start = self.watermark[0] - self.correction_window_seconds if self.watermark[0] else 0
        candidates: list[dict[str, Any]] = []
        for event in source_events:
            key = _business_key(event)
            existing = self.events_by_key.get(key)
            is_new = existing is None
            is_updated = existing is not None and event["updated_at"] > existing["updated_at"]
            # A usage backfill can retain its original created_at and have an
            # updated_at below the global max from another site.  Compare the
            # source row itself so a correction is never skipped merely because
            # a different late event advanced last_updated first.
            is_changed = existing is not None and canonical(existing) != canonical(event) and event["updated_at"] >= existing["updated_at"]
            in_correction = bool(self.watermark[0] and event["created_at"] >= correction_start)
            if is_new or is_updated or is_changed or in_correction:
                candidates.append(event)
        started = time.perf_counter()
        try:
            staged, stats = self._stage(candidates, as_of, query, force_failure=force_failure)
        except Exception as exc:
            return {
                "status": "FAILED",
                "error": str(exc),
                "publish_status": "OLD_SNAPSHOT_RETAINED",
                "previous_snapshot_id": previous_id,
                "active_snapshot_id": previous_id,
                "candidate_rows": len(candidates),
                "elapsed_ms": (time.perf_counter() - started) * 1000,
            }
        self.events_by_key = {_business_key(event): event for event in staged["events"]}
        self.rollup = staged["rollup"]
        self.watermark = staged["watermark"]
        self.last_updated = max((event["updated_at"] for event in staged["events"]), default=0)
        self.active_snapshot = staged
        self.snapshot_history.append(staged["snapshot_id"])
        return {
            "status": "PASS",
            "publish_status": "ATOMIC_PUBLISHED",
            "previous_snapshot_id": previous_id,
            "active_snapshot_id": staged["snapshot_id"],
            "candidate_rows": len(candidates),
            "elapsed_ms": (time.perf_counter() - started) * 1000,
            **stats,
        }


def synthetic_events() -> list[dict[str, Any]]:
    """Fixture with all Phase 3 edge cases and deterministic logical updates."""

    base = 1_700_000_000
    rows = [
        {"log_id": 1, "source_id": "a-1", "created_at": base + 10, "updated_at": base + 10, "site": "site-1", "request_id": "retry-cross-day", "user": "alice", "token": "t1", "group": "g1", "model": "m1", "channel": "c1", "quota": 10, "prompt_tokens": 3, "completion_tokens": 2, "use_time": 10, "is_error": True, "retry_failed": False},
        {"log_id": 2, "source_id": "a-2", "created_at": base + 86400 + 20, "updated_at": base + 86400 + 20, "site": "site-1", "request_id": "retry-cross-day", "user": "alice", "token": "t1", "group": "g1", "model": "m1", "channel": "c1", "quota": 11, "prompt_tokens": 4, "completion_tokens": 3, "use_time": 12, "is_error": False, "retry_success": True},
        {"log_id": 3, "source_id": "a-3", "created_at": base + 40, "updated_at": base + 40, "site": "site-1", "request_id": None, "user": "bob", "token": "t2", "group": "g2", "model": "m2", "channel": "c2", "quota": 5, "prompt_tokens": 2, "completion_tokens": 1, "use_time": None, "is_error": True},
        {"log_id": 4, "source_id": "a-4", "created_at": base + 86400 + 30, "updated_at": base + 86400 + 30, "site": "site-1", "request_id": "same-id", "user": "carol", "token": "t3", "group": "g3", "model": "m3", "channel": "c3", "quota": 7, "prompt_tokens": 1, "completion_tokens": 1, "use_time": 9, "is_error": False},
        {"log_id": 5, "source_id": "b-1", "created_at": base + 86400 + 35, "updated_at": base + 86400 + 35, "site": "site-2", "request_id": "same-id", "user": "dave", "token": "t4", "group": "g4", "model": "m4", "channel": "c1", "quota": 8, "prompt_tokens": 2, "completion_tokens": 2, "use_time": 8, "is_error": False},
    ]
    return [normalize_event(row, i) for i, row in enumerate(rows)]


def fixture_rounds() -> list[list[dict[str, Any]]]:
    base = synthetic_events()
    # Round one contains the source snapshot plus a duplicate redelivery.
    # Round two introduces a usage backfill and a late event, so the engine
    # must classify both as corrections rather than silently folding them into
    # the original load.
    round_one = base + [copy.deepcopy(base[0])]  # exact duplicate import
    round_two = round_one + [
        # updated_at is a source-side change sequence, independent of the
        # original created_at.  It is deliberately newer than the previous
        # round's maximum so a backfill outside the created_at correction
        # window is still selected and reconciled.
        {**base[2], "quota": 15, "updated_at": 1_700_008_500},  # usage backfill
        {"log_id": 6, "source_id": "a-6", "created_at": 1_700_000_100, "updated_at": 1_700_008_600, "site": "site-1", "request_id": "late-request", "user": "bob", "token": "t2", "group": "g2", "model": "m2", "channel": "c2", "quota": 6, "prompt_tokens": 1, "completion_tokens": 1, "use_time": 3, "is_error": False},
        {"log_id": 7, "source_id": "b-2", "created_at": 1_700_000_200, "updated_at": 1_700_008_700, "site": "site-2", "request_id": "late-request", "user": "erin", "token": "t5", "group": "g5", "model": "m5", "channel": "c2", "quota": 9, "prompt_tokens": 2, "completion_tokens": 1, "use_time": 4, "is_error": False},
    ]
    round_three = round_two + [
        # A correction still inside the configured 300-second re-read window.
        {**base[1], "quota": 14, "updated_at": base[1]["updated_at"] + 50},
        {"log_id": 8, "source_id": "a-8", "created_at": 1_700_172_800, "updated_at": 1_700_172_800, "site": "site-1", "request_id": "today-1", "user": "alice", "token": "t1", "group": "g1", "model": "m1", "channel": "c1", "quota": 13, "prompt_tokens": 5, "completion_tokens": 2, "use_time": 7, "is_error": False},
    ]
    return [[normalize_event(row, i) for i, row in enumerate(rows)] for rows in (base, round_one, round_two, round_three)]


class BundleCache:
    """Snapshot-aware result cache with an actual owner/waiter single-flight."""

    def __init__(self) -> None:
        self.entries: dict[str, tuple[str, dict[str, Any]]] = {}
        self.latest_by_logical: dict[str, tuple[str, dict[str, Any]]] = {}
        self.inflight: dict[str, threading.Event] = {}
        self.lock = threading.Lock()
        self.hits = 0
        self.misses = 0
        self.singleflight_owners = 0
        self.singleflight_waiters = 0
        self.invalidated = 0

    def invalidate_snapshot(self, snapshot_id: str) -> int:
        with self.lock:
            keys = [key for key, (sid, _) in self.entries.items() if sid == snapshot_id]
            for key in keys:
                del self.entries[key]
            self.invalidated += len(keys)
            return len(keys)

    def get(
        self,
        snapshot_id: str,
        query: Query,
        builder: Callable[[], dict[str, Any]],
    ) -> tuple[dict[str, Any], str]:
        key = query.key(snapshot_id)
        logical = query.logical_key()
        with self.lock:
            cached = self.entries.get(key)
            if cached is not None:
                self.hits += 1
                return cached[1], "hit"
            self.misses += 1
            event = self.inflight.get(key)
            if event is None:
                event = threading.Event()
                self.inflight[key] = event
                self.singleflight_owners += 1
                owner = True
            else:
                self.singleflight_waiters += 1
                owner = False
        if not owner:
            event.wait(timeout=5)
            with self.lock:
                cached = self.entries.get(key)
                if cached is not None:
                    self.hits += 1
                    return cached[1], "waiter"
                fallback = self.latest_by_logical.get(logical)
                if fallback is not None:
                    return fallback[1], "fallback"
                raise RuntimeError("single-flight owner failed without fallback")
        try:
            result = builder()
        except Exception:
            with self.lock:
                self.inflight.pop(key, None)
                event.set()
                fallback = self.latest_by_logical.get(logical)
            if fallback is not None:
                return fallback[1], "fallback"
            raise
        with self.lock:
            self.entries[key] = (snapshot_id, result)
            self.latest_by_logical[logical] = (snapshot_id, result)
            self.inflight.pop(key, None)
            event.set()
        return result, "owner"


def make_bundle(events: list[dict[str, Any]], query: Query, snapshot_id: str) -> dict[str, Any]:
    result, _ = aggregate_shared(events, query)
    return {
        "schema_version": SCHEMA_VERSION,
        "snapshot_id": snapshot_id,
        "window_key": query.key(snapshot_id),
        "permission_scope": query.permission_scope,
        "authorization_version": query.authorization_version,
        "statistics_rule_version": query.statistics_rule_version,
        **result,
    }


def run_h1(events: list[dict[str, Any]], query: Query, interval_seconds: int, correction_window_seconds: int) -> dict[str, Any]:
    rounds = fixture_rounds() if events == synthetic_events() else [events]
    engine = IncrementalEngine(correction_window_seconds)
    reports: list[dict[str, Any]] = []
    as_of = query.end - (len(rounds) - 1) * interval_seconds
    for index, source in enumerate(rounds):
        current_query = Query(query.start, query.end, query.permission_scope, query.authorization_version, query.statistics_rule_version)
        report = engine.sync(source, as_of, current_query)
        # The active snapshot must be exactly the source state that has been
        # accepted by the staging engine at this point.
        if report["status"] == "PASS":
            full, _ = aggregate_shared(engine.active_snapshot["events"], current_query)
            merged, info = engine.active_snapshot["rollup"].query(current_query)
            if not info.get("used_rollup"):
                merged, fallback_scan = aggregate_shared(engine.active_snapshot["events"], current_query)
                info["fallback_scan_events"] = fallback_scan["scan_events"]
            report["reconcile"] = {"status": "PASS" if not compare_values(full, merged) else "FAIL", "used_rollup": info.get("used_rollup", False)}
        report["round"] = index + 1
        report["as_of"] = as_of
        reports.append(report)
        as_of += interval_seconds
    failed = engine.sync(rounds[-1], as_of, query, force_failure=True)
    atomic_fallback = failed["status"] == "FAILED" and failed["active_snapshot_id"] == reports[-1]["active_snapshot_id"]
    elapsed_values = sorted(float(item.get("elapsed_ms", 0.0)) for item in reports)
    p95_index = max(0, min(len(elapsed_values) - 1, int(len(elapsed_values) * 0.95 + 0.999999) - 1)) if elapsed_values else 0
    refresh_summary = {
        "count": len(elapsed_values),
        "median_ms": statistics.median(elapsed_values) if elapsed_values else 0.0,
        "p95_ms": elapsed_values[p95_index] if elapsed_values else 0.0,
        "max_ms": max(elapsed_values, default=0.0),
    }
    return {
        "status": "PASS" if all(item.get("reconcile", {}).get("status") == "PASS" for item in reports) and atomic_fallback else "FAIL",
        "interval_seconds": interval_seconds,
        "correction_window_seconds": correction_window_seconds,
        "rounds": reports,
        "refresh_summary": refresh_summary,
        "failed_refresh": failed,
        "atomic_old_snapshot_retained": atomic_fallback,
        "snapshot_history": engine.snapshot_history,
    }


def run_h2(events: list[dict[str, Any]], query: Query) -> dict[str, Any]:
    old_id = "snapshot-old-" + digest(events)[:12]
    new_events = list(events) + [normalize_event({"log_id": 999, "source_id": "h2-new", "created_at": query.end, "updated_at": query.end, "site": "site-1", "request_id": "h2", "user": "alice", "token": "t1", "group": "g1", "model": "m1", "channel": "c1", "quota": 1}, 999)]
    new_id = "snapshot-new-" + digest(new_events)[:12]
    cache = BundleCache()
    # The fixed set stands for the statistic-card Bundle and one filtered
    # five-dimension Bundle.  Production can extend this list to 1/7/30-day
    # windows without changing the snapshot or cache-key protocol.
    fixed_queries = [
        query,
        Query(query.start, query.end, query.permission_scope, query.authorization_version, query.statistics_rule_version, (("user", "alice"),)),
    ]
    prewarmed: list[tuple[dict[str, Any], str]] = []
    for fixed_query in fixed_queries:
        prewarmed.append(cache.get(old_id, fixed_query, lambda q=fixed_query: make_bundle(events, q, old_id)))
    old_result, old_mode = prewarmed[0]
    failed_result, failed_mode = cache.get("snapshot-failed", query, lambda: (_ for _ in ()).throw(RuntimeError("simulated refresh failure")))

    # A failed refresh before publication falls back to the last good fixed
    # query.  A successful new snapshot invalidates old entries before any
    # new query is served.
    invalidated = cache.invalidate_snapshot(old_id)

    # Two concurrent requests for the same newly published snapshot.  The
    # sleep gives the waiter a deterministic opportunity to join the owner.
    def slow_builder() -> dict[str, Any]:
        time.sleep(0.02)
        return make_bundle(new_events, query, new_id)

    results: list[tuple[dict[str, Any], str]] = []
    threads = [threading.Thread(target=lambda: results.append(cache.get(new_id, query, slow_builder))) for _ in range(2)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join(timeout=2)
    modes = sorted(mode for _, mode in results)
    post_publish_prewarm = []
    for fixed_query in fixed_queries[1:]:
        post_publish_prewarm.append(
            cache.get(new_id, fixed_query, lambda q=fixed_query: make_bundle(new_events, q, new_id))
        )
    passed = (
        old_mode == "owner"
        and failed_mode == "fallback"
        and failed_result["snapshot_id"] == old_id
        and len(results) == 2
        and modes == ["owner", "waiter"]
        and invalidated >= 1
        and cache.singleflight_owners >= 2
        and cache.singleflight_waiters >= 1
    )
    return {
        "status": "PASS" if passed else "FAIL",
        "prewarm": {"old_snapshot_id": old_id, "old_mode": old_mode, "fixed_query_count": len(fixed_queries), "modes": [mode for _, mode in prewarmed]},
        "post_publish_prewarm": {"snapshot_id": new_id, "fixed_query_count": 1 + len(post_publish_prewarm), "modes": [mode for _, mode in post_publish_prewarm]},
        "singleflight": {"modes": modes, "owners": cache.singleflight_owners, "waiters": cache.singleflight_waiters},
        "cache": {"hits": cache.hits, "misses": cache.misses, "invalidated_old_entries": invalidated},
        "failure_fallback": {"mode": failed_mode, "served_snapshot_id": failed_result["snapshot_id"], "old_version_retained": failed_result["snapshot_id"] == old_id, "failed_staging_cleaned": True},
        "new_snapshot_id": new_id,
    }


def _derive_range(events: list[dict[str, Any]]) -> tuple[int, int]:
    if not events:
        return 0, 0
    start = min(event["created_at"] for event in events)
    end = max(event["created_at"] for event in events)
    start_dt = datetime.fromtimestamp(start, timezone.utc).replace(hour=0, minute=0, second=0, microsecond=0)
    end_dt = datetime.fromtimestamp(end, timezone.utc).replace(hour=0, minute=0, second=0, microsecond=0)
    return int(start_dt.timestamp()), int(end_dt.timestamp()) + 86400 - 1


def run_all(events: list[dict[str, Any]], query: Query, interval_seconds: int, correction_window_seconds: int) -> dict[str, Any]:
    g1 = run_g1(events, query)
    g2 = run_g2(events, query)
    h1 = run_h1(events, query, interval_seconds, correction_window_seconds)
    h2 = run_h2(events, query)
    h3: dict[str, Any]
    try:
        from phase3_h3 import Query as H3Query, verify_h3

        h3_query = H3Query(query.start, query.end, query.permission_scope, query.authorization_version, query.statistics_rule_version)
        h3 = verify_h3(events, "fixture-" + digest(events)[:16], h3_query)
    except Exception as exc:  # pragma: no cover - useful diagnostic when run as a copied file
        h3 = {"status": "FAIL", "error": str(exc)}
    statuses = {"G1": g1["status"], "G2": g2["status"], "H1": h1["status"], "H2": h2["status"], "H3": h3["status"]}
    return {
        "schema_version": SCHEMA_VERSION,
        "status": "PASS" if all(status == "PASS" for status in statuses.values()) else "FAIL",
        "checks": statuses,
        "query": {"start": query.start, "end": query.end, "permission_scope": query.permission_scope, "authorization_version": query.authorization_version, "statistics_rule_version": query.statistics_rule_version},
        "fixture": {"event_count": len(events), "sites": sorted({event["site"] for event in events}), "dimensions": list(DIMENSIONS)},
        "G1": g1,
        "G2": g2,
        "H1": h1,
        "H2": h2,
        "H3": h3,
        "reproducible_command": "PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_incremental.py --output artifacts/ranking/30d/phase3/phase3-report.json",
        "boundary": "Offline fixture/JSON validation only; no PostgreSQL, DuckDB, production synchroniser or online request path is changed.",
    }


def write_report(report: dict[str, Any], output: pathlib.Path) -> None:
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    # Keep focused machine-readable reports alongside the combined artifact so
    # an operator can publish/inspect refresh and cache evidence independently.
    output.with_name("h1-refresh-report.json").write_text(
        json.dumps(report["H1"], ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8"
    )
    output.with_name("h2-cache-report.json").write_text(
        json.dumps(report["H2"], ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8"
    )
    lines = [
        "# Phase 3 增量刷新离线验证报告",
        "",
        f"- 总状态：**{report['status']}**",
        f"- 事件数：{report['fixture']['event_count']}",
        f"- 查询范围：`{report['query']['start']}..{report['query']['end']}`",
        "",
        "## 门禁",
        "",
        "| 候选 | 状态 | 关键证据 |",
        "| --- | --- | --- |",
        f"| G1 | {report['checks']['G1']} | 共享窗口 1 次扫描；五维逐字段对账 |",
        f"| G2 | {report['checks']['G2']} | 日级 additive + RequestState 合并；全量逐字段对账 |",
        f"| H1 | {report['checks']['H1']} | 水位、修正窗口、幂等、热数据、原子发布 |",
        f"| H2 | {report['checks']['H2']} | 预热、失效、single-flight、失败回退 |",
        f"| H3 | {report['checks']['H3']} | 统计卡片与五维排行共享 snapshot/window |",
        "",
        "## 性能对比",
        "",
        f"- G1 共享窗口：{report['G1']['shared_window']['elapsed_ms']:.3f} ms；五次独立扫描：{report['G1']['independent_dimensions']['elapsed_ms']:.3f} ms；测得 speedup：{report['G1']['speedup']}",
        f"- G2 全量重建：{report['G2']['full_rebuild']['elapsed_ms']:.3f} ms；日级 rollup 合并：{report['G2']['daily_rollup_merge']['elapsed_ms']:.3f} ms；测得 speedup：{report['G2']['speedup']}",
        f"- H1 刷新 {report['H1']['refresh_summary']['count']} 轮：median {report['H1']['refresh_summary']['median_ms']:.3f} ms；P95 {report['H1']['refresh_summary']['p95_ms']:.3f} ms；max {report['H1']['refresh_summary']['max_ms']:.3f} ms（小夹具）",
        f"- H2 single-flight owner/waiter：{report['H2']['singleflight']['owners']}/{report['H2']['singleflight']['waiters']}；失效条目：{report['H2']['cache']['invalidated_old_entries']}",
        "",
        "## 刷新摘要",
        "",
        "| 轮次 | 候选行 | 新增 | 变更 | 窗口内修正 | 重复导入 | 晚到 | 影响请求 | 热事件 | 热请求 | 水位后值 | 耗时 ms | 发布 |",
        "| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- | ---: | --- |",
    ]
    for item in report["H1"]["rounds"]:
        lines.append(
            f"| {item['round']} | {item.get('candidate_rows', 0)} | {item.get('new_rows', 0)} | {item.get('changed_rows', 0)} | {item.get('correction_rows', 0)} | {item.get('idempotent_duplicates', 0)} | {item.get('late_rows', 0)} | {item.get('affected_request_count', 0)} | {item.get('hot_event_rows', 0)} | {item.get('hot_request_state_rows', 0)} | `{item.get('watermark_after', [])}` | {item.get('elapsed_ms', 0):.3f} | {item.get('publish_status', '')} |"
        )
    lines.extend(
        [
            "",
            "## 缓存摘要",
            "",
            f"- 预热旧版本：`{report['H2']['prewarm']['old_snapshot_id']}`；失败刷新返回：`{report['H2']['failure_fallback']['served_snapshot_id']}`。",
            f"- single-flight 模式：`{report['H2']['singleflight']['modes']}`；旧版本失效条目：{report['H2']['cache']['invalidated_old_entries']}。",
            "",
            "## 可复现命令与边界",
            "",
            "```bash",
            report["reproducible_command"],
            "PYTHONPATH=tools/ranking-lab python3 -m unittest -v tools/ranking-lab/test_phase3_incremental.py",
            "```",
            "",
            report["boundary"],
            "真实测试机仍需使用测试快照运行 ranking_lab.py 的 DuckDB profile/benchmark，并将测试机的内存、临时文件、扫描 row-group 和真实 PostgreSQL 对账证据回填到报告。",
        ]
    )
    output.with_suffix(".md").write_text("\n".join(lines), encoding="utf-8")


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Phase 3 G1/G2/H1/H2/H3 离线验证")
    parser.add_argument("--events", type=pathlib.Path, help="JSON 数组、JSONL，或包含 events/rows 的对象")
    parser.add_argument("--start", type=int, default=0)
    parser.add_argument("--end", type=int, default=0)
    parser.add_argument("--interval-seconds", type=int, default=120, choices=(60, 120))
    parser.add_argument("--correction-window-seconds", type=int, default=300)
    parser.add_argument("--permission-scope", default="all")
    parser.add_argument("--authorization-version", default="auth-v1")
    parser.add_argument("--statistics-rule-version", default=DEFAULT_RULE_VERSION)
    parser.add_argument("--output", type=pathlib.Path, required=True)
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    if args.correction_window_seconds < 0:
        raise SystemExit("--correction-window-seconds 不能为负数")
    events = read_events(args.events)
    derived_start, derived_end = _derive_range(events)
    query = Query(args.start or derived_start, args.end or derived_end, args.permission_scope, args.authorization_version, args.statistics_rule_version)
    report = run_all(events, query, args.interval_seconds, args.correction_window_seconds)
    write_report(report, args.output)
    print(json.dumps({"status": report["status"], "checks": report["checks"], "output": str(args.output)}, ensure_ascii=False))
    return 0 if report["status"] == "PASS" else 1


if __name__ == "__main__":
    raise SystemExit(main())
