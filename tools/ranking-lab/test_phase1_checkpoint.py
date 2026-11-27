import json
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest
from phase3_incremental import IncrementalEngine, Query, fixture_rounds
from phase3_real import save_state, load_state

class CheckpointTest(unittest.TestCase):
    def initial(self,root):
        engine=IncrementalEngine()
        rounds=fixture_rounds()
        query=Query(0,2_000_000_000)
        self.assertEqual(engine.sync(rounds[0],1_700_100_000,query)["status"],"PASS")
        save_state(engine,root)
        return engine,rounds,query

    def test_actual_process_exit_before_pointer_and_resume(self):
        with tempfile.TemporaryDirectory() as directory:
            root=pathlib.Path(directory)
            engine,rounds,query=self.initial(root)
            previous=(root/"state.json").read_bytes()
            script="""
import os, pathlib, sys
from phase3_incremental import Query, fixture_rounds
from phase3_real import load_state, save_state
root=pathlib.Path(sys.argv[1])
engine=load_state(root,300)
result=engine.sync(fixture_rounds()[2],1700100000,Query(0,2000000000))
assert result["status"]=="PASS"
save_state(engine,root,before_publish=lambda: os._exit(77))
"""
            child=subprocess.run([sys.executable,"-c",script,str(root)],cwd=pathlib.Path(__file__).resolve().parent,timeout=20)
            self.assertEqual(child.returncode,77)
            self.assertEqual((root/"state.json").read_bytes(),previous)
            resumed=load_state(root,300)
            self.assertEqual(resumed.active_snapshot["snapshot_id"],engine.active_snapshot["snapshot_id"])
            self.assertEqual(resumed.watermark,engine.watermark)
            self.assertEqual(resumed.sync(rounds[2],1_700_100_000,query)["status"],"PASS")
            save_state(resumed,root)
            self.assertEqual(load_state(root,300).active_snapshot["snapshot_id"],resumed.active_snapshot["snapshot_id"])
            self.assertEqual(len(list((root/"generations").glob("*.jsonl"))),3)

    def test_corrupt_active_data_is_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            root=pathlib.Path(directory)
            self.initial(root)
            meta=json.loads((root/"state.json").read_text())
            (root/"generations"/meta["generation"]).write_text("corrupt")
            with self.assertRaisesRegex(ValueError,"checksum"):
                load_state(root,300)

    def test_legacy_state_never_silently_resumes(self):
        with tempfile.TemporaryDirectory() as directory:
            root=pathlib.Path(directory)
            (root/"state.json").write_text('{"schema_version":1}')
            with self.assertRaisesRegex(ValueError,"legacy"):
                load_state(root,300)
