#!/usr/bin/env python3
"""Stable command-line entry point for the offline Phase 3 validators.

The mirror validation bundle used a small shell launcher that attempted to
embed ``runpy`` in ``python -I -c``.  When the code argument was dropped by a
shell wrapper, ``runpy`` received the literal ``-c`` as its script path and
failed with ``FileNotFoundError: .../-c``.  This entry point is intentionally a
real Python file.  The launchers pass its absolute path directly to Python,
and this module imports the validators by absolute directory, so neither
``PYTHONPATH`` nor positional ``-c``/``runpy`` arguments are involved.

This is an offline compatibility entry point only.  It does not open
PostgreSQL, DuckDB, Redis, or an online new-api endpoint.
"""

from __future__ import annotations

import argparse
import pathlib
import sys
from collections.abc import Sequence
from typing import Callable


ROOT = pathlib.Path(__file__).resolve().parent
# ``python -I`` deliberately ignores PYTHONPATH.  Insert the validator
# directory explicitly so the Phase 3 modules can import each other while the
# wrapper is run from any working directory.
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))


Command = Callable[[list[str] | None], int]


def _usage_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog=pathlib.Path(sys.argv[0]).name,
        description="离线 Phase 3 验证兼容入口（不连接 PG/Redis/在线服务）",
    )
    parser.add_argument(
        "command",
        nargs="?",
        choices=("g1-g2", "phase3-fixture", "phase3-real", "h3"),
        help=(
            "g1-g2 运行 G1/G2；phase3-fixture 运行内置夹具；"
            "phase3-real 运行 JSON/JSONL 事件；h3 单独运行 H3"
        ),
    )
    parser.add_argument("args", nargs=argparse.REMAINDER, help="传递给对应验证器的参数")
    return parser


def _has_option(args: Sequence[str], name: str) -> bool:
    return any(value == name or value.startswith(name + "=") for value in args)


def _append_default_output(args: list[str], default_name: str) -> list[str]:
    """Keep the compatibility commands useful with their short form.

    The underlying validators require ``--output``.  The original mirror
    launcher supplied a default artifact location, so retain that behaviour
    while respecting an explicit output path.  ``--help`` must be forwarded
    untouched so argparse in the target validator can print its own help.
    """

    if _has_option(args, "--output") or "--help" in args:
        return args
    return [*args, "--output", f"artifacts/ranking/phase3/{default_name}"]


def _load_main(module_name: str) -> Command:
    # Imports happen only after command parsing.  This keeps ``validate.py
    # --help`` fast and means the compatibility wrapper remains dependency-free
    # just like the validators themselves.
    module = __import__(module_name, fromlist=["main"])
    main = getattr(module, "main", None)
    if not callable(main):  # pragma: no cover - protects future module edits
        raise RuntimeError(f"{module_name} does not expose main(argv)")
    return main


def dispatch(command: str, args: list[str]) -> int:
    """Dispatch one compatibility command to its real validator."""

    if command == "g1-g2":
        return _load_main("phase3_gg")(_append_default_output(args, "g-report.json"))
    if command == "h3":
        return _load_main("phase3_h3")(_append_default_output(args, "h3-report.json"))
    if command == "phase3-fixture":
        return _load_main("phase3_incremental")(_append_default_output(args, "phase3-report.json"))
    if command == "phase3-real":
        # The real-mirror runner has its own scale/matrix/incremental
        # subcommands.  Keep those arguments intact; the legacy ``--events``
        # form remains an alias for the dependency-free incremental validator.
        if not args or args[0] in {"scale", "matrix", "incremental"}:
            return _load_main("phase3_real")(args or ["--help"])
        if args == ["--help"] or args == ["-h"]:
            return _load_main("phase3_real")(["--help"])
        # A real run must name the mirror export.  Without this guard a typo
        # silently runs the synthetic fixture and produces misleading evidence.
        if "--help" not in args and not _has_option(args, "--events"):
            raise SystemExit("phase3-real requires --events PATH (JSON array, JSONL, or {events: [...]})")
        return _load_main("phase3_incremental")(_append_default_output(args, "phase3-report.json"))
    raise AssertionError(f"unhandled command: {command}")  # pragma: no cover


def main(argv: list[str] | None = None) -> int:
    raw = list(sys.argv[1:] if argv is None else argv)
    if not raw or raw == ["--help"] or raw == ["-h"]:
        parser = _usage_parser()
        parser.print_help()
        return 0

    command = raw[0]
    if command in {"-h", "--help"}:
        _usage_parser().print_help()
        return 0
    if command not in {"g1-g2", "phase3-fixture", "phase3-real", "h3"}:
        parser = _usage_parser()
        parser.error(f"未知命令: {command}")
    return dispatch(command, raw[1:])


if __name__ == "__main__":
    raise SystemExit(main())
