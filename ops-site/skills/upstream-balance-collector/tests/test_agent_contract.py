#!/usr/bin/env python3
"""Offline tests of host routing and browser backend substitution."""
import copy
import json
import pathlib
import sys
import unittest
from unittest.mock import patch

ROOT = pathlib.Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))
import browser_query
import protocols
import query
import route_result


class AgentContractTest(unittest.TestCase):
    def setUp(self):
        self.request = dict(version="1", mode="query", target_id="fixture",
                            account_ref="fixture-account", site_type="rpa",
                            expected_currency="CNY", fields=["balance", "month"])
        self.result = json.loads((ROOT / "tests/fixtures/success-zero.json").read_text())
        self.config = dict(target_id="fixture", account_ref="fixture-account",
                           site_type="rpa", base_url="https://fixture.example/usage",
                           allowed_origins=["https://fixture.example"],
                           expected_currency="CNY", profile="fixture", adapter="deepseek")

    def assert_route(self, expected, result=None, **kwargs):
        actual = route_result.route(self.request, self.result if result is None else result, **kwargs)
        self.assertEqual(actual["action"], expected, actual)
        self.assertIs(actual["write_authorized"], False)
        self.assertIs(actual["trusted_evidence_verified"], False)
        return actual

    def failure(self, code, status="failed"):
        return dict(self.result, status=status, error_code=code, balance=None,
                    currency=None, balance_kind="unknown", account_verified=False,
                    source="none", evidence=[], human_action_required=status=="human_required")

    def test_success_and_explicit_policy(self):
        self.assertEqual(self.assert_route("review")["missing_fields"], ["month"])
        self.assertEqual(self.assert_route("verify", anomaly=True)["expert_mode"], "verify")
        self.assert_route("verify", require_all_fields=True)
        self.assert_route("stop", dict(self.result, account_ref="other"))
        self.assert_route("stop", dict(self.result, evidence=[]))
        self.assert_route("stop", dict(self.result, error_code="forbidden"))

    def test_candidate_failure_and_human_routes(self):
        candidate = dict(self.failure("unverified"), status="candidate", balance=12,
                         source="legacy_rpa")
        self.assertEqual(self.assert_route("verify", candidate)["expert_mode"], "verify")
        for code in ("auth_expired", "captcha", "mfa", "account_mismatch"):
            self.assert_route("human", self.failure(code, "human_required"))
            self.assert_route("stop", self.failure(code))
        for code in ("network", "rate_limited", "timeout"):
            self.assert_route("retry", self.failure(code))
        for code in ("adapter_failed", "data_missing", "currency_mismatch", "window_mismatch"):
            self.assertEqual(self.assert_route("diagnose", self.failure(code))["expert_mode"], "diagnose")
        self.assert_route("stop", self.failure("forbidden"))
        self.assert_route("review", self.failure("tool_unavailable"))
        self.assert_route("stop", self.failure("not-a-real-error"))
        self.assert_route("stop", self.failure("adapter_failed", "human_required"))

    def test_invalid_contract(self):
        self.assert_route("stop", {})
        self.assert_route("stop", dict(self.result, balance=True))
        self.request["fields"] = ["month"]
        self.assert_route("stop")

    def test_trusted_backend_substitution(self):
        calls = []

        class FixtureBackend:
            def evaluate(self, profile, expression, deadline):
                calls.append(("eval", profile, deadline))
                assert "location.origin" in expression
                assert "location.search !== ''" in expression
                if "let r=await" not in expression:
                    return {"ok": True}
                return {"ok": True, "value": 12.5, "month": 9,
                        "untrusted_extra": "ignored"}

            def reload(self, profile, deadline):
                calls.append(("reload", profile, deadline))

        with patch.object(browser_query, "cli", side_effect=AssertionError("Octop must not run")):
            result = query.run(self.config, browser_backend=FixtureBackend())
        self.assertEqual(result["status"], "candidate")
        self.assertEqual(result["balance"], 12.5)
        self.assertIsNone(result["month"])
        self.assertNotIn("untrusted_extra", json.dumps(result))
        self.assertEqual([call[0] for call in calls], ["eval", "reload", "eval"])
        self.assertEqual({call[1] for call in calls}, {"fixture"})
        self.assertEqual(len({call[2] for call in calls}), 1)

        calls.clear()
        result = query.run(dict(self.config, adapter="cloubic"), browser_backend=FixtureBackend())
        self.assertEqual(result["error_code"], "forbidden")
        self.assertEqual(calls, [])
        with self.assertRaises(protocols.CollectError):
            query.configuration(json.dumps(dict(self.config, browser_backend="arbitrary")))

    def test_backend_auth_stops_before_reload(self):
        class AuthBackend:
            def evaluate(self, profile, expression, deadline):
                return {"ok": False, "err": "auth_expired"}

            def reload(self, profile, deadline):
                raise AssertionError("reload after auth failure")
        self.assertEqual(query.run(self.config, browser_backend=AuthBackend())["status"], "human_required")


if __name__ == "__main__":
    unittest.main()
