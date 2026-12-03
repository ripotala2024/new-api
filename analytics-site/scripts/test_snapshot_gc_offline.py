import fcntl
import json
import os
from pathlib import Path
import tempfile
import time
import unittest

import snapshot_gc_offline as gc


def sid(n):
    return "mirror-%019d" % (1700000000000000000 + n)


class SnapshotGCTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name).resolve()
        for d in ("manifests", "immutable"):
            (self.root / d).mkdir()
        for name, value in (("MODE", "mirror"), ("SOURCE_IDENTITY", "a" * 64),
                            ("WRITER.lock", ""), ("CURRENT", sid(10))):
            (self.root / name).write_text(value)
        self.shared = self.parquet(1, "common", "shared.parquet")
        self.dead = self.parquet(1, "rank-state", "state.parquet")
        self.orphan = self.parquet(0, "overview-state", "orphan.parquet")
        self.link = self.parquet(2, "common", "link.parquet", self.shared)
        for n in range(1, 11):
            paths = [self.shared]
            if n == 1:
                paths.append(self.dead)
            if n == 2:
                paths.append(self.link)
            self.manifest(n, paths)
        self.future = time.time() + gc.GRACE + 10

    def parquet(self, n, kind, name, link=None):
        p = self.root / "immutable" / sid(n) / kind / "2026-12-02" / name
        p.parent.mkdir(parents=True, exist_ok=True)
        if link:
            os.link(self.root / link, p)
        else:
            p.write_bytes(b"fixture" * 1024)
        return p.relative_to(self.root).as_posix()

    def manifest(self, n, paths, **extra):
        m = {"ID": sid(n), "Parent": sid(n-1) if n > 1 else "",
             "SchemaVersion": 1, "RuleVersion": gc.RULE, "Timezone": "Asia/Shanghai",
             "sequence": int(sid(n)[7:]), "generated_at": 1700000000,
             "progress": {}, "Files": [{"Path": p, "SHA256": "a"*64, "Rows": 1}
                                      for p in paths]}
        m.update(extra)
        (self.root / "manifests" / (sid(n) + ".json")).write_text(json.dumps(m))

    def test_expired_manifest_shared_orphan_hardlink(self):
        gc.validate_root(self.root, self.root)
        report, payload = gc.plan(self.root, self.future)
        self.assertEqual(report["retained_manifests"], 8)
        self.assertEqual(set(payload["parquet"]), {self.dead, self.orphan, self.link})
        self.assertNotIn(self.shared, payload["parquet"])
        expected = sum((self.root / p).stat().st_blocks * 512
                       for p in [self.dead, self.orphan, *payload["manifests"]])
        self.assertEqual(report["estimated_reclaim_allocated_bytes"], expected)
        with self.assertRaises(ValueError):
            gc.execute(self.root, report, payload, sid(10), "wrong")
        self.assertTrue((self.root / self.dead).exists())
        gc.execute(self.root, report, payload, sid(10), report["plan_sha256"])
        self.assertTrue((self.root / self.shared).exists())
        self.assertFalse((self.root / self.dead).exists())
        self.assertFalse((self.root / self.orphan).exists())
        self.assertFalse((self.root / self.link).exists())
        self.assertEqual(gc.read_current(self.root), sid(10))
        again, _ = gc.plan(self.root, self.future)
        self.assertEqual(again["unreferenced_parquet"], 0)
        self.assertEqual(again["expired_manifests"], 0)

    def test_grace_keeps_recent_files_and_manifests(self):
        report, _ = gc.plan(self.root)
        self.assertEqual(report["retained_manifests"], 10)
        self.assertEqual(report["unreferenced_parquet"], 0)

    def test_missing_protected_file_aborts(self):
        (self.root / self.shared).unlink()
        with self.assertRaises(OSError):
            gc.plan(self.root, self.future)

    def test_corrupt_protected_manifest_aborts(self):
        (self.root / "manifests" / (sid(10) + ".json")).write_text("{")
        with self.assertRaises(ValueError):
            gc.plan(self.root, self.future)

    def test_symlink_or_unknown_manifest_aborts(self):
        p = self.root / "immutable" / "unsafe"
        p.symlink_to(self.root, target_is_directory=True)
        with self.assertRaises(ValueError):
            gc.plan(self.root, self.future)
        p.unlink()
        (self.root / "manifests" / "foreign.json").write_text("{}")
        with self.assertRaises(ValueError):
            gc.plan(self.root, self.future)

    def test_lock_and_pending_restore(self):
        with (self.root / "WRITER.lock").open("r+") as f:
            fcntl.flock(f, fcntl.LOCK_EX | fcntl.LOCK_NB)
            with self.assertRaises(BlockingIOError):
                with gc.locked(self.root):
                    pass
        (self.root / "PROMOTE_DATA_ROOT.json").write_text("{}")
        with self.assertRaises(ValueError):
            gc.validate_root(self.root, self.root)

    def test_bulk_checkpoint_refuses(self):
        self.manifest(10, [self.shared], bulk_checkpoint={"id": "active"})
        with self.assertRaises(ValueError):
            gc.plan(self.root, self.future)

    def test_candidate_changed_refuses_before_deletion(self):
        report, payload = gc.plan(self.root, self.future)
        (self.root / self.dead).write_bytes(b"changed")
        with self.assertRaises(ValueError):
            gc.execute(self.root, report, payload, sid(10), report["plan_sha256"])
        self.assertTrue((self.root / "manifests" / (sid(1) + ".json")).exists())

    def test_conflicting_immutable_signature_aborts(self):
        p = self.root / "manifests" / (sid(9) + ".json")
        m = json.loads(p.read_text())
        m["Files"][0]["SHA256"] = "b"*64
        p.write_text(json.dumps(m))
        with self.assertRaises(ValueError):
            gc.plan(self.root, self.future)

    def test_restore_floor_and_missing_parent_safe(self):
        self.manifest(10, [self.shared], Parent=sid(11))
        with self.assertRaises(ValueError):
            gc.plan(self.root, self.future)
        self.manifest(10, [self.shared], Parent=sid(9))
        (self.root / "manifests" / (sid(9) + ".json")).unlink()
        report, payload = gc.plan(self.root, self.future)
        self.assertNotIn(self.shared, payload["parquet"])
        self.assertEqual(report["retained_manifests"], 1)


if __name__ == "__main__":
    unittest.main()
