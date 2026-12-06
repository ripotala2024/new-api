from pathlib import Path
import sqlite3
import unittest


PREFLIGHT = Path(__file__).with_name("upstream-channel-type-59-preflight.sql")


class UpstreamChannelType59PreflightTest(unittest.TestCase):
    def run_preflight(self, channels, tasks):
        with sqlite3.connect(":memory:") as db:
            db.execute("CREATE TABLE channels (id INTEGER, type INTEGER, status INTEGER)")
            db.execute("CREATE TABLE tasks (platform TEXT, channel_id INTEGER, status TEXT)")
            db.executemany("INSERT INTO channels VALUES (?, ?, ?)", channels)
            db.executemany("INSERT INTO tasks VALUES (?, ?, ?)", tasks)
            db.execute("PRAGMA query_only = ON")
            statements = (statement.strip() for statement in PREFLIGHT.read_text().split(";"))
            return [db.execute(statement).fetchall() for statement in statements if statement]

    def test_ignores_unrelated_channels_and_tasks(self):
        self.assertEqual(
            self.run_preflight([(1, 48, 1)], [("48", 1, "IN_PROGRESS")]),
            [[("CLEAR_LEGACY_TYPE_59",)], [], []],
        )

    def test_disabled_legacy_channel_blocks_upgrade(self):
        self.assertEqual(
            self.run_preflight([(1, 59, 2), (2, 48, 1)], []),
            [[("BLOCKED_LEGACY_TYPE_59",)], [(1, 2)], []],
        )

    def test_unfinished_legacy_task_blocks_after_channel_removal(self):
        for status in ("IN_PROGRESS", "UNKNOWN", "", None):
            with self.subTest(status=status):
                self.assertEqual(
                    self.run_preflight([], [("59", 1, status)]),
                    [[("BLOCKED_LEGACY_TYPE_59",)], [], [(1, status, 1)]],
                )

    def test_terminal_legacy_tasks_require_archive_validation(self):
        self.assertEqual(
            self.run_preflight([], [("59", 1, "SUCCESS"), ("59", 1, "FAILURE"), ("59", 1, "SUCCESS")]),
            [[("VERIFY_LEGACY_TASK_ARCHIVE",)], [], [(1, "FAILURE", 1), (1, "SUCCESS", 2)]],
        )


if __name__ == "__main__":
    unittest.main()
