#!/usr/bin/env python3
"""Exercise the installed ZIP and the actual subprocess/CLI contract offline."""
import hashlib
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest
import zipfile

ROOT = pathlib.Path(__file__).resolve().parents[1]
sys.path.insert(0,str(ROOT/"scripts"))
import package_skill

# This is deliberately a fake executable, not a real browser or a mock of
# browser_query.cli. Test the subprocess, argument order and JSON envelope.
FAKE_CLI = """#!/usr/bin/env python3
import json, os, sys
args = sys.argv[1:]
if args == ['--version']:
    print('octop-browser 0.0.1'); sys.exit(0)
if '--help' in args:
    print('--profile --json'); sys.exit(0)
assert args[-3:] == ['--profile','fixture-profile','--json']
assert 'BALANCE_SKILL_TOKEN' not in os.environ
with open(os.environ['FIXTURE_LOG'],'a') as f:
    f.write(args[0]+'\\n')
case = os.environ.get('FIXTURE_CASE','ok')
if args[0] == 'reload':
    print(json.dumps({'success':True,'content':'reloaded'})); sys.exit(0)
assert args[0] == 'eval-js'
assert 'location.origin' in args[1] and "location.search !== ''" in args[1]
if case == 'auth':
    data = {'ok':False,'err':'auth_expired'}
elif case == 'captcha':
    data = {'ok':False,'err':'captcha'}
elif case == 'bad_envelope':
    print('not json'); sys.exit(0)
elif 'let r=await' not in args[1]:
    data = {'ok':True}
else:
    data = {'ok':True,'value':0 if case=='zero' else 12.5,'month':5}
print(json.dumps({'success':True,'content':json.dumps(data)}))
"""

class InstalledTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.base = pathlib.Path(self.tmp.name)
        source = ROOT.parents[1]/"internal/feature/datasource/rpa_adapter.go"
        self.archive = self.base/"skill.zip"
        package_skill.package(self.archive,source)
        self.second = self.base/"second.zip"
        package_skill.package(self.second,source)
        with zipfile.ZipFile(self.archive) as z:
            z.extractall(self.base/"install")
        self.install = self.base/"install/upstream-balance-collector"
        self.bin = self.base/"bin"
        self.bin.mkdir()
        fake = self.bin/"octop-browser"
        fake.write_text(FAKE_CLI)
        fake.chmod(0o700)
        self.env = dict(os.environ, PATH=str(self.bin)+os.pathsep+os.environ.get("PATH",""),
                        FIXTURE_LOG=str(self.base/"calls.log"))
        self.env.pop("BALANCE_SKILL_TOKEN",None)
        self.evidence = self.base/"evidence"
        self.evidence.mkdir()
        self.config = dict(target_id="fixture",account_ref="account",site_type="rpa",
                           base_url="https://fixture.example/usage",
                           allowed_origins=["https://fixture.example"],expected_currency="CNY",
                           profile="fixture-profile",adapter="deepseek",timeout_seconds=10)

    def call(self,script,*args,raw=None,case="ok"):
        return subprocess.run([sys.executable,str(self.install/"scripts"/script),*args],
                              input=json.dumps(raw) if raw is not None else None,
                              capture_output=True,text=True,check=False,timeout=20,
                              env=dict(self.env,FIXTURE_CASE=case))

    def test_reproducible_archive_and_doctor(self):
        self.assertEqual(self.archive.read_bytes(), self.second.read_bytes())
        p = self.call("doctor.py","--require-package","--check-browser")
        self.assertEqual(p.returncode,0,p.stderr+p.stdout)
        r=json.loads(p.stdout)
        self.assertEqual(r["package"],"verified")
        self.assertEqual(len(r["protocols"]),6)
        self.assertEqual(len(r["browser_adapters"]),11)
        p=self.call("query.py","--list")
        self.assertEqual(p.returncode,0,p.stderr)
        self.assertEqual(len(json.loads(p.stdout)["browser"]),11)
        request = self.base / "request.json"
        result = self.base / "result.json"
        request.write_text(json.dumps(dict(version="1", target_id="fixture",
            account_ref="fixture-account", site_type="rpa", expected_currency="CNY", fields=["balance"])))
        result.write_bytes((ROOT / "tests/fixtures/success-zero.json").read_bytes())
        p = self.call("route_result.py", str(request), str(result))
        self.assertEqual(p.returncode, 0, p.stderr+p.stdout)
        self.assertEqual(json.loads(p.stdout)["action"], "review")
        self.assertIs(json.loads(p.stdout)["write_authorized"], False)
        with (self.install/"scripts/browser/deepseek.js").open("a") as f:
            f.write("// tampered")
        self.assertNotEqual(self.call("doctor.py","--require-package").returncode,0)

    def test_cli_and_receipts(self):
        p=self.call("query.py","--evidence-dir",str(self.evidence),raw=self.config)
        self.assertEqual(p.returncode,3,p.stderr+p.stdout)
        r=json.loads(p.stdout)
        self.assertEqual(r["balance"],12.5)
        self.assertIsNone(r["month"])
        self.assertEqual(r["evidence"][1]["amount"],5)
        digest=r["evidence"][0]["artifact_ref"].split(":")[1]
        raw=(self.evidence/(digest+".json")).read_bytes()
        self.assertEqual(hashlib.sha256(raw).hexdigest(),digest)
        self.assertEqual(json.loads(raw)["adapter_sha256"],hashlib.sha256((self.install/"scripts/browser/deepseek.js").read_bytes()).hexdigest())
        self.assertEqual((self.base/"calls.log").read_text().splitlines(),["eval-js","reload","eval-js"])
        p=self.call("query.py",raw=self.config,case="zero")
        self.assertEqual(p.returncode,3)
        r=json.loads(p.stdout)
        self.assertIsNone(r["balance"])
        self.assertEqual(r["evidence"][0]["amount"],0)

    def test_auth_and_captcha_stop(self):
        for case in ("auth","captcha"):
            (self.base/"calls.log").unlink(missing_ok=True)
            p=self.call("query.py",raw=self.config,case=case)
            self.assertEqual(p.returncode,4,p.stderr+p.stdout)
            self.assertEqual(json.loads(p.stdout)["status"],"human_required")
            self.assertEqual((self.base/"calls.log").read_text().splitlines(),["eval-js"])
        p=self.call("query.py",raw=self.config,case="bad_envelope")
        self.assertEqual(p.returncode,4)
        self.assertEqual(json.loads(p.stdout)["error_code"],"adapter_failed")

    def test_cross_origin_denied_before_cli(self):
        c=dict(self.config,adapter="cloubic")
        p=self.call("query.py",raw=c)
        self.assertEqual(p.returncode,4,p.stderr+p.stdout)
        self.assertEqual(json.loads(p.stdout)["error_code"],"forbidden")
        self.assertFalse((self.base/"calls.log").exists())

if __name__=="__main__":
    unittest.main()
