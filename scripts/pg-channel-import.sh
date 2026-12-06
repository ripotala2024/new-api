#!/usr/bin/env bash
# Compatibility entry point. Canonical implementation: scripts/database/pg-channel-import.sh
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/database/pg-channel-import.sh" "$@"
