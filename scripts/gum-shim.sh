#!/usr/bin/env bash
# Compatibility entry; canonical implementation is under scripts/manage/.
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/manage/gum-shim.sh" "$@"
