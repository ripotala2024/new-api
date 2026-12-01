import json
import tempfile
import unittest
from pathlib import Path

from phase3_gg import (
    FIXTURE_DAY_END,
    FIXTURE_DAY_START,
    SCOPES,
    aggregate_events,
    build_daily_rollups,
    merge_daily_rollups,
    shared_window_grouping_sets,
    synthetic_events,
    verify,
    write_report,
)


class Phase3GGTest(unittest.TestCase):
    def setUp(self):
        self.events = synthetic_events()
        self.start = FIXTURE_DAY_START
        self.end = FIXTURE_DAY_END

    def test_g1_shared_window_emits_all_scopes_and_matches_reference(self):
        shared, stats = shared_window_grouping_sets(self.events, self.start, self.end)
        reference = aggregate_events(self.events, self.start, self.end)
        self.assertEqual(set(shared), set(SCOPES))
        self.assertEqual(shared, reference)
        self.assertEqual(stats["window_scan_passes"], 1)
        self.assertEqual(stats["dimension_passes"], 1)

    def test_g2_rollup_merges_cross_day_request_exactly(self):
        additive, states = build_daily_rollups(self.events)
        merged = merge_daily_rollups(additive, states, self.start, self.end)
        full = aggregate_events(self.events, self.start, self.end)
        self.assertEqual(merged, full)
        # The cross-day request is counted as one request and its error is a retry success.
        alice = next(row for row in merged["user"] if row["user"] == "alice")
        self.assertEqual(alice["request_count"], 1)
        self.assertEqual(alice["retry_success_count"], 1)
        self.assertEqual(alice["retry_success_request_count"], 1)

    def test_missing_ids_and_sites_are_separate(self):
        report = verify(self.events, self.start, self.end)
        self.assertEqual(report["status"], "PASS")
        carol = next(row for row in report and aggregate_events(self.events, self.start, self.end)["user"] if row["user"] == "carol")
        self.assertEqual(carol["direct_error_count"], 2)
        dave = next(row for row in aggregate_events(self.events, self.start, self.end)["user"] if row["user"] == "dave")
        self.assertEqual(dave["request_count"], 1)

    def test_partial_boundary_is_not_claimed_as_exact_daily_rollup(self):
        report = verify(self.events, self.start + 60, self.end)
        self.assertEqual(report["status"], "FAIL")
        self.assertFalse(report["query"]["complete_natural_days"])
        self.assertEqual(report["g2"]["differences"][0]["kind"], "partial-natural-day")

    def test_report_is_reproducible_artifact(self):
        report = verify(self.events, self.start, self.end)
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "g-report.json"
            write_report(report, output)
            loaded = json.loads(output.read_text(encoding="utf-8"))
            self.assertEqual(loaded["status"], "PASS")
            self.assertIn("GROUPING SETS", output.with_suffix(".md").read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
