#!/usr/bin/env bash
# Compatibility entry point. Canonical implementation: scripts/backup/cos-backup.sh
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/backup/cos-backup.sh" "$@"
