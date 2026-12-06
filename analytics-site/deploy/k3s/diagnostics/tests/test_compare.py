import json
import pathlib
import subprocess
import sys
import tempfile
import unittest


ROOT = pathlib.Path(__file__).parents[1]


def write_result(root: pathlib.Path, label: str, category: str, memory_ratio: float, restarts: int):
    root.mkdir()
    (root / "manifest.json").write_text(json.dumps({
        "schema": "analytics-site-k3s-diagnostic/v1", "label": label,
        "source_reference": {"main_commit": "fee4a8f9d5c605afbd078f216b63ad09cb9012e1"},
        "capabilities": [],
    }))
    (root / "summary.json").write_text(json.dumps({
        "classification": {"primary_category": category, "confidence": "high"},
        "termination_evidence": [{"container": "analytics", "slot": "lastState", "reason": "OOMKilled",
                                   "exitCode": 137, "message": "secret should not reach comparison"}],
        "log_signatures": {"panic": 1}, "warm_guard": {"available": True, "current": {
            "state": "critical", "reason": "memory", "memory_ratio": memory_ratio}},
    }))
    (root / "pod.json").write_text(json.dumps({
        "status": {"phase": "Running", "containerStatuses": [{"name": "analytics", "restartCount": restarts,
            "state": {"waiting": {"reason": "CrashLoopBackOff"}}, "lastState": {"terminated": {
                "reason": "OOMKilled", "exitCode": 137, "message": "secret"}}}]},
        "spec": {"containers": [{"name": "analytics", "resources": {"limits": {"memory": "1Gi"}},
            "livenessProbe": {"httpGet": {"path": "/healthz", "httpHeaders": [{"name": "Authorization", "value": "secret"}]}}}]},
    }))
    (root / "node.json").write_text(json.dumps({"status": {"conditions": []}}))
    (root / "config-effective.json").write_text(json.dumps({"observed_configmap_values": {"ANALYTICS_DUCKDB_MEMORY_MB": "400"}}))
    (root / "cgroup.json").write_text(json.dumps({"memory_ratio": memory_ratio, "memory_current_mib": 900,
                                                   "memory_max_mib": 1024, "memory_oom": 0, "memory_oom_kill": 0}))
    (root / "pod-events.json").write_text(json.dumps({"items": []}))
    (root / "node-events.json").write_text(json.dumps({"items": []}))
    (root / "filesystem.txt").write_text("Filesystem 1024-blocks Used Available Capacity Mounted on\noverlay 10 9 1 90% /\n")
    (root / "capability-matrix.tsv").write_text("")


class CompareTests(unittest.TestCase):
    def test_comparison_is_safe_and_contains_resource_delta(self):
        with tempfile.TemporaryDirectory() as tmp:
            normal = pathlib.Path(tmp) / "normal"
            faulty = pathlib.Path(tmp) / "faulty"
            write_result(normal, "normal", "unknown", 0.40, 0)
            write_result(faulty, "faulty", "oom", 0.90, 3)
            output = subprocess.check_output([
                sys.executable, str(ROOT / "bin/compare-results.py"), str(normal), str(faulty),
                "--json-out", str(pathlib.Path(tmp) / "comparison.json")], text=True)
            report = json.loads((pathlib.Path(tmp) / "comparison.json").read_text())
            self.assertIn("OOM", output)
            self.assertEqual(report["faulty"]["classification"], "oom")
            self.assertEqual(report["differences"]["warm_guard"]["faulty"]["current"]["state"], "critical")
            self.assertNotIn("secret should not reach comparison", json.dumps(report))
            self.assertNotIn("Authorization", json.dumps(report))


if __name__ == "__main__":
    unittest.main()
