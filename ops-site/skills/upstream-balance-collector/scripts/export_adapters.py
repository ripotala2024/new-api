#!/usr/bin/env python3
"""Generate or verify JS assets from the existing Go RPA registry; no AI."""
import argparse
import json
import pathlib
import re

HERE = pathlib.Path(__file__).resolve().parent
PATTERN = re.compile(r'^\s*"([a-z0-9_-]+)":\s*\{Name:\s*"([^"]+)",\s*(ReloadBeforeExtract:\s*true,\s*)?Extract:\s*`([^`]+)`\s*\},?\s*$', re.M)

def export(source, dest, check=False):
    text = source.read_text(encoding="utf-8")
    records = sorted(PATTERN.findall(text))
    if not records or len(records) != len(set(x[0] for x in records)):
        raise ValueError("unexpected RPA registry format")
    registered = set(re.findall(r'^\s*"([a-z0-9_-]+)":\s*\{Name:', text, re.M))
    if registered != {x[0] for x in records}:
        raise ValueError("incomplete export")
    expected = {}
    manifest = {"version": 1, "source": "ops-site/internal/feature/datasource/rpa_adapter.go", "adapters": {}}
    for name, declared, reload, expression in records:
        if name != declared:
            raise ValueError("adapter name mismatch")
        manifest["adapters"][name] = {"file": name + ".js", "reload_before_extract": bool(reload)}
        expected[name + ".js"] = expression + "\n"
    expected["manifest.json"] = json.dumps(manifest, indent=2, ensure_ascii=False) + "\n"
    if check:
        if {p.name for p in dest.glob("*.js")} != {n for n in expected if n.endswith(".js")}:
            raise ValueError("unexpected exported JS files")
        for name, content in expected.items():
            if (dest / name).read_text(encoding="utf-8") != content:
                raise ValueError("stale generated asset: " + name)
    else:
        dest.mkdir(parents=True, exist_ok=True)
        if {p.name for p in dest.glob("*.js")} - set(expected):
            raise ValueError("remove obsolete JS assets explicitly")
        for name, content in expected.items():
            (dest / name).write_text(content, encoding="utf-8")
    return len(records)

if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--source", type=pathlib.Path, required=True)
    p.add_argument("--check", action="store_true")
    args = p.parse_args()
    print("verified/exported adapters:", export(args.source, HERE / "browser", args.check))
