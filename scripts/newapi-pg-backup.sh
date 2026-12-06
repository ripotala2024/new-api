#!/usr/bin/env bash
# Compatibility entry point. Canonical implementation: scripts/backup/newapi-pg-backup.sh
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/backup/newapi-pg-backup.sh" "$@"
