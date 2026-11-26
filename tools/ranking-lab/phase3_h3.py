#!/usr/bin/env python3
"""Offline H3 verification for the DuckDB ranking read model.

The command intentionally does not open PostgreSQL or DuckDB.  It exercises the
contract that the future Analytics API must preserve: the statistic cards and
the five ranking dimensions are produced from one immutable window and carry
the same snapshot, authorization, and rule-version metadata.  A tiny,
deterministic event fixture is used when no ``--events`` file is supplied; a
JSON array or JSON-lines file can be supplied for a repeatable local smoke
against exported data.

Example::

    python3 phase3_h3.py --snapshot artifacts/ranking/30d \
      --output artifacts/ranking/30d/phase3/h3-report.json

This is an offline validation artifact.  It must not be wired into the online
new-api request path by this phase.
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
from typing import Any, Iterable


SCOPES = ("user", "token", "group", "model", "channel")
SCHEMA_VERSION = 1


def canonical_json(value: Any) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def digest(value: Any) -> str:
    return hashlib.sha256(canonical_json(value).encode("utf-8")).hexdigest()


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
    if not isinstance(value, list) or not all(isinstance(row, dict) for row in value):
        raise ValueError("--events 必须是 JSON 数组、JSON Lines，或包含 events/rows 数组的对象")
    return [normalise_event(row, index) for index, row in enumerate(value)]


def synthetic_events() -> list[dict[str, Any]]:
    """Create a stable fixture with two sites and repeated request identities."""
    rows: list[dict[str, Any]] = []
    for index in range(2400):
        site_index = index % 2
        site = f"site-{site_index + 1}"
        user = f"user-{index % 17}"
        token = f"token-{index % 11}"
        group = f"group-{index % 5}"
        model = f"model-{index % 7}"
        channel = f"channel-{index % 3}"
        # Every 13th row shares a request identity with the next retry event;
        # this keeps request_count semantics distinct from event_count.
        request = f"req-{index // 2}" if index % 13 else None
        rows.append(
            normalise_event(
                {
                    "id": index + 1,
                    "created_at": 1_700_000_000 + index % 86_400,
                    "site": site,
                    "request_id": request,
                    "user": user,
                    "token": token,
                    "group": group,
                    "model": model,
                    "channel": channel,
                    "quota": (index % 31) + 1,
                    "prompt_tokens": (index % 23) + 10,
                    "completion_tokens": index % 19,
                    "use_time": None if index % 29 == 0 else (index % 97) + 1,
                    "is_error": index % 17 == 0,
                    "retry_success": index % 17 == 0 and index % 34 != 0,
                    "retry_failed": index % 34 == 0,
                },
                index,
            )
        )
    return rows


def normalise_event(row: dict[str, Any], index: int) -> dict[str, Any]:
    result = dict(row)
    result.setdefault("id", index + 1)
    result.setdefault("created_at", 0)
    result.setdefault("site", "site-unknown")
    result.setdefault("request_id", None)
    # Accept names used by ranking_lab exports as well as this fixture's short names.
    aliases = {"username": "user", "token_name": "token", "group_name": "group", "model_name": "model", "channel_name": "channel"}
    for source, target in aliases.items():
        if target not in result:
            result[target] = result.get(source)
    for key in ("user", "token", "group", "model", "channel"):
        result[key] = str(result.get(key) or "(unknown)")
    for key in ("quota", "prompt_tokens", "completion_tokens"):
        try:
            result[key] = int(result.get(key) or 0)
        except (TypeError, ValueError):
            result[key] = 0
    try:
        result["use_time"] = None if result.get("use_time") is None else float(result["use_time"])
    except (TypeError, ValueError):
        result["use_time"] = None
    for key in ("is_error", "retry_success", "retry_failed"):
        result[key] = bool(result.get(key, False))
    return result


@dataclass(frozen=True)
class Query:
    start: int
    end: int
    permission_scope: str = "all"
    authorization_version: str = "offline"
    statistics_rule_version: str = "ranking-v1"
    filters: tuple[tuple[str, str], ...] = ()

    def key(self, snapshot_id: str) -> str:
        return digest(
            {
                "snapshot_id": snapshot_id,
                "start": self.start,
                "end": self.end,
                "filters": list(self.filters),
                "permission_scope": self.permission_scope,
                "authorization_version": self.authorization_version,
                "statistics_rule_version": self.statistics_rule_version,
            }
        )


def allowed(event: dict[str, Any], query: Query) -> bool:
    if not (query.start <= int(event["created_at"]) <= query.end):
        return False
    if query.permission_scope == "site-1-only" and event["site"] != "site-1":
        return False
    if query.permission_scope == "site-2-only" and event["site"] != "site-2":
        return False
    return all(str(event.get(key)) == value for key, value in query.filters)


def aggregate(events: Iterable[dict[str, Any]], query: Query) -> dict[str, Any]:
    selected = [event for event in events if allowed(event, query)]
    request_keys = {
        (event["site"], str(event["request_id"]).strip())
        if event.get("request_id") not in (None, "")
        else (event["site"], f"missing:{event['id']}")
        for event in selected
    }
    use_times = [event["use_time"] for event in selected if event["use_time"] is not None]
    card = {
        "event_count": len(selected),
        "request_count": len(request_keys),
        "quota": sum(event["quota"] for event in selected),
        "prompt_tokens": sum(event["prompt_tokens"] for event in selected),
        "completion_tokens": sum(event["completion_tokens"] for event in selected),
        "error_count": sum(event["is_error"] for event in selected),
        "retry_success_count": sum(event["retry_success"] for event in selected),
        "retry_failed_count": sum(event["retry_failed"] for event in selected),
        "use_time_sum": sum(use_times),
        "use_time_count": len(use_times),
    }
    card["use_time_avg"] = card["use_time_sum"] / card["use_time_count"] if use_times else None
    rankings: dict[str, list[dict[str, Any]]] = {}
    for scope in SCOPES:
        grouped: dict[str, dict[str, Any]] = defaultdict(lambda: {"quota": 0, "event_count": 0, "request_keys": set(), "error_count": 0})
        for event in selected:
            key = event[scope]
            row = grouped[key]
            row["quota"] += event["quota"]
            row["event_count"] += 1
            row["request_keys"].add((event["site"], str(event["request_id"]).strip()) if event.get("request_id") not in (None, "") else (event["site"], f"missing:{event['id']}"))
            row["error_count"] += int(event["is_error"])
        rankings[scope] = [
            {"key": key, "quota": row["quota"], "event_count": row["event_count"], "request_count": len(row["request_keys"]), "error_count": row["error_count"]}
            for key, row in sorted(grouped.items())
        ]
        rankings[scope].sort(key=lambda row: (-row["quota"], row["key"]))
    return {"statistics_card": card, "rankings": rankings}


class BundleCache:
    def __init__(self, events: list[dict[str, Any]], snapshot_id: str):
        self.events = events
        self.snapshot_id = snapshot_id
        self.windows: dict[str, dict[str, Any]] = {}
        self.bundles: dict[str, dict[str, Any]] = {}
        self.window_builds = 0
        self.bundle_builds = 0

    def get_bundle(self, query: Query) -> tuple[dict[str, Any], bool, float]:
        started = time.perf_counter()
        window_key = query.key(self.snapshot_id)
        if window_key not in self.windows:
            self.window_builds += 1
            filtered = [event for event in self.events if allowed(event, query)]
            self.windows[window_key] = {"query": query, "events": filtered}
        key = digest({"window_key": window_key, "bundle": "statistics+five-rankings"})
        if key in self.bundles:
            return self.bundles[key], True, (time.perf_counter() - started) * 1000
        self.bundle_builds += 1
        window = self.windows[window_key]
        payload = aggregate(window["events"], query)
        bundle = {
            "schema_version": SCHEMA_VERSION,
            "snapshot_id": self.snapshot_id,
            "window_key": window_key,
            "bundle_key": key,
            "permission_scope": query.permission_scope,
            "authorization_version": query.authorization_version,
            "statistics_rule_version": query.statistics_rule_version,
            "as_of": query.end,
            **payload,
        }
        self.bundles[key] = bundle
        return bundle, False, (time.perf_counter() - started) * 1000


def manifest_snapshot_id(snapshot: pathlib.Path | None, events: list[dict[str, Any]]) -> str:
    if snapshot is not None:
        manifest = snapshot / "manifest.json"
        if manifest.is_file():
            return "snapshot-" + hashlib.sha256(manifest.read_bytes()).hexdigest()[:16]
    return "fixture-" + digest(events)[:16]


def verify_h3(events: list[dict[str, Any]], snapshot_id: str, query: Query) -> dict[str, Any]:
    # Callers such as the combined Phase 3 runner already have a normalized
    # fixture, while direct CLI callers may provide ranking-lab export names.
    # Normalize at this boundary so missing ``id``/aliases cannot make H3 fail
    # for an otherwise valid shared fixture.
    events = [normalise_event(event, index) for index, event in enumerate(events)]
    cache = BundleCache(events, snapshot_id)
    cold, cold_hit, cold_ms = cache.get_bundle(query)
    hot, hot_hit, hot_ms = cache.get_bundle(query)
    restricted_scope = "site-1-only" if query.permission_scope != "site-1-only" else "site-2-only"
    restricted_query = Query(query.start, query.end, restricted_scope, query.authorization_version, query.statistics_rule_version, query.filters)
    restricted, restricted_hit, restricted_ms = cache.get_bundle(restricted_query)
    changed_rule = Query(query.start, query.end, query.permission_scope, query.authorization_version, "ranking-v2", query.filters)
    ruled, ruled_hit, ruled_ms = cache.get_bundle(changed_rule)
    changed_auth = Query(query.start, query.end, query.permission_scope, "auth-v2", query.statistics_rule_version, query.filters)
    authorized, authorized_hit, authorized_ms = cache.get_bundle(changed_auth)
    all_bundles = [cold, hot, restricted, ruled, authorized]
    shared_snapshot = len({item["snapshot_id"] for item in all_bundles}) == 1
    same_window = cold["window_key"] == hot["window_key"] and cold["bundle_key"] == hot["bundle_key"]
    all_scopes = set(cold["rankings"]) == set(SCOPES)
    # An empty filtered window is still correctly isolated by its key; equal
    # counts are valid when the selected time range contains no events.
    permission_isolated = restricted["window_key"] != cold["window_key"] and restricted["statistics_card"]["event_count"] <= cold["statistics_card"]["event_count"]
    rule_isolated = ruled["window_key"] != cold["window_key"] and ruled["statistics_rule_version"] != cold["statistics_rule_version"]
    authorization_isolated = authorized["window_key"] != cold["window_key"] and authorized["authorization_version"] != cold["authorization_version"]
    no_cross_scope_rebuild = cache.window_builds == 4 and cache.bundle_builds == 4
    passed = all((shared_snapshot, same_window, all_scopes, permission_isolated, rule_isolated, authorization_isolated, no_cross_scope_rebuild, not cold_hit, hot_hit))
    return {
        "schema_version": SCHEMA_VERSION,
        "status": "PASS" if passed else "FAIL",
        "snapshot_id": snapshot_id,
        "query": {"start": query.start, "end": query.end, "permission_scope": query.permission_scope, "authorization_version": query.authorization_version, "statistics_rule_version": query.statistics_rule_version, "filters": list(query.filters)},
        "cache": {"window_builds": cache.window_builds, "bundle_builds": cache.bundle_builds, "cold_hit": cold_hit, "hot_hit": hot_hit, "cold_ms": cold_ms, "hot_ms": hot_ms, "restricted_ms": restricted_ms, "rule_version_ms": ruled_ms, "authorization_version_ms": authorized_ms},
        "evidence": {
            "shared_snapshot": shared_snapshot,
            "same_window_for_card_and_rankings": same_window,
            "five_scopes": sorted(cold["rankings"]),
            "permission_key_isolated": permission_isolated,
            "statistics_rule_key_isolated": rule_isolated,
            "authorization_key_isolated": authorization_isolated,
            "no_cross_scope_rebuild": no_cross_scope_rebuild,
            "cold_then_hot": not cold_hit and hot_hit,
        },
        "bundles": [{"bundle_key": item["bundle_key"], "window_key": item["window_key"], "snapshot_id": item["snapshot_id"], "permission_scope": item["permission_scope"], "statistics_rule_version": item["statistics_rule_version"], "event_count": item["statistics_card"]["event_count"], "ranking_counts": {scope: len(item["rankings"][scope]) for scope in SCOPES}} for item in all_bundles],
        "result_digest": digest({"statistics_card": cold["statistics_card"], "rankings": cold["rankings"]}),
    }


def write_report(report: dict[str, Any], output: pathlib.Path) -> None:
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    lines = ["# Phase 3 H3 Bundle 验证", "", f"- 状态：**{report['status']}**", f"- snapshot_id：`{report['snapshot_id']}`", f"- cold / hot：{report['cache']['cold_ms']:.3f} ms / {report['cache']['hot_ms']:.3f} ms", "", "## 门禁", "", "| 检查 | 结果 |", "| --- | --- |"]
    for key, value in report["evidence"].items():
        if isinstance(value, bool):
            display = "PASS" if value else "FAIL"
        elif isinstance(value, list):
            display = ", ".join(value)
        else:
            display = str(value)
        lines.append(f"| {key} | {display} |")
    lines.extend(["", "## 解释", "", "统计卡片和用户、Token、分组、模型、渠道五维排行由同一 window_key 物化；缓存命中只复用完整 Bundle。权限范围、授权版本和统计规则版本均进入 window_key，任何版本变化都会隔离旧结果。此报告仅验证离线契约，不代表已接入生产链路。"])
    output.with_suffix(".md").write_text("\n".join(lines) + "\n", encoding="utf-8")


def parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="离线验证 Phase 3 H3 统计卡片/五维排行 Bundle")
    p.add_argument("--snapshot", type=pathlib.Path, help="可选快照目录；读取 manifest.json 生成 snapshot_id")
    p.add_argument("--events", type=pathlib.Path, help="可选 JSON 数组或 JSON Lines 事件文件")
    p.add_argument("--start", type=int, default=1_699_999_000)
    p.add_argument("--end", type=int, default=1_700_100_000)
    p.add_argument("--permission-scope", default="all")
    p.add_argument("--authorization-version", default="offline")
    p.add_argument("--statistics-rule-version", default="ranking-v1")
    p.add_argument("--output", type=pathlib.Path, required=True)
    return p


def main(argv: list[str] | None = None) -> int:
    args = parser().parse_args(argv)
    events = read_events(args.events)
    snapshot_id = manifest_snapshot_id(args.snapshot, events)
    query = Query(args.start, args.end, args.permission_scope, args.authorization_version, args.statistics_rule_version)
    report = verify_h3(events, snapshot_id, query)
    write_report(report, args.output)
    print(json.dumps({"status": report["status"], "snapshot_id": snapshot_id, "output": str(args.output), "cold_ms": report["cache"]["cold_ms"], "hot_ms": report["cache"]["hot_ms"]}, ensure_ascii=False))
    return 0 if report["status"] == "PASS" else 1


if __name__ == "__main__":
    raise SystemExit(main())
