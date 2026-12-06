import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).parents[1] / "lib"))
import redact  # noqa: E402


class RedactionTests(unittest.TestCase):
    def test_secret_forms_and_url_userinfo(self):
        value = (
            'ANALYTICS_ADMIN_PASSWORD="secret with spaces" '
            'PASSWORD="another secret with spaces" '
            '"access_token":"abc" redis://:redis-pass@redis:6379/0 '
            'Authorization: Bearer abc.def'
        )
        result = redact.redact_text(value)
        for secret in ("secret with spaces", "another secret with spaces", "abc", "redis-pass", "abc.def"):
            self.assertNotIn(secret, result)
        self.assertIn("<redacted>", result)

    def test_kubernetes_secret_ref_is_metadata_only(self):
        obj = {"name": "ANALYTICS_MIRROR_PG_DSN", "valueFrom": {
            "secretKeyRef": {"name": "analytics-site-mirror", "key": "ANALYTICS_MIRROR_PG_DSN"}
        }}
        result = redact.redact_obj(obj)
        self.assertEqual(result["valueFrom"]["secretKeyRef"]["key"], "ANALYTICS_MIRROR_PG_DSN")
        self.assertNotEqual(result["valueFrom"]["secretKeyRef"]["name"], "")


if __name__ == "__main__":
    unittest.main()
