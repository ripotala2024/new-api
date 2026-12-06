#!/usr/bin/env bash
# Compatibility entry point. Canonical implementation: scripts/maintenance/pg-cleanup-keep-zy.sh
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/maintenance/pg-cleanup-keep-zy.sh" "$@"
