#!/usr/bin/env bash
# Compatibility entry point. Canonical implementation: scripts/maintenance/pg-migrate-exclude-zy.sh
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/maintenance/pg-migrate-exclude-zy.sh" "$@"
