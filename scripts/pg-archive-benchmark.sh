#!/usr/bin/env bash
# Compatibility entry point. Canonical implementation: scripts/backup/pg-archive-benchmark.sh
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/backup/pg-archive-benchmark.sh" "$@"
