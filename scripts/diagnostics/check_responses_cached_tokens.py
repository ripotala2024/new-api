#!/usr/bin/env python3
"""Check whether Responses stream completed events include cached_tokens.

This script intentionally uses only Python standard library modules.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import urllib.error
import urllib.request


def build_payload(args: argparse.Namespace) -> dict:
    return {
        "model": args.model,
        "input": args.input,
        "stream": True,
    }


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description=(
            "Call /v1/responses with stream=true and verify whether "
            "response.completed contains usage.input_tokens_details.cached_tokens."
        )
    )
    parser.add_argument(
        "--base-url",
        default=os.getenv("NEW_API_BASE_URL", "http://127.0.0.1:3000"),
        help="API base URL, default: NEW_API_BASE_URL or http://127.0.0.1:3000",
    )
    parser.add_argument(
        "--api-key",
        default=os.getenv("NEW_API_API_KEY") or os.getenv("OPENAI_API_KEY"),
        help="API key, default: NEW_API_API_KEY or OPENAI_API_KEY",
    )
    parser.add_argument(
        "--model",
        default=os.getenv("NEW_API_MODEL", "gpt-5.5"),
        help="Model name, default: NEW_API_MODEL or gpt-5.5",
    )
    parser.add_argument(
        "--input",
        default="hello",
        help="Responses input text, default: hello",
    )
    parser.add_argument(
        "--save",
        default="",
        help="Optional path to save raw SSE data lines.",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=120,
        help="Request timeout seconds, default: 120",
    )
    return parser.parse_args()


def responses_url(base_url: str) -> str:
    return base_url.rstrip("/") + "/v1/responses"


def print_usage_details(event: dict) -> int:
    usage = ((event.get("response") or {}).get("usage") or {})
    details = usage.get("input_tokens_details")
    print("response.completed usage:")
    print(json.dumps(usage, ensure_ascii=False, indent=2, sort_keys=True))

    if details is None:
        print("FAIL: missing input_tokens_details")
        return 2
    if not isinstance(details, dict):
        print("FAIL: input_tokens_details is not an object")
        return 2
    if "cached_tokens" not in details:
        print("FAIL: missing input_tokens_details.cached_tokens")
        return 2

    print(f"PASS: cached_tokens present: {details.get('cached_tokens')}")
    return 0


def stream_events(req: urllib.request.Request, timeout: float, save_path: str):
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        status = getattr(resp, "status", None)
        if status and status >= 400:
            raise RuntimeError(f"HTTP status {status}")

        save_file = open(save_path, "w", encoding="utf-8") if save_path else None
        try:
            for raw_line in resp:
                line = raw_line.decode("utf-8", errors="replace").strip()
                if not line or not line.startswith("data:"):
                    continue

                data = line[len("data:") :].strip()
                if save_file:
                    save_file.write(data + "\n")
                if data == "[DONE]":
                    continue

                try:
                    event = json.loads(data)
                except json.JSONDecodeError as exc:
                    print(f"WARN: invalid JSON event: {exc}: {data[:200]}")
                    continue

                event_type = event.get("type")
                if event_type:
                    print(f"event: {event_type}")
                yield event
        finally:
            if save_file:
                save_file.close()


def main() -> int:
    args = parse_args()
    if not args.api_key:
        print("FAIL: missing API key. Set NEW_API_API_KEY or pass --api-key.")
        return 2

    body = json.dumps(build_payload(args)).encode("utf-8")
    req = urllib.request.Request(
        responses_url(args.base_url),
        data=body,
        headers={
            "Authorization": "Bearer " + args.api_key,
            "Content-Type": "application/json",
        },
        method="POST",
    )

    completed_seen = False
    try:
        for event in stream_events(req, args.timeout, args.save):
            if event.get("type") == "response.completed":
                completed_seen = True
                return print_usage_details(event)
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        print(f"FAIL: HTTP {exc.code}: {body[:2000]}")
        return 2
    except urllib.error.URLError as exc:
        print(f"FAIL: request error: {exc}")
        return 2
    except KeyboardInterrupt:
        print("FAIL: interrupted")
        return 130

    if not completed_seen:
        print("FAIL: stream ended before response.completed")
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
