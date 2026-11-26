#!/usr/bin/env bash
# Compatibility launcher; the implementation lives under scripts/backup/.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec bash "$SCRIPT_DIR/backup/pg-archive-benchmark.sh" "$@"
