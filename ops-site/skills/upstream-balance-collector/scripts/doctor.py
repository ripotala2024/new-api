#!/usr/bin/env python3
"""Check the standalone package without connecting to a browser or upstream."""
import argparse
import hashlib
import json
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parents[1]

def check(root=ROOT, require_package=False, check_browser=False):
    root = pathlib.Path(root).resolve()
    errors = []
    result = {"python": ".".join(map(str, sys.version_info[:3])),
              "package": "source_checkout", "version": None,
              "protocols": [], "browser_adapters": [], "octop_cli": "not_checked"}
    if sys.version_info < (3, 11):
        errors.append("Python 3.11+ required")
    try:
        index_path = root / "PACKAGE.json"
        if index_path.is_file():
            index = json.loads(index_path.read_text(encoding="utf-8"))
            if index.get("format") != 1 or index.get("name") != "upstream-balance-collector":
                raise ValueError("invalid package index")
            files = index["files"]
            if not isinstance(files, dict) or len(files) < 20:
                raise ValueError("invalid package file list")
            for name, digest in files.items():
                path = root / name
                if (not isinstance(name, str) or pathlib.PurePosixPath(name).is_absolute()
                    or ".." in pathlib.PurePosixPath(name).parts or path.is_symlink()
                    or not path.is_file() or not path.resolve().is_relative_to(root)
                    or hashlib.sha256(path.read_bytes()).hexdigest() != digest):
                    errors.append("package integrity mismatch")
                    break
            expected = set(files) | {"PACKAGE.json"}
            actual = {p.relative_to(root).as_posix() for p in root.rglob("*")
                      if p.is_file() and "__pycache__" not in p.parts}
            if actual != expected:
                errors.append("unexpected or missing package files")
            result["version"] = index.get("version")
            result["package"] = "verified" if not errors else "invalid"
        elif require_package:
            errors.append("PACKAGE.json missing: not an exported install package")
        request = json.loads((root / "schemas/request.schema.json").read_text())
        result["protocols"] = sorted(set(request["properties"]["site_type"]["enum"]) - {"rpa", "unknown"})
        manifest = json.loads((root / "scripts/browser/manifest.json").read_text())
        adapters = manifest["adapters"]
        if set(adapters) != set(request["properties"]["adapter"]["enum"]) - {None}:
            errors.append("browser manifest and schema differ")
        for name, entry in adapters.items():
            if entry["file"] != name + ".js" or not (root / "scripts/browser" / entry["file"]).is_file():
                errors.append("browser script missing")
                break
        result["browser_adapters"] = sorted(adapters)
        if check_browser:
            # Help/version only. Never start Chromium or attach to a profile.
            try:
                for command in ("eval-js", "reload"):
                    p = subprocess.run(["octop-browser", command, "--help"], capture_output=True,
                                       timeout=10, check=False)
                    if p.returncode != 0 or b"--profile" not in p.stdout or b"--json" not in p.stdout:
                        raise ValueError("incompatible CLI")
                p = subprocess.run(["octop-browser", "--version"], capture_output=True,
                                   timeout=10, check=False)
                if p.returncode:
                    raise ValueError("incompatible CLI")
                version = re.search(rb"\b\d+\.\d+\.\d+(?:[-+.][A-Za-z0-9.-]+)?\b", p.stdout)
                result["octop_cli"] = version.group().decode() if version else "compatible_help_version_unknown"
            except (OSError, ValueError, subprocess.TimeoutExpired):
                result["octop_cli"] = "unavailable_or_incompatible"
                errors.append("Octop CLI missing or incompatible; protocol mode remains usable")
    except (OSError, ValueError, KeyError, TypeError, AttributeError):
        errors.append("package or registry unreadable")
    result["ok"] = not errors
    result["errors"] = errors
    return result

if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--require-package", action="store_true")
    p.add_argument("--check-browser", action="store_true")
    a = p.parse_args()
    r = check(require_package=a.require_package, check_browser=a.check_browser)
    print(json.dumps(r, ensure_ascii=False))
    sys.exit(0 if r["ok"] else 1)
