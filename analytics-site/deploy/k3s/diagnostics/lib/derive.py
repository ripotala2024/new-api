#!/usr/bin/env python3
"""Derive safe, machine-comparable summaries from one collector result."""

from __future__ import annotations

import argparse
import hashlib
import json
import re
from pathlib import Path
from typing import Any

SOURCE_COMMIT = "f26fca54cc3aa3eef1c3c53cf12c0207036eebd2"
CONFIGMAP_BLOB = "539b3dfe7896dc81125b60c88fcf7daafdbdc497"
ADMIN_CACHE_BLOB = "93484cb4ea5b65741e23dcc316869a86fb28bbd0"
STATEFULSET_BLOB = "a0fd2b7f58b877711e6dd93bf0b5836258de4be5"
WARM_GUARD_BLOB = "22567042ab1940895938e8b984369fc63bee2ff4"
RESOURCE_LINUX_BLOB = "a75442c83cbb7fb1d518efb4e0f27c76a97d9184"


def load_json(path: Path, default: Any) -> Any:
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return default


def dump(path: Path, value: Any) -> None:
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def all_containers(pod: dict[str, Any]) -> list[dict[str, Any]]:
    return [*pod.get("status", {}).get("containerStatuses", []),
            *pod.get("status", {}).get("initContainerStatuses", [])]


def text_files(root: Path, pattern: str) -> list[str]:
    values = []
    for p in sorted(root.glob(pattern)):
        try:
            values.append(p.read_text(encoding="utf-8", errors="replace"))
        except OSError:
            pass
    return values


def event_records(root: Path) -> list[dict[str, Any]]:
    records: list[dict[str, Any]] = []
    for name in ("pod-events.json", "node-events.json"):
        data = load_json(root / name, {})
        records.extend(data.get("items", []) if isinstance(data, dict) else [])
    return records


def event_evidence(root: Path) -> dict[str, Any]:
    matches: list[dict[str, str]] = []
    for item in event_records(root):
        reason = str(item.get("reason", ""))
        message = str(item.get("message", ""))
        low = f"{reason} {message}".lower()
        if reason in {"OOMKilling", "SystemOOM", "Evicted", "Unhealthy", "Failed", "Killing"} or any(
            token in low for token in ("oom", "oom-kill", "out of memory", "memory cgroup", "memory pressure", "disk pressure", "ephemeral-storage",
                                       "probe failed", "liveness probe", "startup probe", "readiness probe")
        ):
            matches.append({"reason": reason, "message": message[:1000],
                            "type": str(item.get("type", "")),
                            "lastTimestamp": str(item.get("lastTimestamp", item.get("eventTime", "")))})
    return {"count": len(matches), "matches": matches}


def termination_evidence(pod: dict[str, Any]) -> list[dict[str, Any]]:
    out = []
    for status in all_containers(pod):
        name = status.get("name", "")
        for slot in ("state", "lastState"):
            state = status.get(slot) or {}
            term = state.get("terminated")
            if term:
                out.append({"container": name, "slot": slot,
                            "reason": term.get("reason"), "exitCode": term.get("exitCode"),
                            "signal": term.get("signal"), "message": term.get("message"),
                            "startedAt": term.get("startedAt"), "finishedAt": term.get("finishedAt")})
    return out


def parse_sections(text: str) -> dict[str, str]:
    sections: dict[str, str] = {}
    current = None
    buf: list[str] = []
    for line in text.splitlines():
        if line.startswith("--- ") and line.endswith(" ---"):
            if current is not None:
                sections[current] = "\n".join(buf).strip()
            current = line[4:-4].strip()
            buf = []
        elif current is not None:
            buf.append(line)
    if current is not None:
        sections[current] = "\n".join(buf).strip()
    return sections


def parse_number(value: str | None) -> int | None:
    if not value or value.strip() in {"max", "-1"}:
        return None
    try:
        return int(value.strip())
    except ValueError:
        return None


def parse_kv(text: str) -> dict[str, int | str]:
    out: dict[str, int | str] = {}
    for line in text.splitlines():
        parts = line.split()
        if len(parts) >= 2:
            n = parse_number(parts[1])
            out[parts[0]] = n if n is not None else parts[1]
    return out


def cgroup_summary(root: Path) -> dict[str, Any]:
    files = text_files(root, "cgroup/*.txt")
    sections: dict[str, str] = {}
    for raw in files:
        sections.update(parse_sections(raw))
    # The shell collector stores one fixed path per file using '/' -> '_'.
    # Reconstruct only those fixed paths; this is not used to execute anything.
    for path in sorted((root / "cgroup").glob("*.txt")):
        stem = path.name[:-4] if path.name.endswith(".txt") else path.name
        if stem.startswith("_"):
            logical = "/" + stem[1:].replace("_", "/")
            try:
                sections.setdefault(logical, path.read_text(encoding="utf-8", errors="replace").strip())
            except OSError:
                pass
    result: dict[str, Any] = {"raw_sections": sorted(sections)}
    for key in ("memory.current", "memory.max", "memory.peak", "memory.swap.current", "memory.swap.max"):
        if f"/sys/fs/cgroup/{key}" in sections:
            result[key.replace(".", "_")] = parse_number(sections[f"/sys/fs/cgroup/{key}"].splitlines()[0])
    for key in ("memory.events", "memory.stat", "cpu.stat", "io.stat", "memory/memory.stat"):
        if f"/sys/fs/cgroup/{key}" in sections:
            result[key.replace("/", "_").replace(".", "_")] = parse_kv(sections[f"/sys/fs/cgroup/{key}"])
    for key in ("cpu.pressure", "memory.pressure", "io.pressure"):
        if f"/sys/fs/cgroup/{key}" in sections:
            result[key.replace(".", "_")] = sections[f"/sys/fs/cgroup/{key}"]
    result["memory_oom_kill"] = int(result.get("memory_events", {}).get("oom_kill", 0) or 0)
    result["memory_oom"] = int(result.get("memory_events", {}).get("oom", 0) or 0)
    current = result.get("memory_current")
    maximum = result.get("memory_max")
    peak = result.get("memory_peak")
    if isinstance(current, int) and isinstance(maximum, int) and maximum > 0:
        result["memory_ratio"] = round(current / maximum, 6)
    else:
        result["memory_ratio"] = None
    result["memory_current_mib"] = round(current / 1048576, 3) if isinstance(current, int) else None
    result["memory_max_mib"] = round(maximum / 1048576, 3) if isinstance(maximum, int) else None
    result["memory_peak_mib"] = round(peak / 1048576, 3) if isinstance(peak, int) else None
    return result


def log_signatures(root: Path) -> dict[str, int]:
    signatures = {
        "panic": r"\bpanic\b",
        "fatal": r"\bfatal\b",
        "duckdb": r"duckdb",
        "spill": r"spill|SPILL_DISK_LOW",
        "query_memory_limit": r"QUERY_MEMORY_LIMIT|memory limit|out of memory",
        "probe": r"probe failed|liveness probe|readiness probe|startup probe",
        "warm_preempted": r"WARM_PREEMPTED|WARM_RESOURCE_|WARM_RESTART_COOLDOWN|WARM_STARTUP_DELAY",
        "warm_cache_error": r"REDIS_CACHE_WRITE_FAILED|WARM_DEFERRED|WARM_INTERRUPTED",
        "listen": r"listen tcp|address already in use",
        "config": r"config(uration)? (error|invalid)|invalid.*config",
    }
    text = "\n".join(text_files(root, "logs/*.log"))
    return {name: len(re.findall(pattern, text, re.I)) for name, pattern in signatures.items()}


def warm_guard(root: Path) -> dict[str, Any]:
    """Keep only resource-guard fields useful for comparison, never raw text."""
    try:
        raw = (root / "warm-resource.txt").read_text(encoding="utf-8", errors="replace")
        value = json.loads(raw)
    except (OSError, json.JSONDecodeError):
        return {"available": False}
    allowed = {"state", "reason", "working_set_bytes", "memory_limit_bytes", "memory_ratio",
               "cpu_some_avg10", "io_full_avg10", "memory_full_avg10", "target", "activity",
               "warm_active", "outcome", "consecutive_interruptions", "cooldown_until", "next_warm_at",
               "storage_error", "blocked_reason"}
    def select(item: Any) -> Any:
        if not isinstance(item, dict):
            return None
        return {key: item.get(key) for key in sorted(allowed) if key in item}
    if isinstance(value, dict):
        return {"available": True, "current": select(value.get("current")),
                "previous": select(value.get("previous")),
                "top_level": select(value)}
    return {"available": False}


def classify(root: Path, pod: dict[str, Any]) -> dict[str, Any]:
    terms = termination_evidence(pod)
    events = event_evidence(root)
    cgroup = cgroup_summary(root)
    status = pod.get("status", {})
    reason = str(status.get("reason", ""))
    event_text = " ".join(f"{x.get('reason','')} {x.get('message','')}" for x in events["matches"])
    low_event = event_text.lower()
    oom_term = any(x.get("reason") == "OOMKilled" for x in terms)
    oom_cgroup = (cgroup.get("memory_oom_kill", 0) or 0) > 0 or (cgroup.get("memory_oom", 0) or 0) > 0
    oom_node = any(str(x.get("reason", "")) in {"OOMKilling", "SystemOOM"} for x in events["matches"]) or ("oom" in low_event and "memory" in low_event)
    evicted = reason == "Evicted" or any(x.get("reason") == "Evicted" for x in events["matches"])
    probe = any(x.get("reason") == "Unhealthy" and "probe" in str(x.get("message", "")).lower()
                for x in events["matches"])
    nonzero = any(isinstance(x.get("exitCode"), int) and x.get("exitCode") != 0 for x in terms)
    sigkill = any(x.get("exitCode") == 137 or x.get("signal") == 9 for x in terms)
    if oom_term or oom_cgroup or oom_node:
        category = "oom"
        confidence = "high" if oom_term or oom_cgroup else "medium"
    elif evicted:
        category, confidence = "eviction", "high"
    elif probe:
        category, confidence = "probe_failure", "medium"
    elif sigkill:
        category, confidence = "sigkill_or_unknown", "low"
    elif nonzero:
        category, confidence = "application_crash", "medium"
    else:
        category, confidence = "unknown", "low"
    return {"primary_category": category, "confidence": confidence,
            "evidence": {"terminations": terms, "events": events,
                         "cgroup_oom": {"oom": cgroup.get("memory_oom"), "oom_kill": cgroup.get("memory_oom_kill")},
                         "pod_phase": status.get("phase"), "pod_reason": reason,
                         "exit_137_or_sigkill": sigkill},
            "caveats": [
                "CrashLoopBackOff is a waiting state, not a root cause.",
                "Exit 137 is not labeled OOM without OOMKilled, cgroup, or node evidence.",
                "Previous cgroup counters are unavailable after a recreated Pod; compare with another package only when the Pod identity is stable.",
            ]}


def resources(pod: dict[str, Any], workload: dict[str, Any]) -> dict[str, Any]:
    containers = []
    for c in pod.get("spec", {}).get("containers", []):
        containers.append({"name": c.get("name"), "resources": c.get("resources", {}),
                           "volumeMounts": c.get("volumeMounts", []),
                           "probes": {k: c.get(k) for k in ("startupProbe", "livenessProbe", "readinessProbe") if c.get(k) is not None}})
    volumes = pod.get("spec", {}).get("volumes", [])
    return {"pod_containers": containers, "pod_volumes": volumes,
            "pod_securityContext": pod.get("spec", {}).get("securityContext", {}),
            "workload_uid": workload.get("metadata", {}).get("uid"),
            "workload_generation": workload.get("metadata", {}).get("generation")}


def effective_config(root: Path) -> dict[str, Any]:
    cm = load_json(root / "configmap.json", {})
    data = cm.get("data", {}) if isinstance(cm, dict) else {}
    expected = {
        "ANALYTICS_DUCKDB_MEMORY_MB": "400",
        "ANALYTICS_DUCKDB_THREADS": "1",
        "ANALYTICS_DUCKDB_SPILL_MB": "4096",
        "ANALYTICS_AUTO_WARM_ENABLED": "1",
        "ANALYTICS_HISTORY_WARM_DAYS": "60",
        "ANALYTICS_SYNC_INTERVAL_SECONDS": "120",
        "ANALYTICS_CORRECTION_SECONDS": "300",
        "ANALYTICS_IO_BYTES_PER_SEC": "4000000",
    }
    observed = {key: data.get(key) for key in expected}
    source = {key: ("configmap" if key in data else "missing") for key in expected}
    return {"source_reference": {"repository": "ripotala2024/new-api", "main_commit": SOURCE_COMMIT,
                                  "configmap_blob": CONFIGMAP_BLOB, "admin_cache_blob": ADMIN_CACHE_BLOB,
                                  "statefulset_blob": STATEFULSET_BLOB},
            "baseline": {"duckdb_engine_budget_mb": 400, "auto_warm_enabled": True, "history_warm_days": 60,
                          "duckdb_budget_is_rss_limit": False},
            "observed_configmap_values": observed, "observed_source": source,
            "portal_persisted_overrides": "unknown_without_authenticated_or_local_status",
            "secret_values_read": False,
            "note": "ConfigMap defaults are not proof of the effective Portal value; runtime config is intentionally not read or decrypted."}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("result_dir", type=Path)
    args = parser.parse_args()
    root = args.result_dir
    pod = load_json(root / "pod.json", {})
    workload = load_json(root / "statefulset.json", {})
    cgroup = cgroup_summary(root)
    dump(root / "probes.json", {"containers": [{"name": c.get("name"), "startupProbe": c.get("startupProbe"),
                                                "livenessProbe": c.get("livenessProbe"), "readinessProbe": c.get("readinessProbe")}
                                               for c in pod.get("spec", {}).get("containers", [])],
                                  "conditions": pod.get("status", {}).get("conditions", []),
                                  "events": event_evidence(root)})
    dump(root / "resources.json", {**resources(pod, workload), "cgroup": cgroup,
                                    "top_available": (root / "top-pod.txt").exists()})
    dump(root / "cgroup.json", cgroup)
    dump(root / "config-effective.json", effective_config(root))
    classification = classify(root, pod)
    summary = {"schema": "analytics-site-k3s-diagnostic/v1", "classification": classification,
               "termination_evidence": termination_evidence(pod), "log_signatures": log_signatures(root),
               "warm_guard": warm_guard(root),
               "source": {"repository": "ripotala2024/new-api", "main_commit": SOURCE_COMMIT,
                          "configmap_blob": CONFIGMAP_BLOB, "admin_cache_blob": ADMIN_CACHE_BLOB,
                          "statefulset_blob": STATEFULSET_BLOB, "warm_guard_blob": WARM_GUARD_BLOB,
                          "resource_linux_blob": RESOURCE_LINUX_BLOB}}
    dump(root / "summary.json", summary)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
