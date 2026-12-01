#!/usr/bin/env bash
# Compatibility launcher for the complete offline Phase 3 check.
#
# With no command, run the deterministic built-in fixture.  A command (for
# example ``g1-g2`` or ``phase3-real --events export.json``) is forwarded to
# validate.py unchanged.  Options without a command are treated as fixture
# options for compatibility with the short mirror command.
set -Eeuo pipefail

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"

if (( $# == 0 )); then
  set -- phase3-fixture
elif [[ "$1" == -* ]]; then
  set -- phase3-fixture "$@"
fi

exec python3 -I "$SCRIPT_DIR/validate.py" "$@"
