from pathlib import Path
import os
import sqlite3
import subprocess
import unittest


PREFLIGHT = Path(__file__).with_name("upstream-channel-type-59-preflight.sql").read_text()
CONTAINER_CLIENTS = {
    "postgres": (
        "PREFLIGHT_POSTGRES_CONTAINER",
        'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -X -qAt -F "$(printf \'\\t\')"'
        ' -P null=NULL -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"',
        "BEGIN READ ONLY;",
    ),
    "mysql": (
        "PREFLIGHT_MYSQL_CONTAINER",
        'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot --database="$MYSQL_DATABASE"'
        " --batch --raw --skip-column-names",
        "START TRANSACTION READ ONLY;",
    ),
}


def sql_value(value):
    if value is None:
        return "NULL"
    if isinstance(value, int):
        return str(value)
    return "'" + value.replace("'", "''") + "'"


def fixture_sql(channels, tasks):
    statements = [
        "CREATE TEMPORARY TABLE channels (id INTEGER PRIMARY KEY, type INTEGER, status INTEGER);",
        "CREATE TEMPORARY TABLE tasks (platform VARCHAR(30), channel_id INTEGER, status VARCHAR(20));",
    ]
    for table, rows in (("channels", channels), ("tasks", tasks)):
        for row in rows:
            statements.append(f"INSERT INTO {table} VALUES ({', '.join(map(sql_value, row))});")
    return "\n".join(statements)


class UpstreamChannelType59PreflightTest(unittest.TestCase):
    def assert_preflight(self, channels, tasks, expected):
        setup = fixture_sql(channels, tasks)
        with sqlite3.connect(":memory:") as db:
            db.executescript(setup)
            db.execute("PRAGMA query_only = ON")
            statements = (statement.strip() for statement in PREFLIGHT.split(";"))
            self.assertEqual([db.execute(statement).fetchall() for statement in statements if statement], expected)
        expected_lines = [
            "\t".join("NULL" if value is None else str(value) for value in row)
            for rows in expected for row in rows
        ]
        for engine, (env, command, begin_read_only) in CONTAINER_CLIENTS.items():
            container = os.environ.get(env)
            if not container:
                continue
            with self.subTest(engine=engine):
                # Temporary tables shadow any tables used by the other CI tests
                # and disappear as soon as this dedicated client disconnects.
                result = subprocess.run(
                    ["docker", "exec", "-i", container, "sh", "-ec", command],
                    input=f"{setup}\n{begin_read_only}\n{PREFLIGHT}\nROLLBACK;\n",
                    capture_output=True,
                    text=True,
                    timeout=30,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stdout.splitlines(), expected_lines)

    def test_ignores_unrelated_channels_and_tasks(self):
        self.assert_preflight(
            [(1, 48, 1)], [("48", 1, "IN_PROGRESS")],
            [[("CLEAR_LEGACY_TYPE_59",)], [], []],
        )

    def test_disabled_legacy_channel_blocks_upgrade(self):
        self.assert_preflight(
            [(1, 59, 2), (2, 48, 1)], [],
            [[("BLOCKED_LEGACY_TYPE_59",)], [(59, 1, 2)], []],
        )

    def test_unfinished_legacy_task_blocks_after_channel_removal(self):
        for status in ("IN_PROGRESS", "UNKNOWN", "", None):
            with self.subTest(status=status):
                self.assert_preflight(
                    [], [("59", 1, status)],
                    [[("BLOCKED_LEGACY_TYPE_59",)], [], [("59", 1, None, status, 1)]],
                )

    def test_terminal_legacy_tasks_require_archive_validation(self):
        self.assert_preflight(
            [], [("59", 1, "SUCCESS"), ("59", 1, "FAILURE"), ("59", 1, "SUCCESS")],
            [[("VERIFY_LEGACY_TASK_ARCHIVE",)], [], [("59", 1, None, "FAILURE", 1), ("59", 1, None, "SUCCESS", 2)]],
        )

    def test_partially_remapped_channels_and_tasks_block_upgrade(self):
        self.assert_preflight(
            [(1, 659, 1), (2, 48, 1)],
            [("59", 1, "IN_PROGRESS"), ("659", 2, "QUEUED")],
            [[("BLOCKED_MIXED_QINIU_TYPES",)], [(659, 1, 1)],
             [("59", 1, 659, "IN_PROGRESS", 1), ("659", 2, 48, "QUEUED", 1)]],
        )

    def test_remapped_state_requires_validation(self):
        self.assert_preflight(
            [(1, 659, 1), (2, 48, 1)],
            [("659", 1, "IN_PROGRESS"), ("659", 3, "SUCCESS"), ("48", 2, "SUCCESS")],
            [[("VERIFY_MIGRATED_TYPE_659",)], [(659, 1, 1)],
             [("659", 1, 659, "IN_PROGRESS", 1), ("659", 3, None, "SUCCESS", 1)]],
        )


if __name__ == "__main__":
    unittest.main()
