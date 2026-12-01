#!/usr/bin/env python3
"""Regression tests for the offline mirror compatibility launchers.

The first version of the mirror bundle embedded ``runpy`` in ``python -I -c``
from shell.  A missing code argument then made ``runpy`` attempt to open the
literal path ``/-c``.  These tests execute the real entry points from a
different working directory, which catches both that argument shift and
launchers that accidentally rely on the current directory or PYTHONPATH.
"""

from __future__ import annotations

import json
import os
import pathlib
import subprocess
import tempfile
import unittest


ROOT = pathlib.Path(__file__).resolve().parent
RUN = ROOT / "run.sh"
RUN_PHASE3 = ROOT / "run-phase3.sh"
VALIDATE = ROOT / "validate.py"


class WrapperEntrypointTests(unittest.TestCase):
    def run_entrypoint(self, script: pathlib.Path, *args: str) -> subprocess.CompletedProcess[str]:
        # Deliberately use a temporary cwd.  The wrappers must derive all
        # module paths from their own location, including under ``python -I``.
        with tempfile.TemporaryDirectory() as cwd:
            return subprocess.run(
                [str(script), *args],
                cwd=cwd,
                env={"PATH": os.environ.get("PATH", "")},
                text=True,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                check=False,
            )

    def assert_no_c_path_error(self, result: subprocess.CompletedProcess[str]) -> None:
        self.assertNotIn("/-c", result.stdout + result.stderr)
        self.assertNotIn("FileNotFoundError", result.stdout + result.stderr)

    def test_run_help_is_first_invocation_safe(self) -> None:
        result = self.run_entrypoint(RUN, "--help")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("phase3-fixture", result.stdout)
        self.assert_no_c_path_error(result)

    def test_validate_help_is_first_invocation_safe(self) -> None:
        result = self.run_entrypoint(VALIDATE, "--help")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("g1-g2", result.stdout)
        self.assert_no_c_path_error(result)

    def test_run_phase3_help_is_first_invocation_safe(self) -> None:
        result = self.run_entrypoint(RUN_PHASE3, "--help")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("Phase 3", result.stdout)
        self.assert_no_c_path_error(result)

    def test_g1_g2_dispatch_writes_pass_report_on_first_call(self) -> None:
        with tempfile.TemporaryDirectory() as cwd:
            output = pathlib.Path(cwd) / "g-report.json"
            result = subprocess.run(
                [str(RUN), "g1-g2", "--output", str(output)],
                cwd=cwd,
                env={"PATH": os.environ.get("PATH", "")},
                text=True,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                check=False,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assert_no_c_path_error(result)
            self.assertTrue(output.is_file())
            report = json.loads(output.read_text(encoding="utf-8"))
            self.assertEqual(report["status"], "PASS")


if __name__ == "__main__":
    unittest.main()
