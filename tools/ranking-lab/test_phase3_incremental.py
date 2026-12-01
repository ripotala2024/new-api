import json
import tempfile
import unittest
from pathlib import Path

from phase3_incremental import Query, _derive_range, run_all, run_h1, run_h2, synthetic_events, write_report


class Phase3IncrementalTest(unittest.TestCase):
    def _query(self):
        events = synthetic_events()
        start, end = _derive_range(events)
        return Query(start, end)

    def test_h1_matches_full_rebuild_and_preserves_old_snapshot_on_failure(self):
        events = synthetic_events()
        report = run_h1(events, self._query(), interval_seconds=120, correction_window_seconds=300)
        self.assertEqual(report["status"], "PASS")
        self.assertEqual(len(report["rounds"]), 4)
        self.assertTrue(all(item["reconcile"]["status"] == "PASS" for item in report["rounds"]))
        self.assertTrue(report["atomic_old_snapshot_retained"])
        self.assertTrue(any(item["idempotent_duplicates"] > 0 for item in report["rounds"]))
        self.assertTrue(any(item["changed_rows"] > 0 for item in report["rounds"]))
        self.assertTrue(any(item["correction_rows"] > 0 for item in report["rounds"]))
        self.assertTrue(any(item["late_rows"] > 0 for item in report["rounds"]))

    def test_h2_prewarms_singleflight_and_falls_back(self):
        report = run_h2(synthetic_events(), self._query())
        self.assertEqual(report["status"], "PASS")
        self.assertEqual(report["singleflight"]["modes"], ["owner", "waiter"])
        self.assertTrue(report["failure_fallback"]["old_version_retained"])
        self.assertGreaterEqual(report["cache"]["invalidated_old_entries"], 1)

    def test_combined_report_and_markdown_are_reproducible(self):
        events = synthetic_events()
        report = run_all(events, self._query(), interval_seconds=60, correction_window_seconds=300)
        self.assertEqual(report["status"], "PASS")
        self.assertEqual(report["checks"], {"G1": "PASS", "G2": "PASS", "H1": "PASS", "H2": "PASS", "H3": "PASS"})
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "phase3-report.json"
            write_report(report, output)
            self.assertEqual(json.loads(output.read_text())["status"], "PASS")
            self.assertIn("可复现命令", output.with_suffix(".md").read_text())


if __name__ == "__main__":
    unittest.main()
