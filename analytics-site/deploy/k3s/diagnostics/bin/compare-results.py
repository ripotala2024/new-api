#!/usr/bin/env python3
"""Compare two sanitized analytics-site K3s diagnostic result packages.

The comparator is deliberately offline.  It accepts result directories or
the tar.gz bundles produced by diagnose-analytics-k3s.sh, never invokes
kubectl, and never needs a kubeconfig, Secret, or application credential.
"""

from __future__ import annotations

import argparse
import datetime as dt
import json
import sys
import tarfile
import tempfile
from contextlib import contextmanager
from pathlib import Path
from typing import Any, Iterator


SCHEMA = "analytics-site-k3s-diagnostic/v1"


def read_json(root: Path, name: str, default: Any = None) -> Any:
    try:
        return json.loads((root / name).read_text(encoding="utf-8"))
    except (OSError, UnicodeError, json.JSONDecodeError):
        return {} if default is None else default


def read_text(root: Path, name: str) -> str:
    try:
        return (root / name).read_text(encoding="utf-8", errors="replace")
    except OSError:
        return ""


@contextmanager
def materialize(value: str) -> Iterator[Path]:
    """Yield a result directory, safely extracting a tar.gz when necessary."""

    source = Path(value).expanduser()
    if source.is_dir():
        yield source
        return
    if not source.is_file() or not tarfile.is_tarfile(source):
        raise ValueError(f"结果包不存在或不是目录/tar 文件: {value}")
    with tempfile.TemporaryDirectory(prefix="analytics-k3s-compare-") as temp:
        destination = Path(temp).resolve()
        destination.mkdir(parents=True, exist_ok=True)
        with tarfile.open(source, "r:*") as archive:
            members = archive.getmembers()
            for member in members:
                # Reject absolute names and `..` traversal before extraction.
                target = (destination / member.name).resolve()
                if target != destination and destination not in target.parents:
                    raise ValueError(f"结果包包含越界路径: {member.name}")
                if member.issym() or member.islnk():
                    link_target = (target.parent / member.linkname).resolve()
                    if link_target != destination and destination not in link_target.parents:
                        raise ValueError(f"结果包包含越界链接: {member.name}")
            # Do not restore links from an untrusted result package.  The
            # collector never creates them, and skipping them keeps this tool
            # compatible with Python 3.9–3.13 without filter= requirements.
            for member in members:
                if member.issym() or member.islnk() or not (member.isfile() or member.isdir()):
                    continue
                try:
                    archive.extract(member, destination, filter="data")
                except TypeError:  # Python 3.11 and earlier
                    archive.extract(member, destination)
        # Bundles contain one top-level directory; tolerate a flat directory
        # as well so hand-copied results can be compared.
        if (destination / "manifest.json").exists():
            yield destination
        else:
            candidates = [p for p in destination.iterdir() if p.is_dir()]
            if len(candidates) == 1:
                yield candidates[0]
            else:
                yield destination


def as_int(value: Any) -> int | None:
    if isinstance(value, bool):
        return None
    if isinstance(value, int):
        return value
    if isinstance(value, float) and value.is_integer():
        return int(value)
    if isinstance(value, str):
        try:
            return int(value.strip())
        except ValueError:
            return None
    return None


def as_float(value: Any) -> float | None:
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return float(value)
    try:
        return float(str(value))
    except (TypeError, ValueError):
        return None


def all_statuses(pod: dict[str, Any]) -> list[dict[str, Any]]:
    status = pod.get("status", {}) if isinstance(pod, dict) else {}
    return [*status.get("containerStatuses", []), *status.get("initContainerStatuses", [])]


def event_reasons(root: Path) -> dict[str, int]:
    counts: dict[str, int] = {}
    for filename in ("pod-events.json", "node-events.json"):
        data = read_json(root, filename, {})
        for item in data.get("items", []) if isinstance(data, dict) else []:
            reason = str(item.get("reason", "Unknown"))
            counts[reason] = counts.get(reason, 0) + 1
    return dict(sorted(counts.items()))


def probe_summary(pod: dict[str, Any]) -> list[dict[str, Any]]:
    def safe_probe(value: Any) -> dict[str, Any] | None:
        if not isinstance(value, dict):
            return None
        result = {key: value.get(key) for key in (
            "initialDelaySeconds", "periodSeconds", "timeoutSeconds",
            "successThreshold", "failureThreshold", "terminationGracePeriodSeconds",
        ) if key in value}
        if isinstance(value.get("httpGet"), dict):
            http = value["httpGet"]
            result["httpGet"] = {key: http.get(key) for key in ("path", "port", "scheme") if key in http}
            result["http_headers_count"] = len(http.get("httpHeaders", []))
        if isinstance(value.get("exec"), dict):
            result["exec_command_count"] = len(value["exec"].get("command", []))
        if isinstance(value.get("tcpSocket"), dict):
            result["tcpSocket"] = {"port": value["tcpSocket"].get("port")}
        if isinstance(value.get("grpc"), dict):
            result["grpc"] = {key: value["grpc"].get(key) for key in ("port", "service") if key in value["grpc"]}
        return result
    out = []
    for container in pod.get("spec", {}).get("containers", []):
        out.append({
            "name": container.get("name"),
            "startup": safe_probe(container.get("startupProbe")),
            "liveness": safe_probe(container.get("livenessProbe")),
            "readiness": safe_probe(container.get("readinessProbe")),
        })
    return out


def resource_limits(pod: dict[str, Any]) -> dict[str, Any]:
    result: dict[str, Any] = {}
    for container in pod.get("spec", {}).get("containers", []):
        result[str(container.get("name", ""))] = container.get("resources", {})
    return result


def log_signatures(root: Path) -> dict[str, int]:
    return read_json(root, "summary.json", {}).get("log_signatures", {})


def capability_stats(root: Path) -> dict[str, int]:
    stats: dict[str, int] = {}
    try:
        lines = (root / "capability-matrix.tsv").read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError:
        lines = []
    for line in lines:
        fields = line.split("\t", 2)
        if len(fields) >= 2:
            status = fields[1]
            stats[status] = stats.get(status, 0) + 1
    return stats


def filesystem_rows(root: Path, filename: str = "filesystem.txt") -> list[dict[str, str]]:
    rows = []
    for line in read_text(root, filename).splitlines():
        if not line.strip() or line.lstrip().startswith("Filesystem") or line.startswith("cat:"):
            continue
        fields = line.split()
        if len(fields) >= 6 and fields[-1].startswith("/"):
            rows.append({"filesystem": fields[0][:100], "blocks": fields[1], "used": fields[2],
                         "available": fields[3], "use_percent": fields[4], "mount": fields[5][:100]})
    return rows


def safe_termination(value: Any) -> dict[str, Any]:
    if not isinstance(value, dict):
        return {}
    return {key: value.get(key) for key in ("container", "slot", "reason", "exitCode", "signal", "startedAt", "finishedAt")}


def safe_state(value: Any) -> dict[str, Any] | None:
    if not isinstance(value, dict):
        return None
    if "terminated" in value and isinstance(value["terminated"], dict):
        term = value["terminated"]
        return {"terminated": {key: term.get(key) for key in ("reason", "exitCode", "signal", "startedAt", "finishedAt")}}
    if "waiting" in value and isinstance(value["waiting"], dict):
        waiting = value["waiting"]
        return {"waiting": {"reason": waiting.get("reason")}}
    if "running" in value and isinstance(value["running"], dict):
        return {"running": {"startedAt": value["running"].get("startedAt")}}
    return {}


def cgroup(root: Path) -> dict[str, Any]:
    value = read_json(root, "cgroup.json", {})
    return value if isinstance(value, dict) else {}


def summarize(root: Path, role: str) -> dict[str, Any]:
    manifest = read_json(root, "manifest.json", {})
    summary = read_json(root, "summary.json", {})
    pod = read_json(root, "pod.json", {})
    status = pod.get("status", {}) if isinstance(pod, dict) else {}
    statuses = all_statuses(pod)
    terminations = summary.get("termination_evidence", [])
    if not isinstance(terminations, list):
        terminations = []
    cgroup_value = cgroup(root)
    event_counts = event_reasons(root)
    warm_guard = (summary.get("warm_guard", {}) or {}) if isinstance(summary, dict) else {}
    conditions = (read_json(root, "node.json", {}).get("status", {}) or {}).get("conditions", [])
    node_conditions = {
        str(item.get("type")): str(item.get("status"))
        for item in conditions if isinstance(item, dict) and item.get("type")
    }
    observed_config = read_json(root, "config-effective.json", {}).get("observed_configmap_values", {})
    return {
        "role": role,
        "path": root.name,
        "schema": manifest.get("schema"),
        "manifest_source_commit": manifest.get("source_reference", {}).get("main_commit"),
        "label": manifest.get("label", role),
        "collected_at_utc": manifest.get("collected_at_utc"),
        "target": manifest.get("target", {}),
        "classification": (summary.get("classification", {}) or {}).get("primary_category", "unknown"),
        "classification_confidence": (summary.get("classification", {}) or {}).get("confidence", "low"),
        "phase": status.get("phase"),
        "pod_reason": status.get("reason"),
        "restart_count": sum(as_int(s.get("restartCount")) or 0 for s in statuses),
        "container_states": [
            {
                "name": s.get("name"),
                "ready": s.get("ready"),
                "restartCount": s.get("restartCount"),
                "state": safe_state(s.get("state")),
                "lastState": safe_state(s.get("lastState")),
            }
            for s in statuses
        ],
        "terminations": [safe_termination(item) for item in terminations],
        "event_reasons": event_counts,
        "node_conditions": node_conditions,
        "probes": probe_summary(pod),
        "resources": resource_limits(pod),
        "cgroup": {
            key: cgroup_value.get(key)
            for key in (
                "memory_current", "memory_max", "memory_peak", "memory_ratio",
                "memory_current_mib", "memory_max_mib", "memory_peak_mib",
                "memory_oom", "memory_oom_kill", "memory_events", "io_stat", "cpu_stat",
            )
            if key in cgroup_value
        },
        "log_signatures": log_signatures(root),
        "warm_guard": warm_guard,
        "observed_configmap_values": observed_config if isinstance(observed_config, dict) else {},
        "capabilities": capability_stats(root),
        "filesystem": filesystem_rows(root),
        "filesystem_inodes": filesystem_rows(root, "filesystem-inodes.txt"),
        "files": sorted(p.name for p in root.iterdir()) if root.exists() else [],
    }


def changed_map(left: dict[str, Any], right: dict[str, Any]) -> dict[str, dict[str, Any]]:
    keys = sorted(set(left) | set(right))
    return {key: {"normal": left.get(key), "faulty": right.get(key)}
            for key in keys if left.get(key) != right.get(key)}


def changed_value(left: Any, right: Any) -> dict[str, Any]:
    return {} if left == right else {"normal": left, "faulty": right}


def diff_evidence(normal: dict[str, Any], faulty: dict[str, Any]) -> list[dict[str, str]]:
    findings: list[dict[str, str]] = []
    category = faulty.get("classification")
    confidence = faulty.get("classification_confidence")
    if category == "oom":
        findings.append({"level": "high", "kind": "oom",
                         "text": "故障机已有 OOMKilled/cgroup/节点 OOM 证据，优先按内存路径处理；400 MB DuckDB 预算不能代表 1 GiB RSS 上限。"})
    elif category == "eviction":
        findings.append({"level": "high", "kind": "eviction",
                         "text": "故障机被判定为驱逐；检查节点 MemoryPressure/DiskPressure 与 ephemeral-storage，而不是只看 DuckDB 引擎预算。"})
    elif category == "probe_failure":
        findings.append({"level": "medium", "kind": "probe",
                         "text": "故障机有 Unhealthy 探针事件；结合 startup/liveness/readiness 的失败次数与 previous 日志确认是否为探针触发重启。"})
    elif category == "application_crash":
        findings.append({"level": "medium", "kind": "crash",
                         "text": "故障机有非零退出或应用错误证据，未满足 OOM/驱逐/探针的更强条件；继续查看 panic、配置、DuckDB/磁盘错误签名。"})
    elif category == "sigkill_or_unknown":
        findings.append({"level": "low", "kind": "sigkill",
                         "text": "故障机有 137/SIGKILL，但没有足够 OOM 证据；不能仅凭退出码认定 OOM。"})
    else:
        findings.append({"level": "low", "kind": "unknown",
                         "text": f"故障机自动分类为 {category}（置信度 {confidence}），证据不足以定因。"})

    normal_cg = normal.get("cgroup", {})
    faulty_cg = faulty.get("cgroup", {})
    ratio = as_float(faulty_cg.get("memory_ratio"))
    normal_ratio = as_float(normal_cg.get("memory_ratio"))
    if ratio is not None and normal_ratio is not None and ratio > normal_ratio + 0.1:
        findings.append({"level": "medium", "kind": "memory-delta",
                         "text": f"故障机采样内存比例 {ratio:.1%}，比正常机 {normal_ratio:.1%} 高至少 10 个百分点；这是相关性证据，不替代终止原因。"})
    if (as_int(faulty_cg.get("memory_oom_kill")) or 0) > (as_int(normal_cg.get("memory_oom_kill")) or 0):
        findings.append({"level": "high", "kind": "cgroup-oom-counter",
                         "text": "故障机 cgroup memory.events 的 oom_kill 计数高于正常机。"})
    if faulty.get("event_reasons", {}).get("Unhealthy", 0) > normal.get("event_reasons", {}).get("Unhealthy", 0):
        findings.append({"level": "medium", "kind": "unhealthy-events",
                         "text": "故障机 Unhealthy 事件多于正常机，需对照探针配置和时间线。"})
    if any(normal.get("observed_configmap_values", {}).get(k) != faulty.get("observed_configmap_values", {}).get(k)
           for k in set(normal.get("observed_configmap_values", {})) | set(faulty.get("observed_configmap_values", {}))):
        findings.append({"level": "medium", "kind": "config-drift",
                         "text": "两台机器的 live ConfigMap 观测值存在差异；Portal 持久化覆盖仍可能未知，需要分别核对有效配置。"})
    return findings


def build_report(normal: dict[str, Any], faulty: dict[str, Any]) -> dict[str, Any]:
    return {
        "schema": SCHEMA + "/comparison",
        "generated_at_utc": dt.datetime.now(dt.timezone.utc).isoformat(),
        "normal": normal,
        "faulty": faulty,
        "differences": {
            "configmap": changed_map(normal.get("observed_configmap_values", {}), faulty.get("observed_configmap_values", {})),
            "event_reasons": changed_map(normal.get("event_reasons", {}), faulty.get("event_reasons", {})),
            "log_signatures": changed_map(normal.get("log_signatures", {}), faulty.get("log_signatures", {})),
            "node_conditions": changed_map(normal.get("node_conditions", {}), faulty.get("node_conditions", {})),
            "resources": changed_map(normal.get("resources", {}), faulty.get("resources", {})),
            "probes": changed_value(normal.get("probes", []), faulty.get("probes", [])),
            "filesystem": changed_value(normal.get("filesystem", []), faulty.get("filesystem", [])),
            "filesystem_inodes": changed_value(normal.get("filesystem_inodes", []), faulty.get("filesystem_inodes", [])),
            "warm_guard": changed_value(normal.get("warm_guard", {}), faulty.get("warm_guard", {})),
            "source_commit": {"normal": normal.get("manifest_source_commit"), "faulty": faulty.get("manifest_source_commit")},
        },
        "findings": diff_evidence(normal, faulty),
        "limitations": [
            "比较只使用已脱敏结果，不会重新访问 Kubernetes。",
            "两个结果的 Pod 身份若不同，previous 日志和 cgroup 计数不能当作同一进程的连续时间序列。",
            "缺失或 unavailable 的字段保持未知，不会被推断为正常。",
            "ConfigMap 观测值不等于 Portal 持久化后的最终值，除非结果中有可访问的只读 /preaggregates 响应。",
        ],
    }


def fmt(value: Any) -> str:
    if value is None or value == "":
        return "未知"
    if isinstance(value, (dict, list)):
        return json.dumps(value, ensure_ascii=False, separators=(",", ":"))
    return str(value)


def markdown(report: dict[str, Any]) -> str:
    normal = report["normal"]
    faulty = report["faulty"]
    lines = [
        "# Analytics-site K3s 正常机 / 故障机对比",
        "",
        f"- 生成时间（UTC）：{report['generated_at_utc']}",
        f"- 正常机标签：`{normal.get('label', 'normal')}`；故障机标签：`{faulty.get('label', 'faulty')}`",
        "",
        "## 自动判因",
        "",
        "| 项目 | 正常机 | 故障机 |",
        "| --- | --- | --- |",
        f"| 分类 | `{normal.get('classification')}`（{normal.get('classification_confidence')}） | `{faulty.get('classification')}`（{faulty.get('classification_confidence')}） |",
        f"| Pod phase/reason | {fmt(normal.get('phase'))} / {fmt(normal.get('pod_reason'))} | {fmt(faulty.get('phase'))} / {fmt(faulty.get('pod_reason'))} |",
        f"| 重启次数合计 | {fmt(normal.get('restart_count'))} | {fmt(faulty.get('restart_count'))} |",
        f"| memory current/max/peak MiB | {fmt(normal.get('cgroup', {}).get('memory_current_mib'))} / {fmt(normal.get('cgroup', {}).get('memory_max_mib'))} / {fmt(normal.get('cgroup', {}).get('memory_peak_mib'))} | {fmt(faulty.get('cgroup', {}).get('memory_current_mib'))} / {fmt(faulty.get('cgroup', {}).get('memory_max_mib'))} / {fmt(faulty.get('cgroup', {}).get('memory_peak_mib'))} |",
        f"| memory ratio | {fmt(normal.get('cgroup', {}).get('memory_ratio'))} | {fmt(faulty.get('cgroup', {}).get('memory_ratio'))} |",
        f"| cgroup oom / oom_kill | {fmt(normal.get('cgroup', {}).get('memory_oom'))} / {fmt(normal.get('cgroup', {}).get('memory_oom_kill'))} | {fmt(faulty.get('cgroup', {}).get('memory_oom'))} / {fmt(faulty.get('cgroup', {}).get('memory_oom_kill'))} |",
        f"| 事件 reason | {fmt(normal.get('event_reasons'))} | {fmt(faulty.get('event_reasons'))} |",
        f"| warm guard state/reason | {fmt((normal.get('warm_guard', {}).get('current') or {}).get('state'))} / {fmt((normal.get('warm_guard', {}).get('current') or {}).get('reason'))} | {fmt((faulty.get('warm_guard', {}).get('current') or {}).get('state'))} / {fmt((faulty.get('warm_guard', {}).get('current') or {}).get('reason'))} |",
        "",
        "## 需要关注的差异",
        "",
    ]
    findings = report.get("findings", [])
    if findings:
        for item in findings:
            lines.append(f"- **{item.get('level', 'info')} / {item.get('kind', 'finding')}**：{item.get('text', '')}")
    else:
        lines.append("- 没有形成自动差异结论；请查看 `comparison.json` 中的原始证据字段。")
    lines += ["", "## 配置差异", ""]
    config_diff = report.get("differences", {}).get("configmap", {})
    if config_diff:
        lines += ["| 键 | 正常机 | 故障机 |", "| --- | --- | --- |"]
        for key, value in config_diff.items():
            lines.append(f"| `{key}` | `{fmt(value.get('normal'))}` | `{fmt(value.get('faulty'))}` |")
    else:
        lines.append("未发现 live ConfigMap 观测值差异，或两侧均未采集到配置值。")
    lines += ["", "## 临时盘与预热守护", ""]
    lines.append(f"- 正常机 filesystem 字节：`{fmt(normal.get('filesystem'))}`")
    lines.append(f"- 故障机 filesystem 字节：`{fmt(faulty.get('filesystem'))}`")
    lines.append(f"- 正常机 filesystem inode：`{fmt(normal.get('filesystem_inodes'))}`")
    lines.append(f"- 故障机 filesystem inode：`{fmt(faulty.get('filesystem_inodes'))}`")
    lines.append(f"- warm guard 差异：`{fmt(report.get('differences', {}).get('warm_guard'))}`")
    lines += ["", "## 限制", ""]
    lines.extend(f"- {item}" for item in report.get("limitations", []))
    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("normal", help="正常机结果目录或 tar.gz")
    parser.add_argument("faulty", help="故障机结果目录或 tar.gz")
    parser.add_argument("--json-out", type=Path, help="写入完整 comparison.json")
    parser.add_argument("--markdown-out", type=Path, help="写入 Markdown 对比报告")
    args = parser.parse_args()
    try:
        with materialize(args.normal) as normal_root, materialize(args.faulty) as faulty_root:
            report = build_report(summarize(normal_root, "normal"), summarize(faulty_root, "faulty"))
    except (OSError, ValueError, tarfile.TarError) as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 2
    rendered = markdown(report)
    if args.json_out:
        args.json_out.parent.mkdir(parents=True, exist_ok=True)
        args.json_out.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    if args.markdown_out:
        args.markdown_out.parent.mkdir(parents=True, exist_ok=True)
        args.markdown_out.write_text(rendered, encoding="utf-8")
    if not args.markdown_out:
        sys.stdout.write(rendered)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
