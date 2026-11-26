import unittest
import threading

from ranking_lab import (
    DIAGNOSTIC_FIELDS,
    aggregate_sql,
    normalized_request_key,
    reconcile_scope,
    scalar_equal,
    stable_order_clause,
    stable_result_sort_key,
)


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

    def test_reconcile_rejects_duplicate_business_keys(self):
        left = {"scope": "group", "rows": [{"group_name": "g", "quota": 1}, {"group_name": "g", "quota": 1}]}
        right = {"scope": "group", "rows": [{"group_name": "g", "quota": 1}]}
        report = reconcile_scope("group", left, right, 1e-6, 1e-9)
        self.assertTrue(any(item.get("kind") == "duplicate_key" for item in report["differences"]))

    def test_diagnostic_fields_are_separate_from_business_reconcile(self):
        diagnostic_values_left = {
            "error_attempt_count": 1,
            "missing_id_error_count": 0,
            "retry_failed_request_count": 1,
            "retry_success_request_count": 0,
            "single_failure_request_count": 1,
        }
        diagnostic_values_right = {
            "error_attempt_count": 2,
            "missing_id_error_count": 1,
            "retry_failed_request_count": 2,
            "retry_success_request_count": 1,
            "single_failure_request_count": 0,
        }
        left = {
            "scope": "channel",
            "rows": [{"channel_id": 1, "channel_name": "a", "quota": 10, **diagnostic_values_left}],
        }
        right = {
            "scope": "channel",
            "rows": [{"channel_id": 1, "channel_name": "a", "quota": 10, **diagnostic_values_right}],
        }
        report = reconcile_scope("channel", left, right, 1e-6, 1e-9)
        self.assertEqual(report["difference_count"], 0)
        self.assertEqual(report["business_difference_count"], 0)
        self.assertEqual(report["diagnostic_difference_count"], 5)
        self.assertEqual(
            {item["field"] for item in report["diagnostic_differences"]},
            set(diagnostic_values_left),
        )

    def test_ordering_is_reported_without_failing_business_reconcile(self):
        left = {
            "scope": "channel",
            "rows": [
                {"channel_id": 2, "channel_name": "b", "quota": 10},
                {"channel_id": 1, "channel_name": "a", "quota": 10},
            ],
        }
        right = {
            "scope": "channel",
            "rows": [
                {"channel_id": 1, "channel_name": "a", "quota": 10},
                {"channel_id": 2, "channel_name": "b", "quota": 10},
            ],
        }
        report = reconcile_scope("channel", left, right, 1e-6, 1e-9)
        self.assertEqual(report["difference_count"], 0)
        self.assertEqual(report["ordering_difference_count"], 0)
        self.assertGreater(report["source_ordering_difference_count"], 0)

    def test_stable_sort_preserves_numeric_identifier_order(self):
        rows = [
            {"channel_id": 10, "channel_name": "ten", "quota": 1},
            {"channel_id": 2, "channel_name": "two", "quota": 1},
        ]
        ordered = sorted(rows, key=lambda row: stable_result_sort_key("channel", row))
        self.assertEqual([row["channel_id"] for row in ordered], [2, 10])

    def test_scope_order_contract_is_explicit_for_all_dimensions(self):
        expected = {
            "user": "quota DESC, user_id ASC NULLS LAST, username ASC NULLS LAST",
            "token": "quota DESC, token_id ASC NULLS LAST, token_name ASC NULLS LAST, username ASC NULLS LAST, group_name ASC NULLS LAST",
            "group": "quota DESC, group_name ASC NULLS LAST",
            "model": "quota DESC, model_name ASC NULLS LAST",
            "channel": "quota DESC, channel_id ASC NULLS LAST, channel_name ASC NULLS LAST",
        }
        for scope, order in expected.items():
            self.assertEqual(stable_order_clause(scope), order)
            self.assertIn(f"ORDER BY {order}", aggregate_sql(scope, 0))
        self.assertIn("error_attempt_count", DIAGNOSTIC_FIELDS)

    def test_cache_key_separates_permission_and_variant(self):
        from ranking_lab import QueryParams, ResultCache, cache_result_key, cache_window_key
        from pathlib import Path
        import tempfile
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "manifest.json").write_text('{"prepared_version":"v1"}', encoding="utf-8")
            base = QueryParams(scope="user", start=1, end=2)
            restricted = QueryParams(scope="user", start=1, end=2, permission_scope="restricted")
            self.assertNotEqual(cache_window_key(root, base), cache_window_key(root, restricted))
            self.assertNotEqual(cache_result_key("w", base), cache_result_key("w", QueryParams(scope="token", start=1, end=2)))
            cache = ResultCache(root / "cache", ttl_seconds=10, max_entries=1)
            cache.put("a", {"result": {"ok": True}})
            self.assertEqual(cache.get("a")["result"]["ok"], True)

    def test_singleflight_releases_waiter_after_owner(self):
        from ranking_lab import ResultCache
        from pathlib import Path
        import tempfile
        with tempfile.TemporaryDirectory() as directory:
            cache = ResultCache(Path(directory), ttl_seconds=10, max_entries=2)
            owner, owner_event = cache.acquire_singleflight("same")
            self.assertTrue(owner)
            waiter_result = []

            def wait_for_owner():
                waiter, event = cache.acquire_singleflight("same")
                waiter_result.append((waiter, event.wait(timeout=1)))

            thread = threading.Thread(target=wait_for_owner)
            thread.start()
            cache.release_singleflight("same")
            thread.join(timeout=2)
            self.assertEqual(waiter_result, [(False, True)])


if __name__ == "__main__":
    unittest.main()
