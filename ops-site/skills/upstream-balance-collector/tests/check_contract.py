#!/usr/bin/env python3
"""Offline contract and inventory checks. No network or credentials."""
import copy
import importlib.util
import json
import pathlib
import re
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
OPS = ROOT.parents[1]
spec = importlib.util.spec_from_file_location("validate_result", ROOT / "scripts/validate_result.py")
validator = importlib.util.module_from_spec(spec)
spec.loader.exec_module(validator)


class ContractTest(unittest.TestCase):
    def setUp(self):
        self.result = json.loads((ROOT / "tests/fixtures/success-zero.json").read_text())
        self.request = {"version": "1", "target_id": "fixture",
                        "account_ref": "fixture-account", "site_type": "rpa",
                        "expected_currency": "CNY", "fields": ["balance", "month"]}

    def test_registry_coverage(self):
        request = json.loads((ROOT / "schemas/request.schema.json").read_text())
        source = OPS / "internal/feature/datasource"
        adapter = (source / "rpa_adapter.go").read_text()
        names = set(re.findall(r'^\s*"([a-z0-9_-]+)":\s*\{Name:', adapter, re.M))
        self.assertEqual(names, set(request["properties"]["adapter"]["enum"]) - {None})
        store = (OPS / "internal/shell/datasourcestore/upstream_store.go").read_text()
        case = re.search(r"func normalizeSiteType\(.*?\n\s*case (.*?):", store, re.S).group(1)
        types = set(re.findall(r'"([^"]+)"', case))
        self.assertEqual(types, set(request["properties"]["site_type"]["enum"]) - {"unknown"})
        docs = (ROOT / "references/providers.md").read_text()
        bridge = (source / "skill_query.go").read_text()
        for name in names | (types - {"rpa"}):
            self.assertIn("| " + name + " |", docs)
        for site in types:
            self.assertIn('case "' + site + '"', bridge)

    def test_schemas_and_fixture(self):
        for name in ("request", "result", "recipe"):
            s = json.loads((ROOT / "schemas" / (name + ".schema.json")).read_text())
            self.assertEqual(s["type"], "object")
            self.assertFalse(s["additionalProperties"])
            self.assertTrue(set(s["required"]) <= set(s["properties"]))
        self.assertEqual(validator.check(self.request, self.result), [])

    def test_negative_balance(self):
        self.result["balance"] = -12.5
        self.result["evidence"][0]["amount"] = -12.5
        self.result["evidence"][0]["raw_excerpt"] = "可用余额 -12.5 CNY"
        self.assertEqual(validator.check(self.request, self.result), [])

    def test_zero_without_proof(self):
        self.result["evidence"] = []
        self.assertTrue(validator.check(self.request, self.result))

    def test_legacy_receipt_is_not_original(self):
        self.result["evidence"][0]["kind"] = "receipt"
        self.result["source"] = "legacy_rpa"
        self.assertTrue(validator.check(self.request, self.result))

    def test_account_currency_and_value(self):
        for change in ({"account_verified": False}, {"currency": "USD"}, {"balance": 99}, {"balance": None}, {"balance": True}):
            result = copy.deepcopy(self.result)
            result.update(change)
            self.assertTrue(validator.check(self.request, result))

    def test_period(self):
        self.result["month"] = 20
        e = copy.deepcopy(self.result["evidence"][0])
        e.update(field="month", amount=20, raw_excerpt="本月消费 20 CNY")
        self.result["evidence"].append(e)
        self.result["windows"]["month"] = {"kind": "calendar_month", "timezone": "Asia/Shanghai",
            "start": "2026-12-01T00:00:00+08:00", "end": "2026-12-02T16:00:00+08:00"}
        self.assertEqual(validator.check(self.request, self.result), [])
        self.result["windows"]["month"]["start"] = "2026-11-02T00:00:00+08:00"
        self.assertTrue(validator.check(self.request, self.result))

    def test_failed_cannot_contain_balance(self):
        self.result["status"] = "failed"
        self.assertTrue(validator.check(self.request, self.result))


if __name__ == "__main__":
    unittest.main()
