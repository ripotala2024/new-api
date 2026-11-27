import pathlib
import tempfile
import unittest
from phase1_low_resource import probe

class ResourceEvidenceTest(unittest.TestCase):
    def test_missing_limits_are_not_attested(self):
        with tempfile.TemporaryDirectory() as temp:
            self.assertEqual(probe(pathlib.Path(temp))["status"],"NOT_ATTESTED")
    def test_combined_limit(self):
        with tempfile.TemporaryDirectory() as temp:
            root=pathlib.Path(temp)
            (root/"cpu.max").write_text("100000 100000")
            (root/"memory.max").write_text(str(1024**3))
            (root/"io.max").write_text("8:0 rbps=2000000 wbps=2000000 riops=max wiops=max\n8:1 rbps=4000000 wbps=4000000")
            r=probe(root)
            self.assertEqual(r["status"],"RESOURCE_LIMITS_OBSERVED")
            self.assertEqual(r["hard_limit_status"],"CONFIGURED_UNMAPPED")
            self.assertTrue(r["io_max"][0]["within_default_budget"])
            self.assertFalse(r["io_max"][1]["within_default_budget"])
            (root/"memory.max").write_text("max")
            self.assertEqual(probe(root)["status"],"NOT_ATTESTED")
