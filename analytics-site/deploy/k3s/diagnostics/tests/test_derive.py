import json
import pathlib
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).parents[1] / "lib"))
import derive  # noqa: E402


class DeriveTests(unittest.TestCase):
    def test_cgroup_mapping_and_exit_137_is_not_oom(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "cgroup").mkdir()
            (root / "cgroup/_sys_fs_cgroup_memory.current.txt").write_text("900\n")
            (root / "cgroup/_sys_fs_cgroup_memory.max.txt").write_text("1000\n")
            (root / "cgroup/_sys_fs_cgroup_memory.events.txt").write_text("oom 0\noom_kill 0\n")
            pod = {"status": {"phase": "Failed", "containerStatuses": [{"name": "analytics",
                    "lastState": {"terminated": {"reason": "", "exitCode": 137, "signal": 9}}}]}}
            (root / "pod.json").write_text(json.dumps(pod))
            (root / "pod-events.json").write_text(json.dumps({"items": []}))
            (root / "node-events.json").write_text(json.dumps({"items": []}))
            value = derive.cgroup_summary(root)
            self.assertEqual(value["memory_current"], 900)
            self.assertEqual(value["memory_max"], 1000)
            result = derive.classify(root, pod)
            self.assertEqual(result["primary_category"], "sigkill_or_unknown")


if __name__ == "__main__":
    unittest.main()
