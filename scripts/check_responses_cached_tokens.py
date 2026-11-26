#!/usr/bin/env python3
"""Compatibility launcher for the reorganized diagnostics scripts."""
from pathlib import Path
import runpy
import sys

_target = Path(__file__).resolve().parent / "diagnostics" / "check_responses_cached_tokens.py"
sys.argv[0] = str(_target)
runpy.run_path(str(_target), run_name="__main__")
