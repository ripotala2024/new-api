import json
import pathlib
import sys
import tempfile
import unittest
from phase1_scale_gate import assignments, check_reconcile, io_delta, main
from phase3_real import run_with_metrics, scale_markdown

class ScaleGateTest(unittest.TestCase):
    def test_duplicate_labels_rejected(self):
        with self.assertRaises(ValueError):
            assignments(["7d=a","7d=b"])

    def test_no_inputs_are_not_run(self):
        with tempfile.TemporaryDirectory() as root:
            output=pathlib.Path(root)/"report.json"
            self.assertEqual(main(["--output",str(output)]),2)
            report=json.loads(output.read_text())
            self.assertEqual(report["status"],"NOT_RUN")
            self.assertEqual(set(report["cases"]),{"7d","30d","8m"})

    def test_io_counter_delta(self):
        r=io_delta("8:0 rbytes=100 wbytes=300 rios=1 wios=3","8:0 rbytes=500 wbytes=700 rios=2 wios=4",2)
        self.assertEqual(r["devices"]["8:0"]["mean_read_write_bytes_per_sec"],400)
        self.assertEqual(r["devices"]["8:0"]["mean_read_write_iops"],1)
        self.assertEqual(io_delta("8:0 rbytes=100","8:0 rbytes=0",1)["status"],"COUNTER_RESET")

    def test_reconciliation_requires_same_snapshot_and_all_scopes(self):
        with tempfile.TemporaryDirectory() as root:
            p=pathlib.Path(root)/"r.json"
            fingerprint={"raw_sha256":"hash","start":0,"end":1}
            p.write_text(json.dumps({"business_difference_count":0}))
            self.assertEqual(check_reconcile(p,fingerprint)["status"],"UNBOUND")
            report={"business_difference_count":0,"ordering_difference_count":0,"scopes":[{"scope":scope,"business_difference_count":0,"ordering_difference_count":0} for scope in ("user","token","group","model","channel")]}
            p.write_text(json.dumps({**fingerprint,"reconcile":report}))
            self.assertEqual(check_reconcile(p,fingerprint)["status"],"ZERO_DIFF")

    def test_child_output_exceeding_pipe_buffer_does_not_deadlock(self):
        report=run_with_metrics([sys.executable,"-c","print('x'*200000)"],None,timeout_seconds=5)
        self.assertEqual(report["returncode"],0)
        self.assertFalse(report["timed_out"])
        self.assertEqual(len(report["stdout"]),12000)

    def test_child_timeout(self):
        report=run_with_metrics([sys.executable,"-c","import time; time.sleep(10)"],None,timeout_seconds=1)
        self.assertTrue(report["timed_out"])
        self.assertNotEqual(report["returncode"],0)

    def test_unobserved_rss_and_empty_io_do_not_imply_zero(self):
        self.assertIn("RSS peak: not observed",scale_markdown({"process_metrics":{"rss_peak_bytes":None}}))
        self.assertEqual(io_delta("","",1)["status"],"UNAVAILABLE")
