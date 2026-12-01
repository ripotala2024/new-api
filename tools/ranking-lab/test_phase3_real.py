from __future__ import annotations

import argparse
import json
import pathlib
import tempfile
import unittest

import phase3_real
from phase3_incremental import fixture_rounds


class Phase3RealTest(unittest.TestCase):
    def test_pg_comparison_sums_five_independent_queries(self) -> None:
        benchmark = {
            "variants": {
                "a": {"batch": {"hot_summary": {"median_ms": 100.0}}},
            }
        }
        reference = {
            "scopes": {
                scope: {"Execution Time": 1800.0 + index}
                for index, scope in enumerate(("user", "token", "group", "model", "channel"))
            }
        }
        report = phase3_real.compare_pg(benchmark, reference)
        self.assertEqual(report["status"], "available")
        self.assertEqual(report["postgres_five_query_total_ms"], 9010.0)
        self.assertEqual(report["pg_over_duckdb_speedup"], 90.1)

    def test_incremental_rounds_persist_and_resume(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            root_path = pathlib.Path(root)
            rounds = []
            for number, rows in enumerate(fixture_rounds(), 1):
                path = root_path / f"round-{number}.json"
                path.write_text(json.dumps(rows), encoding="utf-8")
                rounds.append(str(path))
            first = argparse.Namespace(
                rounds=rounds[:2],
                state_dir=str(root_path / "state"),
                output=str(root_path / "first.json"),
                start=None,
                end=None,
                interval_seconds=120,
                correction_window_seconds=300,
                as_of_start=None,
                interrupt_round=2,
                stop_on_interrupt=True,
                fail_round=0,
                permission_scope="all",
                authorization_version="auth-v1",
                statistics_rule_version="ranking-v1",
                temp_directory=None,
            )
            report = phase3_real.run_incremental(first)
            self.assertEqual(report["status"], "PASS")
            self.assertEqual(report["rounds"][-1]["status"], "INTERRUPTED")
            state = pathlib.Path(first.state_dir)
            active_before = report["rounds"][0]["active_snapshot_id"]
            self.assertEqual(report["active_snapshot_id"], active_before)
            self.assertTrue((state / "state.json").is_file())

            second = argparse.Namespace(**vars(first))
            second.rounds = rounds[1:]
            second.output = str(root_path / "second.json")
            second.interrupt_round = 0
            second.stop_on_interrupt = False
            resumed = phase3_real.run_incremental(second)
            self.assertEqual(resumed["status"], "PASS")
            self.assertEqual(resumed["rounds"][0]["status"], "PASS")
            self.assertGreaterEqual(resumed["rounds"][0]["idempotent_duplicates"], 1)

    def test_failed_refresh_retains_old_snapshot_and_reports_metrics(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            root_path = pathlib.Path(root)
            rounds = []
            for number, rows in enumerate(fixture_rounds()[:2], 1):
                path = root_path / f"round-{number}.json"
                path.write_text(json.dumps(rows), encoding="utf-8")
                rounds.append(str(path))
            args = argparse.Namespace(
                rounds=rounds,
                state_dir=str(root_path / "state"),
                output=str(root_path / "report.json"),
                start=None,
                end=None,
                interval_seconds=60,
                correction_window_seconds=300,
                as_of_start=None,
                interrupt_round=0,
                stop_on_interrupt=False,
                fail_round=2,
                permission_scope="all",
                authorization_version="auth-v1",
                statistics_rule_version="ranking-v1",
                temp_directory=str(root_path / "spill"),
            )
            report = phase3_real.run_incremental(args)
            failed = report["rounds"][1]
            self.assertEqual(failed["status"], "FAILED")
            self.assertEqual(failed["publish_status"], "OLD_SNAPSHOT_RETAINED")
            self.assertEqual(failed["active_snapshot_id"], report["rounds"][0]["active_snapshot_id"])
            self.assertEqual(failed["old_snapshot_query_status"], "PASS")
            self.assertIn("rss_bytes", failed["metrics_after"])

    def test_matrix_missing_case_is_not_run(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            output = pathlib.Path(root) / "matrix.json"
            args = argparse.Namespace(
                case=["7d=/missing/7d"],
                require="7d,30d,8m",
                output=str(output),
                start=None,
                end=None,
                scope="all",
                variants="a,f",
                cold_runs=1,
                hot_runs=1,
                threads=1,
                memory_limit=None,
                temp_directory=None,
                pg_reference=None,
                skip_profile=True,
            )
            report = phase3_real.run_matrix(args)
            self.assertEqual(report["status"], "NOT_RUN")
            self.assertEqual(report["missing"], ["30d", "8m"])
            self.assertEqual(report["cases"]["7d"]["status"], "NOT_RUN")

    def test_scale_rejects_one_day_snapshot_for_seven_day_label(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            root_path = pathlib.Path(root)
            snapshot = root_path / "snapshot"
            snapshot.mkdir()
            (snapshot / "manifest.json").write_text(
                json.dumps({"row_count": 44299, "report_start": 1700000000, "report_end": 1700086399}),
                encoding="utf-8",
            )
            args = argparse.Namespace(
                label="7d",
                snapshot=str(snapshot),
                start=None,
                end=None,
                scope="all",
                variants="a,f",
                cold_runs=1,
                hot_runs=1,
                threads=1,
                memory_limit=None,
                temp_directory=None,
                pg_reference=None,
                skip_profile=True,
                output=str(root_path / "scale.json"),
            )
            report = phase3_real.run_scale(args)
            self.assertEqual(report["status"], "NOT_RUN")
            self.assertEqual(report["coverage"]["status"], "insufficient")


if __name__ == "__main__":
    unittest.main()
