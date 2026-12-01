import json
import tempfile
import unittest
from pathlib import Path

from phase3_h3 import Query, manifest_snapshot_id, synthetic_events, verify_h3, write_report


class Phase3H3Test(unittest.TestCase):
    def test_card_and_five_rankings_share_snapshot_and_window(self):
        events = synthetic_events()
        report = verify_h3(events, manifest_snapshot_id(None, events), Query(1_699_999_000, 1_700_100_000))
        self.assertEqual(report["status"], "PASS")
        self.assertTrue(report["evidence"]["shared_snapshot"])
        self.assertTrue(report["evidence"]["same_window_for_card_and_rankings"])
        self.assertEqual(report["evidence"]["five_scopes"], ["channel", "group", "model", "token", "user"])
        self.assertEqual(report["cache"]["window_builds"], 4)

    def test_permission_and_rule_versions_do_not_collide(self):
        events = synthetic_events()
        report = verify_h3(events, manifest_snapshot_id(None, events), Query(1_699_999_000, 1_700_100_000))
        bundles = report["bundles"]
        self.assertNotEqual(bundles[0]["window_key"], bundles[2]["window_key"])
        self.assertNotEqual(bundles[0]["window_key"], bundles[3]["window_key"])
        self.assertTrue(report["evidence"]["permission_key_isolated"])
        self.assertTrue(report["evidence"]["statistics_rule_key_isolated"])
        self.assertTrue(report["evidence"]["authorization_key_isolated"])

    def test_report_writes_json_and_markdown(self):
        events = synthetic_events()
        report = verify_h3(events, manifest_snapshot_id(None, events), Query(1_699_999_000, 1_700_100_000))
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "h3-report.json"
            write_report(report, output)
            self.assertEqual(json.loads(output.read_text())["status"], "PASS")
            self.assertIn("Phase 3 H3", output.with_suffix(".md").read_text())


if __name__ == "__main__":
    unittest.main()
