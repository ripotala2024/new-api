#!/usr/bin/env python3
"""Offline tests for the standalone script package; no production access."""
import json
import pathlib
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from unittest.mock import patch

ROOT = pathlib.Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT/"scripts"))
import protocols
import query
import browser_query
import export_adapters
import package_skill
import zipfile
import hashlib

def config(site="sub2api", base="https://fixture.example", **extra):
    c = dict(target_id="fixture", account_ref="test-account", site_type=site,
             base_url=base, allowed_origins=[protocols.origin(base)],
             expected_currency="USD", account_binding_verified=True)
    c.update(extra)
    return c

class ScriptsTest(unittest.TestCase):
    def test_protocol_fixtures(self):
        cases = [
            ("new-api", {"success":True,"data":{"quota":-500000}}, "USD", -1, "available"),
            ("new-api", {"success":True,"data":{"quota":0}}, "USD", 0, "available"),
            ("sub2api", {"balance":0,"remaining":99,"unit":"USD"}, "USD", 0, "available"),
            ("sub2api", {"remaining":3,"mode":"subscription"}, "USD", 3, "subscription_remaining"),
            ("sub2api", {"remaining":3,"mode":"unrestricted"}, "USD", 3, "available"),
            ("sub2api", {"balance":3,"mode":"unknown"}, "USD", 3, "unknown"),
            ("sub2api", {"remaining":3}, "USD", 3, "unknown"),
            ("kimi", {"code":0,"status":True,"data":{"available_balance":1.25}}, "CNY", 1.25, "available"),
            ("teamo", {"balance":{"value":"0","currency":"USD"}}, "USD", 0, "available"),
            ("kiro", {"balances":{"1":{"remaining":1.5},"2":{"remaining":2.5}}}, "CREDIT", 4, "credits"),
            ("tinsura", {"available_balance_usd":"-2","balance_usd":"20"}, "USD", -2, "available"),
        ]
        for site,obj,currency,amount,kind in cases:
            with self.subTest(site=site,obj=obj):
                r=protocols.parse(site,obj,currency)
                self.assertEqual(r[:3],(amount,currency,kind))

    def test_fail_closed(self):
        cases = [
            ("new-api",{"success":True,"data":{}},"USD"),
            ("kimi",{"code":0,"status":True,"data":{}},"CNY"),
            ("teamo",{"balance":{"value":"10","currency":"CNY"}},"USD"),
            ("tinsura",{"balance_usd":"20"},"USD"),
            ("kiro",{"balances":{"0":None,"1":{"remaining":5}}},"CREDIT"),
            ("kiro",{"balances":{"0":{}}},"CREDIT"),
            ("sub2api",{"isValid":False,"balance":20},"USD"),
            ("sub2api",{"isValid":"false","balance":20},"USD"),
            ("sub2api",{"balance":True},"USD"),
            ("sub2api",{"balance":float("nan")},"USD"),
            ("teamo",{"balance":{"value":"1e99999999","currency":"USD"}},"USD"),
        ]
        for site,obj,currency in cases:
            with self.subTest(site=site,obj=obj):
                with self.assertRaises(protocols.CollectError):
                    protocols.parse(site,obj,currency)

    def test_http_real_local_and_receipt(self):
        hits=[]
        class Handler(BaseHTTPRequestHandler):
            def log_message(self,*args): pass
            def do_GET(self):
                hits.append((self.path,self.headers.get("Authorization")))
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b'{"balance":0,"unit":"USD"}')
        with HTTPServer(("127.0.0.1",0),Handler) as server, tempfile.TemporaryDirectory() as d:
            worker=threading.Thread(target=server.serve_forever,daemon=True)
            worker.start()
            try:
                base="http://127.0.0.1:"+str(server.server_port)
                c=query.configuration(json.dumps(config(base=base)))
                r=query.run(c,"fixture-secret",d)
                self.assertEqual(r["status"],"success")
                self.assertEqual(r["balance"],0)
                self.assertEqual(hits,[("/v1/usage","Bearer fixture-secret")])
                ref=r["evidence"][0]["artifact_ref"].split(":")[1]
                blob=(pathlib.Path(d)/(ref+".json")).read_bytes()
                self.assertEqual(hashlib.sha256(blob).hexdigest(),ref)
                self.assertNotIn(b"fixture-secret",blob)
                self.assertNotIn("fixture-secret",json.dumps(r))
                c["account_binding_verified"]=False
                self.assertEqual(query.run(c,"fixture-secret",d)["status"],"candidate")
            finally:
                server.shutdown()
                worker.join()

    def test_redirect_denied(self):
        hits=[]
        class Handler(BaseHTTPRequestHandler):
            def log_message(self,*args): pass
            def do_GET(self):
                hits.append(self.path)
                self.send_response(302)
                self.send_header("Location","/must-not-follow")
                self.end_headers()
        with HTTPServer(("127.0.0.1",0),Handler) as server:
            worker=threading.Thread(target=server.serve_forever,daemon=True)
            worker.start()
            try:
                c=config(base="http://127.0.0.1:"+str(server.server_port))
                r=query.run(c,"fixture-secret")
                self.assertEqual(r["error_code"],"forbidden")
                self.assertEqual(hits,["/v1/usage"])
            finally:
                server.shutdown()
                worker.join()

    def test_browser_fixed_adapter(self):
        c=config("rpa",base="https://fixture.example/usage",profile="fixture",
                 adapter="deepseek",expected_currency="CNY")
        with patch.object(browser_query,"cli",side_effect=[{"ok":True},None,{"ok":True,"value":12,"month":50}]) as cli:
            r=query.run(c)
        self.assertEqual(r["status"],"candidate")
        self.assertEqual(r["balance"],12)
        self.assertIsNone(r["month"])
        self.assertEqual(r["evidence"][1]["amount"],50)
        self.assertIn("location.origin",cli.call_args_list[-1].args[1][1])
        self.assertEqual(cli.call_args_list[1].args[1],["reload"])
        with patch.object(browser_query,"cli",return_value={"ok":False,"err":"captcha"}) as cli:
            self.assertEqual(query.run(c)["status"],"human_required")
            self.assertEqual(cli.call_count,1)

    def test_config_rejects_credentials(self):
        with self.assertRaises(protocols.CollectError):
            query.configuration(json.dumps(config(token="secret")))
        with self.assertRaises(protocols.CollectError):
            query.configuration(json.dumps(config(base_url="https://other.example")))

    def test_export_and_package(self):
        source=ROOT.parents[1]/"internal/feature/datasource/rpa_adapter.go"
        count=export_adapters.export(source,ROOT/"scripts/browser",check=True)
        self.assertEqual(count,11)
        schema=json.loads((ROOT/"schemas/request.schema.json").read_text())
        self.assertEqual(set(protocols.PATHS),set(schema["properties"]["site_type"]["enum"])-{"rpa","unknown"})
        with tempfile.TemporaryDirectory() as d:
            path=pathlib.Path(d)/"skill.zip"
            package_skill.package(path,source)
            with zipfile.ZipFile(path) as archive:
                files=archive.namelist()
                self.assertEqual(sum(n.endswith(".js") for n in files),count)
                self.assertIn("upstream-balance-collector/scripts/query.py",files)
                self.assertIn("upstream-balance-collector/scripts/protocols.py",files)
                self.assertTrue(all(n.startswith("upstream-balance-collector/") and "__pycache__" not in n for n in files))

if __name__ == "__main__":
    unittest.main()
