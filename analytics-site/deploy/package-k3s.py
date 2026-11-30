#!/usr/bin/env python3
"""Build or verify the public, reproducible K3s distribution archive."""
import argparse
import io
from pathlib import Path
import stat
import sys
import zipfile

ROOT = Path(__file__).resolve().parent
NAMES = [
    "README.md",
    "config-access.yaml",
    "configmap.yaml",
    "generate-secret.py",
    "ingress.example.yaml",
    "install.py",
    "install.sh",
    "installer_tui.py",
    "redis.yaml",
    "requirements-tui.txt",
    "secret.example.yaml",
    "service.yaml",
    "statefulset.yaml",
    "test-install.py"
]
TARGET = ROOT / 'k3s-install.zip'

def build():
    output = io.BytesIO()
    with zipfile.ZipFile(output, 'w', compression=zipfile.ZIP_STORED) as archive:
        for name in NAMES:
            path = ROOT / 'k3s' / name
            if path.is_symlink() or not path.is_file():
                raise ValueError('Missing or unsafe public template: ' + name)
            info = zipfile.ZipInfo('k3s/' + name, (1980, 1, 1, 0, 0, 0))
            info.create_system = 3
            info.create_version = 20
            info.extract_version = 20
            info.compress_type = zipfile.ZIP_STORED
            permissions = 0o755 if name.endswith(('.sh', '.py')) else 0o644
            info.external_attr = (stat.S_IFREG | permissions) << 16
            data = path.read_bytes()
            if name.endswith('.py'):
                # Validate every Python entry before publishing the ZIP.
                compile(data, str(path), 'exec')
            archive.writestr(info, data)
    return output.getvalue()

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true', help='Fail if the committed ZIP is stale')
    args = parser.parse_args()
    expected = build()
    if args.check:
        if not TARGET.is_file() or TARGET.read_bytes() != expected:
            sys.exit('K3s package stale: run python3 analytics-site/deploy/package-k3s.py and commit the ZIP')
        print('K3s package matches all public templates')
    else:
        TARGET.write_bytes(expected)
        print(f'{TARGET} ({len(expected)} bytes, {len(NAMES)} files)')

if __name__ == '__main__':
    main()
