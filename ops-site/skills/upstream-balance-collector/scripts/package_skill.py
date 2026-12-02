#!/usr/bin/env python3
"""Build a portable source-only Skill ZIP; no secrets, Go or browser downloads."""
import argparse
import pathlib
import tempfile
import zipfile
from export_adapters import export

ROOT = pathlib.Path(__file__).resolve().parents[1]

def package(output, source):
    export(source, ROOT/"scripts/browser", check=True)
    allowed = {"SKILL.md","README.md","scripts/query.py","scripts/protocols.py",
               "scripts/browser_query.py","scripts/validate_result.py",
               "scripts/browser/manifest.json"}
    for sub, suffix in (("references",".md"),("schemas",".json"),("scripts/browser",".js")):
        allowed.update(str(p.relative_to(ROOT)) for p in (ROOT/sub).glob("*"+suffix) if p.is_file())
    output = pathlib.Path(output)
    output.parent.mkdir(parents=True,exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=output.parent,suffix=".zip",delete=False) as f:
        temporary = pathlib.Path(f.name)
    try:
        with zipfile.ZipFile(temporary,"w",compression=zipfile.ZIP_DEFLATED) as z:
            for name in sorted(allowed):
                path = ROOT/name
                if path.is_symlink() or not path.is_file() or not path.resolve().is_relative_to(ROOT):
                    raise ValueError("unexpected package path")
                z.write(path,arcname="upstream-balance-collector/"+name)
        temporary.replace(output)
    finally:
        temporary.unlink(missing_ok=True)

if __name__=="__main__":
    p=argparse.ArgumentParser()
    p.add_argument("--source",type=pathlib.Path,required=True)
    p.add_argument("--output",type=pathlib.Path,required=True)
    a=p.parse_args()
    package(a.output,a.source)
    print(a.output)
