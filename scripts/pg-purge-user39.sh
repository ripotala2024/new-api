#!/usr/bin/env bash
# Compatibility entry point. Canonical implementation: scripts/maintenance/pg-purge-user39.sh
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/maintenance/pg-purge-user39.sh" "$@"
