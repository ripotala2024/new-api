#!/usr/bin/env python3
"""Offline test-machine runners for Phase 3 scale and incremental evidence.

The commands in this module consume an explicit immutable mirror snapshot or
read-only round export.  They never fabricate 7d/30d/8M-row results and never
write PostgreSQL, Redis, or an online API.
"""

from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import json
import os
import pathlib
import resource
import statistics
import subprocess
import sys
import tempfile
import time
import uuid
from collections.abc import Iterable
from typing import Any

try:
    from phase3_incremental import (
        IncrementalEngine, Query, _derive_range, _snapshot_id, aggregate_shared,
        compare_values, normalize_event, read_events,
    )
except ImportError:  # pragma: no cover
    from .phase3_incremental import (  # type: ignore
        IncrementalEngine, Query, _derive_range, _snapshot_id, aggregate_shared,
        compare_values, normalize_event, read_events,
    )

ROOT = pathlib.Path(__file__).resolve().parent
RANKING_LAB = ROOT / "ranking_lab.py"


def write_json(path: pathlib.Path, value: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(
        json.dumps(value, ensure_ascii=False, indent=2, sort_keys=True, default=str) + "\n",
        encoding="utf-8",
    )


def read_json(path: pathlib.Path) -> Any:
    return json.loads(path.read_text(encoding="utf-8"))


def dir_size(path: pathlib.Path | None) -> int:
    if path is None or not path.exists():
        return 0
    if path.is_file():
        return path.stat().st_size
    return sum(item.stat().st_size for item in path.rglob("*") if item.is_file())


def proc_sample(pid: int) -> dict[str, int]:
    """Best-effort RSS and Linux I/O sample; absent /proc is acceptable."""

    values: dict[str, int] = {}
    try:
        for line in pathlib.Path(f"/proc/{pid}/status").read_text().splitlines():
            key, _, raw = line.partition(":")
            if key in {"VmRSS", "VmHWM"}:
                values[key.lower()] = int(raw.strip().split()[0]) * 1024
    except (FileNotFoundError, OSError, ValueError):
        pass
    try:
        for line in pathlib.Path(f"/proc/{pid}/io").read_text().splitlines():
            key, _, raw = line.partition(":")
            if key in {"rchar", "wchar", "read_bytes", "write_bytes", "syscr", "syscw"}:
                values[key] = int(raw.strip())
    except (FileNotFoundError, OSError, ValueError):
        pass
    return values


def run_with_metrics(argv: list[str], temp_dir: pathlib.Path | None, timeout_seconds: int = 900) -> dict[str, Any]:
    """Bounded offline child execution; files avoid PIPE buffer deadlocks."""
    started = time.perf_counter()
    before_ru = resource.getrusage(resource.RUSAGE_CHILDREN)
    peak: dict[str, int] = {}
    temp_peak = dir_size(temp_dir)
    timed_out = False
    # Benchmark/profile may emit more than a pipe buffer. Drain into private
    # temporary files and retain only a tail in the report.
    with tempfile.TemporaryFile() as out, tempfile.TemporaryFile() as err:
        process = subprocess.Popen(argv, stdout=out, stderr=err)
        first = proc_sample(process.pid)
        try:
            while process.poll() is None:
                sample = proc_sample(process.pid)
                for key, value in sample.items():
                    peak[key] = max(peak.get(key, 0), value)
                temp_peak = max(temp_peak, dir_size(temp_dir))
                if time.perf_counter() - started >= timeout_seconds:
                    timed_out = True
                    process.kill()
                    break
                time.sleep(0.05)
        finally:
            if process.poll() is None:
                process.kill()
            process.wait()
        def tail(handle):
            length = handle.seek(0, os.SEEK_END)
            handle.seek(max(0, length - 12000))
            return handle.read().decode("utf-8", errors="replace")
        stdout, stderr = tail(out), tail(err)
    after_ru = resource.getrusage(resource.RUSAGE_CHILDREN)
    return {
        "argv": argv,
        "returncode": process.returncode,
        "timed_out": timed_out,
        "elapsed_ms": (time.perf_counter() - started) * 1000,
        "stdout": stdout,
        "stderr": stderr,
        "rss_peak_bytes": peak.get("vmhwm", peak.get("vmrss")),
        "cpu_user_s": max(0.0, after_ru.ru_utime - before_ru.ru_utime),
        "cpu_system_s": max(0.0, after_ru.ru_stime - before_ru.ru_stime),
        "io": {
            key: max(0, peak.get(key, 0) - first.get(key, 0))
            for key in ("rchar", "wchar", "read_bytes", "write_bytes", "syscr", "syscw")
            if key in peak and key in first
        },
        "io_boundary": "Sampled process counters may miss final writeback; use cgroup device counters for acceptance.",
        "temp_peak_bytes": temp_peak,
        "temp_bytes_after": dir_size(temp_dir),
    }


def snapshot_manifest(snapshot: pathlib.Path) -> dict[str, Any]:
    path = snapshot / "manifest.json"
    if not path.is_file():
        raise FileNotFoundError(f"snapshot manifest not found: {path}")
    value = read_json(path)
    if not isinstance(value, dict):
        raise ValueError("snapshot manifest must be a JSON object")
    return value


def snapshot_range(manifest: dict[str, Any], start: int | None, end: int | None) -> tuple[int, int]:
    if start is not None and end is not None:
        return start, end
    for left, right in (("report_start", "report_end"), ("export_start", "export_end")):
        if manifest.get(left) is not None and manifest.get(right) is not None:
            return int(manifest[left]), int(manifest[right])
    raise ValueError("--start/--end are required when manifest has no range")


def variant_relations(variant: str) -> list[str]:
    return {
        "a": ["ranking_events"],
        "b": ["ranking_events_ordered"],
        "d1": ["ranking_wide_events"],
        "d2": ["ranking_wide_events"],
        "f": ["daily_additive"],
    }.get(variant, [])


def duckdb_storage(snapshot: pathlib.Path, variants: Iterable[str]) -> dict[str, Any]:
    database = snapshot / "ranking.duckdb"
    result: dict[str, Any] = {"status": "unavailable", "variants": {}}
    if not database.is_file():
        result["error"] = f"missing {database}"
        return result
    try:
        import duckdb  # type: ignore
    except ImportError:
        result["error"] = "duckdb Python package is not installed"
        return result
    conn = duckdb.connect(str(database), read_only=True)
    try:
        result["status"] = "available"
        for variant in variants:
            item: dict[str, Any] = {"relations": {}}
            for relation in variant_relations(variant):
                try:
                    rows = conn.execute(f"PRAGMA storage_info('{relation}')").fetchall()
                    groups = sorted({int(row[1]) for row in rows if len(row) > 1 and str(row[1]).isdigit()})
                    item["relations"][relation] = {
                        "storage_info_rows": len(rows),
                        "row_group_count": len(groups),
                        "row_groups": groups,
                    }
                except Exception as exc:
                    item["relations"][relation] = {"status": "unavailable", "error": str(exc)}
            result["variants"][variant] = item
    finally:
        conn.close()
    return result


def pg_reference(path: pathlib.Path | None) -> dict[str, Any]:
    if path is None:
        return {"status": "not_supplied", "note": "No PostgreSQL timing is inferred without a supplied read-only reference."}
    if not path.is_file():
        return {"status": "not_run", "error": f"missing PostgreSQL reference: {path}"}
    try:
        value = read_json(path)
    except (OSError, ValueError) as exc:
        return {"status": "invalid", "error": str(exc)}
    if not isinstance(value, dict):
        return {"status": "invalid", "error": "reference must be a JSON object"}
    value = dict(value)
    value.setdefault("status", "supplied")
    return value


def timings(value: dict[str, Any], keys: tuple[str, ...]) -> list[float]:
    for key in keys:
        raw = value.get(key)
        if isinstance(raw, list):
            values = []
            for item in raw:
                try:
                    values.append(float(item))
                except (TypeError, ValueError):
                    pass
            if values:
                return values
    queries = value.get("queries")
    if isinstance(queries, list):
        values = []
        for item in queries:
            if isinstance(item, dict):
                for key in ("elapsed_ms", "wall_ms", "duration_ms", "total_ms"):
                    try:
                        values.append(float(item[key]))
                        break
                    except (KeyError, TypeError, ValueError):
                        continue
        if values:
            return values
    # Accept the compact plan/reference shape emitted by the mirror bundle:
    # {"scopes": {"user": {"Execution Time": ...}, ...}}.  The five
    # values are deliberately kept separate so the comparison can sum the
    # five independent PostgreSQL scans rather than report their median.
    for container_key in ("scopes", "plans", "results"):
        container = value.get(container_key)
        if not isinstance(container, dict):
            continue
        values = []
        for item in container.values():
            if not isinstance(item, dict):
                continue
            for key in ("five_query_ms", "elapsed_ms", "wall_ms", "duration_ms", "total_ms", "execution_ms", "execution_time_ms", "Execution Time"):
                raw = item.get(key)
                if isinstance(raw, (int, float)):
                    values.append(float(raw))
                    break
        if values:
            return values
    # The mirror validator also writes a top-level scope map
    # (``{"user": {"Execution Time": ...}, ...}``).
    values = []
    for item in value.values():
        if not isinstance(item, dict):
            continue
        for key in ("elapsed_ms", "wall_ms", "duration_ms", "total_ms", "execution_ms", "execution_time_ms", "Execution Time"):
            raw = item.get(key)
            if isinstance(raw, (int, float)):
                values.append(float(raw))
                break
    if values:
        return values
    return []


def compare_pg(benchmark: dict[str, Any], pg: dict[str, Any]) -> dict[str, Any]:
    pg_values = timings(pg, ("five_query_ms", "independent_ms", "postgres_ms", "query_ms"))
    duck_values: list[float] = []
    for value in benchmark.get("variants", {}).values():
        if not isinstance(value, dict):
            continue
        batch = value.get("batch", {})
        summary = batch.get("hot_summary", {}) if isinstance(batch, dict) else {}
        try:
            duck_values.append(float(summary["median_ms"]))
        except (KeyError, TypeError, ValueError):
            pass
    if not pg_values or not duck_values:
        return {
            "status": "pending",
            "postgres_five_query_ms": pg_values,
            "duckdb_batch_hot_median_ms": duck_values,
            "note": "Provide both PG five-query timings and DuckDB batch summary to compute speedup.",
        }
    pg_total = sum(pg_values)
    pg_median = statistics.median(pg_values)
    duck_median = min(duck_values)
    return {
        "status": "available",
        "postgres_five_query_ms": pg_values,
        "postgres_five_query_total_ms": pg_total,
        "postgres_median_ms": pg_median,
        "duckdb_batch_hot_median_ms": duck_median,
        "pg_over_duckdb_speedup": pg_total / duck_median if duck_median else None,
        "note": "PG is the sum of five independent dimension queries; DuckDB is one shared-window batch. Valid only for the same machine, data window, and query semantics.",
    }


def profile_scan_metrics(value: Any) -> dict[str, int]:
    """Summarise scan operators without depending on a DuckDB profile schema."""

    scan_nodes = 0
    operator_rows_scanned = 0
    cumulative_rows_scanned = 0

    def visit(node: Any) -> None:
        nonlocal scan_nodes, operator_rows_scanned, cumulative_rows_scanned
        if isinstance(node, dict):
            text = " ".join(str(node.get(key, "")) for key in ("name", "operator_name", "extra_info", "type")).upper()
            if "SCAN" in text:
                scan_nodes += 1
            for key in ("operator_rows_scanned", "rows_scanned"):
                raw = node.get(key)
                if isinstance(raw, (int, float)):
                    operator_rows_scanned += int(raw)
            raw = node.get("cumulative_rows_scanned")
            if isinstance(raw, (int, float)):
                cumulative_rows_scanned = max(cumulative_rows_scanned, int(raw))
            for child in node.values():
                visit(child)
        elif isinstance(node, list):
            for child in node:
                visit(child)

    visit(value)
    return {
        "scan_operator_nodes": scan_nodes,
        "operator_rows_scanned_total": operator_rows_scanned,
        "cumulative_rows_scanned": cumulative_rows_scanned,
    }


def scale_coverage(label: str, manifest: dict[str, Any], start: int, end: int) -> tuple[bool, str]:
    span = max(0, end - start + 1)
    row_count = manifest.get("row_count")
    try:
        rows = int(row_count)
    except (TypeError, ValueError):
        rows = 0
    if label == "7d" and span < 6 * 86400:
        return False, "7d requires at least a six-day inclusive evidence window"
    if label == "30d" and span < 29 * 86400:
        return False, "30d requires at least a 29-day inclusive evidence window"
    if label in {"8m", "8000000"} and rows < 7_000_000:
        return False, "8m requires at least 7,000,000 source rows"
    return True, "coverage threshold met"


def run_scale(args: argparse.Namespace) -> dict[str, Any]:
    output = pathlib.Path(args.output).resolve()
    snapshot = pathlib.Path(args.snapshot).resolve()
    try:
        manifest = snapshot_manifest(snapshot)
        start, end = snapshot_range(manifest, args.start, args.end)
    except (OSError, ValueError) as exc:
        report = {"schema_version": 1, "status": "NOT_RUN", "label": args.label, "error": str(exc)}
        write_json(output, report)
        return report
    if args.label not in {"7d", "30d", "8m", "8000000", "custom"}:
        raise ValueError("--label must identify 7d, 30d, 8m/8000000, or custom")
    coverage_ok, coverage_note = scale_coverage(args.label, manifest, start, end)
    if not coverage_ok:
        report = {
            "schema_version": 1,
            "status": "NOT_RUN",
            "label": args.label,
            "snapshot": str(snapshot),
            "manifest": {key: manifest.get(key) for key in ("row_count", "report_start", "report_end", "raw_sha256")},
            "range": {"start": start, "end": end},
            "coverage": {"status": "insufficient", "note": coverage_note},
            "boundary": "输入没有达到该标签的实际规模门槛，工具不运行 benchmark，也不外推性能。",
        }
        write_json(output, report)
        output.with_suffix(".md").write_text(scale_markdown(report), encoding="utf-8")
        return report
    temp_dir = pathlib.Path(args.temp_directory).resolve() if args.temp_directory else output.parent / f"{output.stem}-spill"
    temp_dir.mkdir(parents=True, exist_ok=True)
    benchmark_output = output.parent / f"{output.stem}-benchmark"
    variants = [item.strip() for item in args.variants.split(",") if item.strip()]
    argv = [
        sys.executable, str(RANKING_LAB), "benchmark",
        "--snapshot", str(snapshot), "--scope", args.scope,
        "--start", str(start), "--end", str(end),
        "--variants", ",".join(variants),
        "--cold-runs", str(args.cold_runs), "--hot-runs", str(args.hot_runs),
        "--output", str(benchmark_output), "--temp-directory", str(temp_dir),
    ]
    if args.threads is not None:
        argv.extend(["--threads", str(args.threads)])
    if args.memory_limit:
        argv.extend(["--memory-limit", args.memory_limit])
    run = run_with_metrics(argv, temp_dir)
    benchmark_path = benchmark_output / "benchmark.json"
    benchmark = read_json(benchmark_path) if benchmark_path.is_file() else {}
    profiles: dict[str, Any] = {}
    if not args.skip_profile:
        profile_scope = args.scope if args.scope != "all" else "user"
        for variant in variants:
            profile_output = benchmark_output / f"profile-{variant}"
            profile_argv = [
                sys.executable, str(RANKING_LAB), "profile",
                "--snapshot", str(snapshot), "--scope", profile_scope,
                "--variant", variant, "--start", str(start), "--end", str(end),
                "--output", str(profile_output), "--temp-directory", str(temp_dir),
            ]
            if args.threads is not None:
                profile_argv.extend(["--threads", str(args.threads)])
            if args.memory_limit:
                profile_argv.extend(["--memory-limit", args.memory_limit])
            profile_run = run_with_metrics(profile_argv, temp_dir)
            profile_file = profile_output / "profile.json"
            profile_payload = read_json(profile_file) if profile_file.is_file() else {}
            profiles[variant] = {
                "process_metrics": profile_run,
                "scan": profile_scan_metrics(profile_payload.get("profile", profile_payload)),
                "profile": profile_payload,
            }
    pg = pg_reference(pathlib.Path(args.pg_reference).resolve() if args.pg_reference else None)
    report = {
        "schema_version": 1,
        "status": "PASS" if run["returncode"] == 0 and bool(benchmark) and all(item["process_metrics"]["returncode"] == 0 and bool(item["profile"]) for item in profiles.values()) else "FAIL",
        "label": args.label,
        "snapshot": str(snapshot),
        "manifest": {key: manifest.get(key) for key in ("row_count", "report_start", "report_end", "raw_sha256")},
        "range": {"start": start, "end": end},
        "coverage": {"status": "pass", "note": coverage_note},
        "benchmark": benchmark,
        "process_metrics": run,
        "profiles": profiles,
        "duckdb_storage": duckdb_storage(snapshot, variants),
        "postgres_reference": pg,
        "comparison": compare_pg(benchmark, pg),
        "reproducible_command": " ".join(argv),
        "boundary": "Offline read-only snapshot only. Supply actual 7d, 30d, and near-8M snapshots and PG reference evidence; no scale or speed is fabricated.",
        "created_at": dt.datetime.now(dt.timezone.utc).isoformat(),
    }
    write_json(output, report)
    output.with_suffix(".md").write_text(scale_markdown(report), encoding="utf-8")
    return report


def scale_markdown(report: dict[str, Any]) -> str:
    manifest = report.get("manifest", {})
    metrics = report.get("process_metrics", {})
    comparison = report.get("comparison", {})
    rss = metrics.get("rss_peak_bytes")
    rss_text = "not observed" if rss is None else f"{int(rss) / 1024 / 1024:.2f} MiB"
    profile_lines = []
    for variant, item in report.get("profiles", {}).items():
        scan = item.get("scan", {}) if isinstance(item, dict) else {}
        profile_lines.append(
            f"- Profile {variant}: cumulative rows scanned {scan.get('cumulative_rows_scanned', 0)}; "
            f"scan operators {scan.get('scan_operator_nodes', 0)}; "
            f"operator rows scanned {scan.get('operator_rows_scanned_total', 0)}"
        )
    return "\n".join(
        [
            f"# Phase 3 {report.get('label', 'scale')} scale validation",
            "",
            f"- Status: **{report.get('status')}**; rows: {manifest.get('row_count', 'unknown')}",
            f"- Snapshot: {report.get('snapshot')}; range: {report.get('range', {}).get('start')}..{report.get('range', {}).get('end')}",
            f"- Benchmark wall time: {float(metrics.get('elapsed_ms', 0)):.2f} ms; RSS peak: {rss_text}",
            f"- Child CPU: user {float(metrics.get('cpu_user_s', 0)):.3f}s / system {float(metrics.get('cpu_system_s', 0)):.3f}s; IO: {metrics.get('io', {})}; temp peak/after: {metrics.get('temp_peak_bytes', 0)}/{metrics.get('temp_bytes_after', 0)} bytes",
            f"- DuckDB row-group/storage inspection: {report.get('duckdb_storage', {}).get('status')}",
            f"- PG comparison: {comparison.get('status')}; total five-query ms {comparison.get('postgres_five_query_total_ms', 'pending')}; {comparison.get('note', '')}",
            *profile_lines,
            "",
            "## Reproducible command",
            "",
            "    " + str(report.get("reproducible_command", "")),
            "",
            str(report.get("boundary", "")),
            "",
        ]
    )


def state_paths(state_dir: pathlib.Path) -> tuple[pathlib.Path, pathlib.Path]:
    return state_dir / "events.jsonl", state_dir / "state.json"


def read_round_events(path: pathlib.Path) -> list[dict[str, Any]]:
    """Read JSON/JSONL or an immutable ranking_raw.parquet round export."""

    parquet = path / "ranking_raw.parquet" if path.is_dir() else path
    if parquet.suffix.lower() != ".parquet":
        return read_events(path)
    try:
        import duckdb  # type: ignore
    except ImportError as exc:
        raise ValueError("reading Parquet rounds requires the duckdb package") from exc
    conn = duckdb.connect()
    try:
        cursor = conn.execute("SELECT * FROM read_parquet(?)", [str(parquet)])
        columns = [item[0] for item in cursor.description]
        rows = cursor.fetchall()
    finally:
        conn.close()
    events = []
    for index, row in enumerate(rows):
        value = dict(zip(columns, row))
        # ranking_raw.parquet carries the source `type` column rather than the
        # fixture's boolean `is_error`; preserve the same 2=success/5=error
        # semantics used by the JSON/JSONL reader.
        if "is_error" not in value and value.get("type") is not None:
            value["is_error"] = int(value["type"]) == 5
        events.append(normalize_event(value, index))
    return events


def _sync_directory(path: pathlib.Path) -> None:
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_DIRECTORY", 0))
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def _sha256_file(path: pathlib.Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _durable_json(path: pathlib.Path, value: dict[str, Any]) -> None:
    temp = None
    try:
        with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, prefix=".state-", delete=False) as handle:
            temp = pathlib.Path(handle.name)
            json.dump(value, handle, ensure_ascii=False, sort_keys=True)
            handle.write("\n")
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temp, path)
        _sync_directory(path.parent)
    finally:
        if temp is not None:
            temp.unlink(missing_ok=True)


def save_state(engine: IncrementalEngine, state_dir: pathlib.Path, *, before_publish=None) -> None:
    """Offline single-writer checkpoint: immutable generation + one commit point.

    A generation is never read through a glob. state.json is the sole pointer.
    A crash after writing the generation but before replacing the pointer
    leaves the previous checkpoint valid. Orphans are retained for inspection.
    This deliberately remains an O(N) offline reference, not the online writer.
    """
    state_dir.mkdir(parents=True, exist_ok=True)
    generations = state_dir / "generations"
    generations.mkdir(exist_ok=True)
    _sync_directory(state_dir)
    generation = generations / (uuid.uuid4().hex + ".jsonl")
    with generation.open("x", encoding="utf-8") as handle:
        for event in sorted(engine.events_by_key.values(), key=lambda row: (row["created_at"], row["log_id"], row["site"])):
            handle.write(json.dumps(event, ensure_ascii=False, sort_keys=True) + "\n")
        handle.flush()
        os.fsync(handle.fileno())
    _sync_directory(generations)
    metadata = {
        "schema_version": 2,
        "generation": generation.name,
        "events_sha256": _sha256_file(generation),
        "watermark": list(engine.watermark),
        "last_updated": engine.last_updated,
        "active_snapshot_id": engine.active_snapshot.get("snapshot_id") if engine.active_snapshot else None,
        "as_of": engine.active_snapshot.get("as_of", 0) if engine.active_snapshot else 0,
        "snapshot_history": engine.snapshot_history,
        "event_count": len(engine.events_by_key),
    }
    if before_publish is not None:
        before_publish()
    _durable_json(state_dir / "state.json", metadata)


def load_state(state_dir: pathlib.Path, correction_window_seconds: int) -> IncrementalEngine:
    legacy_path, state_path = state_paths(state_dir)
    engine = IncrementalEngine(correction_window_seconds)
    if not state_path.is_file():
        if legacy_path.exists():
            raise ValueError("legacy event file has no committed state; use a new state directory")
        return engine
    metadata = read_json(state_path)
    if metadata.get("schema_version") != 2:
        # v1 wrote the event file and metadata separately. Matching row count
        # cannot prove consistency; never silently resume from an unverified pair.
        raise ValueError("legacy state is not crash-consistent; preserve it and re-import rounds into a new state directory")
    name = metadata.get("generation")
    if not isinstance(name, str) or len(name) != 38 or not name.endswith(".jsonl") or any(c not in "0123456789abcdef" for c in name[:-6]):
        raise ValueError("invalid committed generation name")
    events_path = state_dir / "generations" / name
    if not events_path.is_file() or _sha256_file(events_path) != metadata.get("events_sha256"):
        raise ValueError("committed generation missing or checksum mismatch")
    events = read_events(events_path)
    engine.events_by_key = {(event["site"], str(event.get("source_id") or event["log_id"])): event for event in events}
    if len(events) != metadata.get("event_count") or len(engine.events_by_key) != len(events):
        raise ValueError("committed event count or identity mismatch")
    engine.rollup = engine.rollup.__class__(events)
    raw = metadata["watermark"]
    engine.watermark = (int(raw[0]), int(raw[1]))
    actual = max(((event["created_at"],event["log_id"]) for event in events), default=(0,0))
    if engine.watermark != actual:
        raise ValueError("committed watermark mismatch")
    engine.last_updated = int(metadata.get("last_updated", 0))
    snapshot_id = metadata.get("active_snapshot_id")
    if not snapshot_id:
        raise ValueError("committed snapshot ID missing")
    engine.active_snapshot = {
        "snapshot_id": snapshot_id, "events": events, "rollup": engine.rollup,
        "watermark": engine.watermark, "as_of": int(metadata.get("as_of", 0)),
    }
    engine.snapshot_history = [str(item) for item in metadata.get("snapshot_history", [snapshot_id])]
    return engine


def self_metrics(state_dir: pathlib.Path, temp_dir: pathlib.Path | None) -> dict[str, int]:
    usage = resource.getrusage(resource.RUSAGE_SELF)
    multiplier = 1 if sys.platform == "darwin" else 1024
    return {
        "rss_bytes": int(usage.ru_maxrss * multiplier),
        "state_bytes": dir_size(state_dir),
        "temp_bytes": dir_size(temp_dir),
    }


def old_snapshot_query(engine: IncrementalEngine, query: Query) -> str:
    if not engine.active_snapshot:
        return "NONE"
    try:
        aggregate_shared(engine.active_snapshot["events"], query)
        return "PASS"
    except Exception:
        return "FAIL"


def reconcile_active_snapshot(engine: IncrementalEngine, query: Query) -> dict[str, Any]:
    """Compare the active rollup with a same-time full rebuild."""

    if not engine.active_snapshot:
        return {"status": "NOT_RUN", "field_differences": []}
    full, _ = aggregate_shared(engine.active_snapshot["events"], query)
    merged, info = engine.rollup.query(query)
    if not info.get("used_rollup"):
        merged, fallback = aggregate_shared(engine.active_snapshot["events"], query)
        info["fallback_scan_events"] = fallback["scan_events"]
    differences = compare_values(full, merged)
    return {
        "status": "PASS" if not differences else "FAIL",
        "used_rollup": bool(info.get("used_rollup")),
        "field_differences": differences[:100],
        "result_digest": hashlib.sha256(
            json.dumps(full, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode("utf-8")
        ).hexdigest(),
    }


def normalise_query(events: list[dict[str, Any]], args: argparse.Namespace) -> Query:
    derived_start, derived_end = _derive_range(events)
    return Query(
        args.start if args.start is not None else derived_start,
        args.end if args.end is not None else derived_end,
        args.permission_scope, args.authorization_version, args.statistics_rule_version,
    )


def run_incremental(args: argparse.Namespace) -> dict[str, Any]:
    output = pathlib.Path(args.output).resolve()
    state_dir = pathlib.Path(args.state_dir).resolve()
    temp_dir = pathlib.Path(args.temp_directory).resolve() if args.temp_directory else None
    if temp_dir:
        temp_dir.mkdir(parents=True, exist_ok=True)
    paths = [pathlib.Path(item).resolve() for item in args.rounds]
    missing = [str(path) for path in paths if not (path.is_file() or (path.is_dir() and (path / 'ranking_raw.parquet').is_file()))]
    if missing:
        report = {"schema_version": 1, "status": "NOT_RUN", "error": "missing round input(s)", "missing": missing}
        write_json(output, report)
        return report
    all_events: list[dict[str, Any]] = []
    for path in paths:
        all_events.extend(read_round_events(path))
    query = normalise_query(all_events, args)
    engine = load_state(state_dir, args.correction_window_seconds)
    reports: list[dict[str, Any]] = []
    for number, path in enumerate(paths, 1):
        source = read_round_events(path)
        before = self_metrics(state_dir, temp_dir)
        snapshot_before = engine.active_snapshot.get("snapshot_id") if engine.active_snapshot else None
        watermark_before = list(engine.watermark)
        as_of = args.as_of_start + (number - 1) * args.interval_seconds if args.as_of_start is not None else max((event["created_at"] for event in source), default=query.end)
        started = time.perf_counter()
        if args.interrupt_round == number:
            trial = load_state(state_dir, args.correction_window_seconds)
            result = trial.sync(source, as_of, query)
            result.update({
                "status": "INTERRUPTED",
                "publish_status": "INTERRUPTED_BEFORE_PUBLISH",
                "active_snapshot_id": snapshot_before,
                "old_snapshot_query_status": old_snapshot_query(engine, query),
            })
        else:
            result = engine.sync(source, as_of, query, force_failure=args.fail_round == number)
            if result.get("status") == "PASS":
                save_state(engine, state_dir)
            else:
                result["old_snapshot_query_status"] = old_snapshot_query(engine, query)
        result["round"] = number
        result["source"] = str(path)
        result["source_event_count"] = len(source)
        result["actual_imported_rows"] = int(result.get("new_rows", 0)) + int(result.get("changed_rows", 0))
        result["watermark_before"] = watermark_before
        result["elapsed_ms"] = (time.perf_counter() - started) * 1000
        result["metrics_before"] = before
        result["metrics_after"] = self_metrics(state_dir, temp_dir)
        result["memory_peak_bytes"] = max(before["rss_bytes"], result["metrics_after"]["rss_bytes"])
        result["reconcile"] = reconcile_active_snapshot(engine, query)
        reports.append(result)
        if args.interrupt_round == number and args.stop_on_interrupt:
            break
    def round_gate(item: dict[str, Any]) -> bool:
        status = item.get("status")
        reconcile_status = item.get("reconcile", {}).get("status")
        if status == "PASS":
            return reconcile_status == "PASS"
        if status in {"FAILED", "INTERRUPTED"}:
            # A failed/interrupted staging attempt is acceptable only when an
            # already-published snapshot remains queryable.  The active
            # snapshot itself is reconciled above, so a failure cannot hide a
            # rollup mismatch behind the fallback path.
            return item.get("old_snapshot_query_status") == "PASS" and reconcile_status in {"PASS", "NOT_RUN"}
        return False

    passed = bool(reports) and all(round_gate(item) for item in reports)
    report = {
        "schema_version": 1,
        "status": "PASS" if passed else "FAIL",
        "state_dir": str(state_dir),
        "interval_seconds": args.interval_seconds,
        "correction_window_seconds": args.correction_window_seconds,
        "query": {
            "start": query.start, "end": query.end,
            "permission_scope": query.permission_scope,
            "authorization_version": query.authorization_version,
            "statistics_rule_version": query.statistics_rule_version,
        },
        "rounds": reports,
        "active_snapshot_id": engine.active_snapshot.get("snapshot_id") if engine.active_snapshot else None,
        "watermark": list(engine.watermark),
        "boundary": "Read-only mirror export files only; no production PostgreSQL, Redis, synchronizer, or online API is touched.",
        "created_at": dt.datetime.now(dt.timezone.utc).isoformat(),
    }
    write_json(output, report)
    output.with_suffix(".md").write_text(incremental_markdown(report), encoding="utf-8")
    return report


def incremental_markdown(report: dict[str, Any]) -> str:
    lines = [
        "# Phase 3 multi-round incremental refresh report",
        "",
        f"- Status: **{report.get('status')}**; interval {report.get('interval_seconds')} seconds; correction window {report.get('correction_window_seconds')} seconds",
        f"- Active snapshot: {report.get('active_snapshot_id')}; watermark: {report.get('watermark')}",
        "",
        "| Round | Source rows | Candidates | Imported | Duplicates | Changed | Corrections | Late | Affected requests | Watermark | Elapsed ms | RSS peak | Publish |",
        "| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- | ---: | ---: | --- |",
    ]
    for item in report.get("rounds", []):
        lines.append(
            f"| {item.get('round')} | {item.get('source_event_count', 0)} | {item.get('candidate_rows', 0)} | {item.get('actual_imported_rows', 0)} | {item.get('idempotent_duplicates', 0)} | {item.get('changed_rows', 0)} | {item.get('correction_rows', 0)} | {item.get('late_rows', 0)} | {item.get('affected_request_count', 0)} | {item.get('watermark_after', item.get('watermark_before', []))} | {float(item.get('elapsed_ms', 0)):.2f} | {int(item.get('memory_peak_bytes', 0)) / 1024 / 1024:.2f} MiB | {item.get('publish_status', '')} |"
        )
    lines.extend(["", "## Reproducible command", "", "    phase3_real.py incremental ...", "", str(report.get("boundary", "")), ""])
    return "\n".join(lines)


def run_matrix(args: argparse.Namespace) -> dict[str, Any]:
    required = {item.strip() for item in args.require.split(",") if item.strip()}
    cases: dict[str, str] = {}
    for raw in args.case:
        if "=" not in raw:
            raise ValueError(f"--case expects LABEL=SNAPSHOT: {raw}")
        label, path = raw.split("=", 1)
        cases[label] = path
    missing = sorted(required - cases.keys())
    reports: dict[str, Any] = {}
    for label, path in cases.items():
        child = argparse.Namespace(**vars(args))
        child.label, child.snapshot = label, path
        child.output = str(pathlib.Path(args.output).with_name(f"{pathlib.Path(args.output).stem}-{label}.json"))
        reports[label] = run_scale(child)
    result = {
        "schema_version": 1,
        "status": "PASS" if not missing and reports and all(item.get("status") == "PASS" for item in reports.values()) else "NOT_RUN" if missing else "FAIL",
        "required": sorted(required), "missing": missing, "cases": reports,
        "boundary": "Only supplied actual snapshots are summarised; missing 7d/30d/8m inputs stay NOT_RUN.",
        "created_at": dt.datetime.now(dt.timezone.utc).isoformat(),
    }
    path = pathlib.Path(args.output).resolve()
    write_json(path, result)
    path.with_suffix(".md").write_text(
        "# Phase 3 scale matrix\n\n"
        f"- Status: **{result['status']}**; missing: {result['missing']}\n\n"
        "| Label | Status | Rows | Storage | PG comparison |\n| --- | --- | ---: | --- | --- |\n"
        + "\n".join(
            f"| {label} | {item.get('status')} | {item.get('manifest', {}).get('row_count', 'unknown')} | {item.get('duckdb_storage', {}).get('status')} | {item.get('comparison', {}).get('status')} |"
            for label, item in reports.items()
        )
        + "\n\n" + result["boundary"] + "\n",
        encoding="utf-8",
    )
    return result


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Phase 3 real-scale and mirror incremental offline validation")
    sub = parser.add_subparsers(dest="command", required=True)
    scale = sub.add_parser("scale")
    scale.add_argument("--label", required=True)
    scale.add_argument("--snapshot", required=True)
    scale.add_argument("--start", type=int)
    scale.add_argument("--end", type=int)
    scale.add_argument("--scope", default="all")
    scale.add_argument("--variants", default="a,f")
    scale.add_argument("--cold-runs", type=int, default=3)
    scale.add_argument("--hot-runs", type=int, default=3)
    scale.add_argument("--threads", type=int)
    scale.add_argument("--memory-limit")
    scale.add_argument("--temp-directory")
    scale.add_argument("--pg-reference")
    scale.add_argument("--skip-profile", action="store_true")
    scale.add_argument("--output", required=True)
    scale.set_defaults(func=run_scale)
    matrix = sub.add_parser("matrix")
    matrix.add_argument("--case", action="append", required=True, help="LABEL=SNAPSHOT, repeat for 7d/30d/8m")
    matrix.add_argument("--require", default="7d,30d,8m")
    matrix.add_argument("--output", required=True)
    matrix.add_argument("--start", type=int)
    matrix.add_argument("--end", type=int)
    matrix.add_argument("--scope", default="all")
    matrix.add_argument("--variants", default="a,f")
    matrix.add_argument("--cold-runs", type=int, default=3)
    matrix.add_argument("--hot-runs", type=int, default=3)
    matrix.add_argument("--threads", type=int)
    matrix.add_argument("--memory-limit")
    matrix.add_argument("--temp-directory")
    matrix.add_argument("--pg-reference")
    matrix.add_argument("--skip-profile", action="store_true")
    matrix.set_defaults(func=run_matrix)
    incremental = sub.add_parser("incremental")
    incremental.add_argument("--round", dest="rounds", action="append", required=True)
    incremental.add_argument("--state-dir", required=True)
    incremental.add_argument("--output", required=True)
    incremental.add_argument("--start", type=int)
    incremental.add_argument("--end", type=int)
    incremental.add_argument("--interval-seconds", type=int, choices=(60, 120, 180), default=120)
    incremental.add_argument("--correction-window-seconds", type=int, default=300)
    incremental.add_argument("--as-of-start", type=int)
    incremental.add_argument("--interrupt-round", type=int, default=0)
    incremental.add_argument("--stop-on-interrupt", action="store_true")
    incremental.add_argument("--fail-round", type=int, default=0)
    incremental.add_argument("--permission-scope", default="all")
    incremental.add_argument("--authorization-version", default="auth-v1")
    incremental.add_argument("--statistics-rule-version", default="ranking-v1")
    incremental.add_argument("--temp-directory")
    incremental.set_defaults(func=run_incremental)
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    try:
        report = args.func(args)
    except (OSError, ValueError, RuntimeError) as exc:
        raise SystemExit(str(exc)) from None
    print(json.dumps({"status": report.get("status"), "output": getattr(args, "output", None)}, ensure_ascii=False))
    return 0 if report.get("status") in {"PASS", "NOT_RUN"} else 1


if __name__ == "__main__":
    raise SystemExit(main())
