import unittest

from ranking_lab import normalized_request_key, reconcile_scope, scalar_equal


class RankingLabTest(unittest.TestCase):
    def test_request_key_keeps_site_and_missing_rows_distinct(self):
        self.assertEqual(normalized_request_key("site-a", " req-1 ", 1), "site-a\x1freq-1")
        self.assertEqual(normalized_request_key("site-a", None, 1), "__missing__:site-a:1")
        self.assertNotEqual(normalized_request_key("site-a", "", 1), normalized_request_key("site-a", "", 2))

    def test_numeric_tolerance(self):
        self.assertTrue(scalar_equal(1.0, 1.0000001, 1e-5, 1e-9))
        self.assertFalse(scalar_equal(1.0, 1.1, 1e-5, 1e-9))

    def test_reconcile_detects_missing_row_and_field(self):
        left = {"scope": "user", "rows": [{"user_id": 1, "username": "a", "quota": 10, "request_count": 2}]}
        right = {"scope": "user", "rows": [{"user_id": 1, "username": "a", "quota": 11, "request_count": 2}, {"user_id": 2, "username": "b", "quota": 1}]}
        report = reconcile_scope("user", left, right, 1e-6, 1e-9)
        self.assertEqual(report["difference_count"], 2)


if __name__ == "__main__":
    unittest.main()
