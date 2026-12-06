#!/usr/bin/env python3
"""Compatibility entry point; canonical implementation: scripts/diagnostics/check_claude_latency.py."""
import os
import sys
from pathlib import Path

if __name__ == "__main__":
    script = Path(__file__).resolve().parent / "diagnostics/check_claude_latency.py"
    os.execv(sys.executable, [sys.executable, str(script), *sys.argv[1:]])
