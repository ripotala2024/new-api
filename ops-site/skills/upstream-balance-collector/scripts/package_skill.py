#!/usr/bin/env python3
"""Build a reproducible, self-checking standalone Skill ZIP."""
import argparse
import hashlib
import json
import pathlib
import tempfile
import zipfile
from export_adapters import export

ROOT = pathlib.Path(__file__).resolve().parents[1]
VERSION = "0.3.0"

def package(output, source):
    export(source, ROOT/"scripts/browser", check=True)
    allowed = {"SKILL.md","README.md","scripts/query.py","scripts/protocols.py",
               "scripts/browser_query.py","scripts/validate_result.py","scripts/route_result.py","scripts/doctor.py",
               "scripts/browser/manifest.json"}
    for sub, suffix in (("references",".md"),("schemas",".json"),("scripts/browser",".js")):
        allowed.update(p.relative_to(ROOT).as_posix() for p in (ROOT/sub).glob("*"+suffix) if p.is_file())
    payload = {}
    for name in sorted(allowed):
        path = ROOT/name
        if path.is_symlink() or not path.is_file() or not path.resolve().is_relative_to(ROOT):
            raise ValueError("unexpected package path")
        payload[name] = path.read_bytes()
    index = {"format": 1, "name": "upstream-balance-collector", "version": VERSION,
             "files": {name: hashlib.sha256(data).hexdigest() for name,data in payload.items()}}
    payload["PACKAGE.json"] = (json.dumps(index, ensure_ascii=False, sort_keys=True, indent=2)+"\n").encode()
    output = pathlib.Path(output)
    output.parent.mkdir(parents=True,exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=output.parent,suffix=".zip",delete=False) as f:
        temporary = pathlib.Path(f.name)
    try:
        with zipfile.ZipFile(temporary,"w",compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
            for name,data in sorted(payload.items()):
                info = zipfile.ZipInfo("upstream-balance-collector/"+name,(2020,1,1,0,0,0))
                info.compress_type = zipfile.ZIP_DEFLATED
                info.create_system = 3
                info.external_attr = 0o100644 << 16
                z.writestr(info,data)
        temporary.replace(output)
    finally:
        temporary.unlink(missing_ok=True)
    return index

if __name__=="__main__":
    p=argparse.ArgumentParser()
    p.add_argument("--source",type=pathlib.Path,required=True)
    p.add_argument("--output",type=pathlib.Path,required=True)
    a=p.parse_args()
    package(a.output,a.source)
    print(a.output)
