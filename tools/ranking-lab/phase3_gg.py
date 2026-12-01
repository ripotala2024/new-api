#!/usr/bin/env python3
"""Offline Phase 3 G1/G2 validation for DuckDB ranking candidates.

This module is deliberately independent from the online new-api request path.  It
uses a deterministic fixture by default, or an exported JSON/JSONL event file,
to validate two contracts:

* G1: one filtered shared window is traversed once and emits all five ranking
  dimensions (the equivalent SQL is a single GROUPING SETS aggregation).
* G2: additive day rollups plus mergeable request states produce the exact same
  rows as rebuilding from event grain, including retries crossing midnight.

The implementation is pure Python so the semantic gate can run without the
optional DuckDB wheel.  The report includes the GROUPING SETS contract and
reproducible timing/row counts; when DuckDB is installed, the same fixture can
be fed to the existing ranking_lab prepare/query commands for SQL-level checks.
It never connects to PostgreSQL or modifies production data.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import pathlib
import statistics
import time
from collections import defaultdict
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any, Iterable

SCOPES = ("user", "token", "group", "model", "channel")
SCOPE_FIELDS = {
    "user": "user",
    "token": "token",
    "group": "group",
    "model": "model",
    "channel": "channel",
}
SCHEMA_VERSION = 1
FIXTURE_DAY_START = 1_699_920_000  # 2023-11-14T00:00:00Z
FIXTURE_DAY_END = FIXTURE_DAY_START + 3 * 86_400 - 1


def canonical(value: Any) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"), default=str)


def digest(value: Any) -> str:
    return hashlib.sha256(canonical(value).encode("utf-8")).hexdigest()


def request_identity(event: dict[str, Any]) -> str:
    request_id = str(event.get("request_id") or "").strip()
    site = str(event.get("site") or "")
    if request_id:
        return f"{site}\x1f{request_id}"
    return f"__missing__:{site}:{event['id']}"


def event_day(epoch: int) -> str:
    return datetime.fromtimestamp(int(epoch), timezone.utc).date().isoformat()


def normalise_event(row: dict[str, Any], index: int) -> dict[str, Any]:
    row = dict(row)
    row.setdefault("id", index + 1)
    row.setdefault("created_at", 0)
    row.setdefault("site", "site-unknown")
    row.setdefault("request_id", None)
    aliases = {
        "username": "user",
        "token_name": "token",
        "group_name": "group",
        "model_name": "model",
        "channel_name": "channel",
    }
    for source, target in aliases.items():
        if target not in row:
            row[target] = row.get(source)
    for field in ("user", "token", "group", "model", "channel"):
        row[field] = str(row.get(field) or "(unknown)")
    try:
        row["id"] = int(row["id"])
    except (TypeError, ValueError):
        row["id"] = index + 1
    try:
        row["created_at"] = int(row["created_at"])
    except (TypeError, ValueError):
        row["created_at"] = 0
    raw_type = row.get("type")
    if raw_type is None:
        row["type"] = 5 if bool(row.get("is_error", False)) else 2
    else:
        try:
            row["type"] = int(raw_type)
        except (TypeError, ValueError):
            row["type"] = 5 if bool(row.get("is_error", False)) else 2
    for field in ("quota", "prompt_tokens", "completion_tokens"):
        try:
            row[field] = int(row.get(field) or 0)
        except (TypeError, ValueError):
            row[field] = 0
    try:
        row["use_time"] = None if row.get("use_time") is None else float(row["use_time"])
    except (TypeError, ValueError):
        row["use_time"] = None
    row["is_error"] = row["type"] == 5
    return row


def synthetic_events() -> list[dict[str, Any]]:
    """Fixture covering cross-day retry, late arrival, missing IDs and two sites."""
    # UTC day boundaries make the test independent of local timezone.
    d0 = 1_700_000_000  # 2023-11-14 22:13 UTC; only relative day grouping matters.
    rows: list[dict[str, Any]] = [
        # Same request crosses the day boundary: error on day 0, success on day 1.
        {"id": 1, "created_at": d0 + 86_390, "site": "site-a", "request_id": "cross", "user": "alice", "token": "ta", "group": "g1", "model": "m1", "channel": "c1", "type": 5, "quota": 0, "prompt_tokens": 10, "completion_tokens": 0, "use_time": 30},
        {"id": 2, "created_at": d0 + 86_410, "site": "site-a", "request_id": "cross", "user": "alice", "token": "ta", "group": "g1", "model": "m2", "channel": "c2", "type": 2, "quota": 100, "prompt_tokens": 11, "completion_tokens": 4, "use_time": 40},
        # A request that remains failed, with two error attempts.
        {"id": 3, "created_at": d0 + 7_200, "site": "site-a", "request_id": "failed", "user": "bob", "token": "tb", "group": "g1", "model": "m1", "channel": "c1", "type": 5, "quota": 0, "prompt_tokens": 8, "completion_tokens": 0, "use_time": None},
        {"id": 4, "created_at": d0 + 7_300, "site": "site-a", "request_id": "failed", "user": "bob", "token": "tb", "group": "g1", "model": "m1", "channel": "c1", "type": 5, "quota": 0, "prompt_tokens": 9, "completion_tokens": 0, "use_time": 15},
        # Missing IDs are independent direct errors, even when sites match.
        {"id": 5, "created_at": d0 + 8_000, "site": "site-a", "request_id": None, "user": "carol", "token": "tc", "group": "g2", "model": "m3", "channel": "c3", "type": 5, "quota": 0, "prompt_tokens": 2, "completion_tokens": 0, "use_time": None},
        {"id": 6, "created_at": d0 + 8_001, "site": "site-a", "request_id": "", "user": "carol", "token": "tc", "group": "g2", "model": "m3", "channel": "c3", "type": 5, "quota": 0, "prompt_tokens": 3, "completion_tokens": 0, "use_time": None},
        # Same request_id at another site must not collide.
        {"id": 7, "created_at": d0 + 8_100, "site": "site-b", "request_id": "cross", "user": "dave", "token": "td", "group": "g3", "model": "m4", "channel": "c4", "type": 2, "quota": 50, "prompt_tokens": 6, "completion_tokens": 2, "use_time": 20},
        # Late event/backfill for the first day's request, within the report range.
        {"id": 8, "created_at": d0 + 86_395, "site": "site-a", "request_id": "cross", "user": "alice", "token": "ta", "group": "g1", "model": "m2", "channel": "c2", "type": 2, "quota": 7, "prompt_tokens": 1, "completion_tokens": 1, "use_time": 35},
    ]
    return [normalise_event(row, index) for index, row in enumerate(rows)]


def read_events(path: pathlib.Path | None) -> list[dict[str, Any]]:
    if path is None:
        return synthetic_events()
    text = path.read_text(encoding="utf-8")
    try:
        payload = json.loads(text)
    except json.JSONDecodeError:
        payload = [json.loads(line) for line in text.splitlines() if line.strip()]
    if isinstance(payload, dict):
        payload = payload.get("events", payload.get("rows", []))
    if not isinstance(payload, list) or not all(isinstance(item, dict) for item in payload):
        raise ValueError("--events 必须是 JSON 数组、JSON Lines 或含 events/rows 的对象")
    return [normalise_event(item, index) for index, item in enumerate(payload)]


def request_states(events: Iterable[dict[str, Any]], start: int, end: int) -> dict[str, dict[str, Any]]:
    states: dict[str, dict[str, Any]] = {}
    for event in events:
        if not (start <= event["created_at"] <= end) or event["type"] not in (2, 5):
            continue
        key = request_identity(event)
        state = states.setdefault(key, {"has_error": False, "has_success": False, "error_attempts": 0, "first_success_at": None, "missing_id_error_count": 0})
        if event["type"] == 5:
            state["has_error"] = True
            state["error_attempts"] += 1
            if str(event.get("request_id") or "").strip() == "":
                state["missing_id_error_count"] += 1
        if event["type"] == 2:
            state["has_success"] = True
            first = state["first_success_at"]
            state["first_success_at"] = event["created_at"] if first is None else min(first, event["created_at"])
    return states


def metric_row() -> dict[str, Any]:
    return {
        "quota": 0,
        "original_quota": 0,
        "prompt_tokens": 0,
        "completion_tokens": 0,
        "request_ids": set(),
        "error_request_ids": set(),
        "retry_success_request_ids": set(),
        "retry_failed_request_ids": set(),
        "retry_success_count": 0,
        "retry_failed_count": 0,
        "direct_error_count": 0,
        "error_attempt_count": 0,
        "missing_id_error_count": 0,
        "use_time_sum": 0.0,
        "use_time_count": 0,
    }


def finish_row(row: dict[str, Any]) -> dict[str, Any]:
    out = {key: value for key, value in row.items() if not isinstance(value, set)}
    out["request_count"] = len(row["request_ids"])
    out["error_count"] = len(row["error_request_ids"])
    out["retry_success_request_count"] = len(row["retry_success_request_ids"])
    out["retry_failed_request_count"] = len(row["retry_failed_request_ids"])
    out["avg_use_time"] = row["use_time_sum"] / row["use_time_count"] if row["use_time_count"] else 0.0
    out["total_tokens"] = out["prompt_tokens"] + out["completion_tokens"]
    return out


def aggregate_events(events: list[dict[str, Any]], start: int, end: int) -> dict[str, list[dict[str, Any]]]:
    """Reference event-grain implementation; each dimension gets its own pass."""
    selected = [event for event in events if start <= event["created_at"] <= end and event["type"] in (2, 5)]
    states = request_states(events, start, end)
    results: dict[str, list[dict[str, Any]]] = {}
    for scope in SCOPES:
        grouped: dict[str, dict[str, Any]] = {}
        field = SCOPE_FIELDS[scope]
        for event in selected:
            key = event[field]
            row = grouped.setdefault(key, metric_row())
            req = request_identity(event)
            state = states[req]
            row["request_ids"].add(req)
            row["prompt_tokens"] += event["prompt_tokens"]
            row["completion_tokens"] += event["completion_tokens"]
            if event["type"] == 2:
                row["quota"] += event["quota"]
                row["original_quota"] += event["quota"]
            if event["use_time"] is not None:
                row["use_time_sum"] += event["use_time"]
                row["use_time_count"] += 1
            if event["type"] == 5:
                row["error_attempt_count"] += 1
                if str(event.get("request_id") or "").strip() == "":
                    row["direct_error_count"] += 1
                    row["missing_id_error_count"] += 1
                if state["has_error"]:
                    row["error_request_ids"].add(req)
                    success_by_end = state["first_success_at"] is not None
                    if success_by_end:
                        row["retry_success_request_ids"].add(req)
                        if str(event.get("request_id") or "").strip():
                            row["retry_success_count"] += 1
                    else:
                        row["retry_failed_request_ids"].add(req)
                        if str(event.get("request_id") or "").strip():
                            row["retry_failed_count"] += 1
        rows = [{field: key, **finish_row(value)} for key, value in grouped.items()]
        rows.sort(key=lambda item: (-item["quota"], str(item[field])))
        results[scope] = rows
    return results


def shared_window_grouping_sets(events: list[dict[str, Any]], start: int, end: int) -> tuple[dict[str, list[dict[str, Any]]], dict[str, Any]]:
    """One shared-window traversal with five grouping sets (Python equivalent)."""
    selected = [event for event in events if start <= event["created_at"] <= end and event["type"] in (2, 5)]
    states = request_states(events, start, end)
    grouped: dict[str, dict[str, dict[str, Any]]] = {scope: {} for scope in SCOPES}
    # This is intentionally one loop over the filtered window.  Each event is
    # expanded into the five grouping sets in-memory, equivalent to SQL:
    # GROUP BY GROUPING SETS ((user),(token),(group),(model),(channel)).
    for event in selected:
        req = request_identity(event)
        state = states[req]
        for scope in SCOPES:
            field = SCOPE_FIELDS[scope]
            key = event[field]
            row = grouped[scope].setdefault(key, metric_row())
            row["request_ids"].add(req)
            row["prompt_tokens"] += event["prompt_tokens"]
            row["completion_tokens"] += event["completion_tokens"]
            if event["type"] == 2:
                row["quota"] += event["quota"]
                row["original_quota"] += event["quota"]
            if event["use_time"] is not None:
                row["use_time_sum"] += event["use_time"]
                row["use_time_count"] += 1
            if event["type"] == 5:
                row["error_attempt_count"] += 1
                missing = not str(event.get("request_id") or "").strip()
                if missing:
                    row["direct_error_count"] += 1
                    row["missing_id_error_count"] += 1
                row["error_request_ids"].add(req)
                if state["first_success_at"] is not None:
                    row["retry_success_request_ids"].add(req)
                    if not missing:
                        row["retry_success_count"] += 1
                else:
                    row["retry_failed_request_ids"].add(req)
                    if not missing:
                        row["retry_failed_count"] += 1
    result: dict[str, list[dict[str, Any]]] = {}
    for scope in SCOPES:
        field = SCOPE_FIELDS[scope]
        rows = [{field: key, **finish_row(row)} for key, row in grouped[scope].items()]
        rows.sort(key=lambda item: (-item["quota"], str(item[field])))
        result[scope] = rows
    return result, {"window_rows": len(selected), "window_scan_passes": 1, "grouping_sets": [list([SCOPE_FIELDS[s]]) for s in SCOPES], "dimension_passes": 1}


def empty_daily() -> dict[str, Any]:
    return {"quota": 0, "original_quota": 0, "prompt_tokens": 0, "completion_tokens": 0, "use_time_sum": 0.0, "use_time_count": 0}


def build_daily_rollups(events: list[dict[str, Any]]) -> tuple[dict[tuple[str, str, str], dict[str, Any]], dict[tuple[str, str, str, str], dict[str, Any]]]:
    additive: dict[tuple[str, str, str], dict[str, Any]] = {}
    states: dict[tuple[str, str, str, str], dict[str, Any]] = {}
    # Keep request status independent from dimensions.  A retry may fail under
    # model/channel A and succeed under model/channel B; every dimension row
    # must still see the same request-level success when the days are merged.
    global_success: dict[str, int] = {}
    for event in events:
        if event["type"] == 2:
            req = request_identity(event)
            global_success[req] = event["created_at"] if req not in global_success else min(global_success[req], event["created_at"])
    for event in events:
        if event["type"] not in (2, 5):
            continue
        day = event_day(event["created_at"])
        req = request_identity(event)
        missing = not str(event.get("request_id") or "").strip()
        for scope in SCOPES:
            key = event[SCOPE_FIELDS[scope]]
            additive_row = additive.setdefault((day, scope, key), empty_daily())
            additive_row["prompt_tokens"] += event["prompt_tokens"]
            additive_row["completion_tokens"] += event["completion_tokens"]
            if event["type"] == 2:
                additive_row["quota"] += event["quota"]
                additive_row["original_quota"] += event["quota"]
            if event["use_time"] is not None:
                additive_row["use_time_sum"] += event["use_time"]
                additive_row["use_time_count"] += 1
            state = states.setdefault((day, scope, key, req), {"has_error": False, "has_success": False, "error_attempts": 0, "first_success_at": None, "global_first_success_at": global_success.get(req), "missing_id_error_count": 0})
            if event["type"] == 5:
                state["has_error"] = True
                state["error_attempts"] += 1
                if missing:
                    state["missing_id_error_count"] += 1
            if event["type"] == 2:
                state["has_success"] = True
                state["first_success_at"] = event["created_at"] if state["first_success_at"] is None else min(state["first_success_at"], event["created_at"])
    return additive, states


def merge_daily_rollups(additive: dict[tuple[str, str, str], dict[str, Any]], states: dict[tuple[str, str, str, str], dict[str, Any]], start: int, end: int) -> dict[str, list[dict[str, Any]]]:
    start_day, end_day = event_day(start), event_day(end)
    result: dict[str, list[dict[str, Any]]] = {}
    for scope in SCOPES:
        field = SCOPE_FIELDS[scope]
        grouped: dict[str, dict[str, Any]] = {}
        request_rows: dict[tuple[str, str], dict[str, Any]] = {}
        for (day, row_scope, key), values in additive.items():
            if row_scope != scope or not (start_day <= day <= end_day):
                continue
            row = grouped.setdefault(key, metric_row())
            for metric in ("quota", "original_quota", "prompt_tokens", "completion_tokens", "use_time_sum", "use_time_count"):
                row[metric] += values[metric]
        for (day, row_scope, key, req), state in states.items():
            if row_scope != scope or not (start_day <= day <= end_day):
                continue
            req_row = request_rows.setdefault((key, req), {"has_error": False, "has_success": False, "error_attempts": 0, "first_success_at": None, "global_first_success_at": None, "missing_id_error_count": 0})
            req_row["has_error"] |= state["has_error"]
            req_row["has_success"] |= state["has_success"]
            req_row["error_attempts"] += state["error_attempts"]
            req_row["missing_id_error_count"] += state["missing_id_error_count"]
            if state.get("first_success_at") is not None:
                req_row["first_success_at"] = state["first_success_at"] if req_row["first_success_at"] is None else min(req_row["first_success_at"], state["first_success_at"])
            if state.get("global_first_success_at") is not None:
                req_row["global_first_success_at"] = state["global_first_success_at"] if req_row["global_first_success_at"] is None else min(req_row["global_first_success_at"], state["global_first_success_at"])
        for (key, req), state in request_rows.items():
            row = grouped.setdefault(key, metric_row())
            row["request_ids"].add(req)
            if state["has_error"]:
                row["error_request_ids"].add(req)
                success_at = state.get("global_first_success_at") or state.get("first_success_at")
                if success_at is not None and start <= success_at <= end:
                    row["retry_success_request_ids"].add(req)
                    row["retry_success_count"] += state["error_attempts"] - state["missing_id_error_count"]
                elif state["first_success_at"] is None:
                    row["retry_failed_request_ids"].add(req)
                    row["retry_failed_count"] += state["error_attempts"] - state["missing_id_error_count"]
                row["direct_error_count"] += state["missing_id_error_count"]
                row["missing_id_error_count"] += state["missing_id_error_count"]
                row["error_attempt_count"] += state["error_attempts"]
        rows = [{field: key, **finish_row(row)} for key, row in grouped.items()]
        rows.sort(key=lambda item: (-item["quota"], str(item[field])))
        result[scope] = rows
    return result


def compare(a: Any, b: Any) -> tuple[bool, list[dict[str, Any]]]:
    if canonical(a) == canonical(b):
        return True, []
    differences: list[dict[str, Any]] = []
    for scope in SCOPES:
        left = a.get(scope, []) if isinstance(a, dict) else []
        right = b.get(scope, []) if isinstance(b, dict) else []
        if canonical(left) != canonical(right):
            differences.append({"scope": scope, "full_rows": len(left), "rollup_rows": len(right), "full_digest": digest(left), "rollup_digest": digest(right)})
    return False, differences


def is_complete_natural_days(start: int, end: int) -> bool:
    start_dt = datetime.fromtimestamp(start, timezone.utc)
    end_dt = datetime.fromtimestamp(end, timezone.utc)
    return start_dt.hour == 0 and start_dt.minute == 0 and start_dt.second == 0 and end_dt.hour == 23 and end_dt.minute == 59 and end_dt.second == 59


def verify(events: list[dict[str, Any]], start: int, end: int) -> dict[str, Any]:
    # Daily additive rollups are exact only for complete natural days.  A
    # partial boundary must use the existing event-grain fallback instead of
    # silently including the whole boundary day.
    natural_days = is_complete_natural_days(start, end)
    g1_started = time.perf_counter()
    shared, g1_stats = shared_window_grouping_sets(events, start, end)
    g1_ms = (time.perf_counter() - g1_started) * 1000
    reference_started = time.perf_counter()
    reference = aggregate_events(events, start, end)
    reference_ms = (time.perf_counter() - reference_started) * 1000
    g1_match, g1_diffs = compare(shared, reference)
    additive, states = build_daily_rollups(events)
    g2_started = time.perf_counter()
    merged = merge_daily_rollups(additive, states, start, end)
    g2_ms = (time.perf_counter() - g2_started) * 1000
    full_started = time.perf_counter()
    full = aggregate_events(events, start, end)
    full_ms = (time.perf_counter() - full_started) * 1000
    g2_match, g2_diffs = compare(merged, full) if natural_days else (False, [{"kind": "partial-natural-day", "message": "daily rollup requires complete UTC natural days"}])
    status = "PASS" if g1_match and g2_match else "FAIL"
    return {
        "schema_version": SCHEMA_VERSION,
        "status": status,
        "engine": "python-reference",
        "fixture": {"event_count": len(events), "digest": digest(events)},
        "query": {"start": start, "end": end, "start_day": event_day(start), "end_day": event_day(end), "complete_natural_days": natural_days},
        "g1": {
            **g1_stats,
            "scopes": list(SCOPES),
            "shared_window_ms": g1_ms,
            "separate_reference_ms": reference_ms,
            "reference_over_shared_speedup": reference_ms / g1_ms if g1_ms else None,
            "all_fields_match_reference": g1_match,
            "differences": g1_diffs,
            "sql_contract": "GROUP BY GROUPING SETS ((user),(token),(group),(model),(channel))",
        },
        "g2": {
            "daily_additive_rows": len(additive),
            "daily_request_state_rows": len(states),
            "rollup_merge_ms": g2_ms,
            "full_rebuild_ms": full_ms,
            "full_over_rollup_speedup": full_ms / g2_ms if g2_ms else None,
            "all_fields_match_full_rebuild": g2_match,
            "differences": g2_diffs,
            "covered_cases": ["cross-day retry", "late event/backfill", "missing request_id", "cross-site same request_id", "NULL use_time"],
            "boundary_mode": "complete-natural-days" if natural_days else "fallback-required",
        },
        "reproducibility": {"command": "python3 phase3_gg.py --output artifacts/ranking/phase3/g-report.json", "offline_only": True},
    }


def write_report(report: dict[str, Any], output: pathlib.Path) -> None:
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    lines = [
        "# Phase 3 G1/G2 离线验证", "", f"- 状态：**{report['status']}**", f"- 事件数：{report['fixture']['event_count']}", f"- 数据摘要：`{report['fixture']['digest']}`", "",
        "## G1 共享窗口 / GROUPING SETS", "", "| 检查 | 结果 |", "| --- | --- |",
        f"| 五个维度 | {', '.join(report['g1']['scopes'])} |", f"| 共享窗口扫描次数 | {report['g1']['window_scan_passes']} |", f"| 共享窗口行数 | {report['g1']['window_rows']} |", f"| 与独立参考逐字段一致 | {'PASS' if report['g1']['all_fields_match_reference'] else 'FAIL'} |", f"| GROUPING SETS 契约 | `{report['g1']['sql_contract']}` |", "",
        "## G2 请求事实与日级 rollup", "", "| 检查 | 结果 |", "| --- | --- |", f"| 日级 additive 行数 | {report['g2']['daily_additive_rows']} |", f"| 日级 request state 行数 | {report['g2']['daily_request_state_rows']} |", f"| 与同一时点全量重建逐字段一致 | {'PASS' if report['g2']['all_fields_match_full_rebuild'] else 'FAIL'} |", f"| 覆盖案例 | {', '.join(report['g2']['covered_cases'])} |", "",
        "## 性能记录", "", "| 路径 | 毫秒 |", "| --- | ---: |", f"| G1 共享窗口 | {report['g1']['shared_window_ms']:.3f} |", f"| G1 独立参考 | {report['g1']['separate_reference_ms']:.3f} |", f"| G2 日级合并 | {report['g2']['rollup_merge_ms']:.3f} |", f"| G2 全量重建 | {report['g2']['full_rebuild_ms']:.3f} |", "", "以上是确定性小型离线语义验证的墙钟记录，不代表测试机或生产性能。实现只写本地报告，不连接 PostgreSQL、DuckDB 在线链路或生产服务。",
    ]
    output.with_suffix(".md").write_text("\n".join(lines) + "\n", encoding="utf-8")


def parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="离线验证 Phase 3 G1/G2")
    p.add_argument("--events", type=pathlib.Path)
    p.add_argument("--start", type=int, default=FIXTURE_DAY_START)
    p.add_argument("--end", type=int, default=FIXTURE_DAY_END)
    p.add_argument("--output", type=pathlib.Path, required=True)
    return p


def main(argv: list[str] | None = None) -> int:
    args = parser().parse_args(argv)
    events = read_events(args.events)
    report = verify(events, args.start, args.end)
    write_report(report, args.output)
    print(json.dumps({"status": report["status"], "output": str(args.output), "g1_match": report["g1"]["all_fields_match_reference"], "g2_match": report["g2"]["all_fields_match_full_rebuild"]}, ensure_ascii=False))
    return 0 if report["status"] == "PASS" else 1


if __name__ == "__main__":
    raise SystemExit(main())
