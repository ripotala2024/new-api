import unittest
from contextlib import contextmanager
from types import SimpleNamespace

from pg_ranking_benchmark import run_case, summarize_plan


class RecordingConnection:
    def __init__(self, database='lab'):
        self.database = database
        self.calls = []

    @contextmanager
    def transaction(self):
        yield

    def execute(self, sql, values=(), **kwargs):
        self.calls.append((sql, values, kwargs))
        if sql.startswith('SELECT current_database'):
            row = (self.database, 'on', 150018)
        elif sql.startswith('EXPLAIN '):
            row = ([{'Execution Time': 1.0, 'Plan': {'Node Type': 'Result', 'Actual Rows': 1}}],)
        else:
            row = ('on',)
        return SimpleNamespace(fetchone=lambda: row)


class PgRankingBenchmarkTest(unittest.TestCase):
    def test_estimate_does_not_execute_and_uses_single_prepared_statement(self):
        conn = RecordingConnection()
        run_case(conn, 'lab', 'SELECT 1', {'work_mem': '4MB'}, 10, False)
        self.assertIn('READ ONLY', conn.calls[0][0])
        self.assertTrue(any(values == ('temp_file_limit', '1GB') for _, values, _ in conn.calls))
        statement, _, options = conn.calls[-1]
        self.assertNotIn('ANALYZE', statement)
        self.assertEqual(options, {'prepare': True})

    def test_wrong_database_fails_before_explain(self):
        conn = RecordingConnection(database='different')
        with self.assertRaises(ValueError):
            run_case(conn, 'lab', 'SELECT 1', {}, 10, True)
        self.assertFalse(any(sql.startswith('EXPLAIN ') for sql, _, _ in conn.calls))

    def test_explain_summary_drops_business_expressions(self):
        report = summarize_plan([{'Execution Time': 2.0, 'Plan': {
            'Node Type': 'Index Scan', 'Filter': 'sensitive input', 'Output': ['secret'],
            'Index Cond': 'another secret', 'Shared Read Blocks': 3,
            'Plans': [{'Node Type': 'Sort', 'Sort Key': ['secret'], 'Temp Written Blocks': 7}],
        }}])
        self.assertEqual(report, {'Execution Time': 2.0, 'Plan': {
            'Node Type': 'Index Scan', 'Shared Read Blocks': 3,
            'Plans': [{'Node Type': 'Sort', 'Temp Written Blocks': 7}],
        }})


if __name__ == '__main__':
    unittest.main()
