#!/usr/bin/env bash
# Compatibility launcher for the offline ranking-lab validators.
#
# Keep this wrapper deliberately boring: passing an absolute Python script
# path avoids the historical ``python -I -c ... runpy`` argument shift that
# made runpy try to open ``/-c`` on the first invocation.
set -Eeuo pipefail

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
exec python3 -I "$SCRIPT_DIR/validate.py" "$@"
