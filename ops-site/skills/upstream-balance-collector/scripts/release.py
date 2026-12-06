#!/usr/bin/env python3
"""Offline release gate: test, package, verify the extracted ZIP, publish locally."""
import argparse
import hashlib
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import zipfile

from package_skill import ROOT, package, VERSION

def release(output):
    output = pathlib.Path(output).resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, PYTHONDONTWRITEBYTECODE="1")
    env.pop("BALANCE_SKILL_TOKEN", None)
    for name in ("check_contract.py", "test_script_runner.py", "test_agent_contract.py", "test_installed_skill.py"):
        subprocess.run([sys.executable, "-B", str(ROOT/"tests"/name)],
                       env=env, check=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        work = pathlib.Path(tmp)
        archive = work/"candidate.zip"
        source = ROOT.parents[1]/"internal/feature/datasource/rpa_adapter.go"
        package(archive, source)
        with zipfile.ZipFile(archive) as z:
            z.extractall(work/"install")
        installed = work/"install/upstream-balance-collector"
        check = subprocess.run([sys.executable, "-B", str(installed/"scripts/doctor.py"), "--require-package"],
                               env=env, capture_output=True, text=True, check=True)
        result = json.loads(check.stdout)
        if not result["ok"] or result["package"] != "verified" or result["version"] != VERSION:
            raise RuntimeError("package verification failed")
        subprocess.run([sys.executable, "-B", str(installed/"scripts/query.py"), "--list"], env=env, check=True)
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        archive.replace(output)
    print(json.dumps({"archive":str(output), "version":VERSION, "sha256":digest,
                      "protocols":len(result["protocols"]), "browser_adapters":len(result["browser_adapters"])}))

if __name__ == "__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--output", type=pathlib.Path, required=True)
    args=p.parse_args()
    release(args.output)
