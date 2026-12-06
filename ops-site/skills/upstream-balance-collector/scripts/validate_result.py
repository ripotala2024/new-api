#!/usr/bin/env python3
"""Offline semantic precheck, NOT evidence authentication or a write gate."""
import datetime as dt
import json
import math
import sys
from zoneinfo import ZoneInfo

FIELDS = ("balance", "today", "week", "month", "total")
KINDS = {"today": "calendar_day", "week": "rolling_7_days",
         "month": "calendar_month", "total": "lifetime"}
CURRENCIES = {"USD", "CNY", "CREDIT"}
LIMIT = 10**9


def amount_ok(value):
    return (type(value) in (int, float) and -LIMIT <= value <= LIMIT
            and math.isfinite(value))


def instant(value):
    if not isinstance(value, str):
        raise ValueError("invalid timestamp")
    result = dt.datetime.fromisoformat(value.replace("Z", "+00:00"))
    if result.tzinfo is None:
        raise ValueError("timezone offset required")
    return result


def matching_window(field, window, collected):
    """Accept only declared windows with consistent bounds, not approximations."""
    if window["kind"] != KINDS[field]:
        return False
    zone = ZoneInfo(window["timezone"])
    end = instant(window["end"])
    if end > collected:
        return False
    local_end = end.astimezone(zone)
    if field == "total" and window["start"] is None:
        return True
    start = instant(window["start"])
    if start > end:
        return False
    local_start = start.astimezone(zone)
    if field in ("today", "month"):
        beginning = local_end.replace(hour=0, minute=0, second=0, microsecond=0)
        if field == "month":
            beginning = beginning.replace(day=1)
        return local_start == beginning
    if field == "week":
        # Exact rolling 7*24h, not an arbitrary calendar week or partial month.
        return end - start == dt.timedelta(days=7)
    return True


def check(request, result):
    """Reject unsafe success claims. A pass still requires trusted host proof."""
    failures = []
    try:
        for key in ("version", "target_id", "account_ref", "site_type"):
            if result[key] != request[key]:
                failures.append("request/result mismatch: " + key)
        status = result["status"]
        if status not in {"success", "candidate", "human_required", "failed"}:
            failures.append("invalid status")
        if result["human_action_required"] is not (status == "human_required"):
            failures.append("invalid human action flag")
        for field in FIELDS:
            value = result[field]
            if value is not None and (not amount_ok(value) or field not in request["fields"]):
                failures.append("invalid/unrequested amount: " + field)
            if status in {"failed", "human_required"} and value is not None:
                failures.append("failure must not contain amount: " + field)
        if status != "success":
            return failures
        collected = instant(result["collected_at"])
        currency = result["currency"]
        if currency not in CURRENCIES or (request["expected_currency"] is not None and currency != request["expected_currency"]):
            failures.append("currency mismatch")
        kind = result["balance_kind"]
        if kind not in {"available", "subscription_remaining", "credits"} or (kind == "credits") != (currency == "CREDIT"):
            failures.append("balance meaning mismatch")
        if (result["account_verified"] is not True or result["error_code"] is not None
                or result["source"] not in {"browser_dom", "browser_api", "approved_protocol"}
                or not amount_ok(result["balance"])):
            failures.append("unverified success")
        for field in FIELDS:
            value = result[field]
            if value is None:
                continue
            if not any(e["kind"] in {"dom", "api"} and e["field"] == field
                       and e["account_verified"] is True and e["currency"] == currency
                       and amount_ok(e["amount"]) and e["amount"] == value
                       and isinstance(e["artifact_ref"], str) and bool(e["artifact_ref"].strip())
                       and isinstance(e["raw_excerpt"], str) and bool(e["raw_excerpt"].strip())
                       for e in result["evidence"]):
                failures.append("missing matching evidence: " + field)
            if field != "balance" and not matching_window(field, result["windows"][field], collected):
                failures.append("invalid window: " + field)
    except (KeyError, TypeError, ValueError, OverflowError):
        failures.append("malformed result or request")
    return failures


def main():
    if len(sys.argv) != 3:
        print("usage: validate_result.py request.json result.json", file=sys.stderr)
        return 2
    try:
        with open(sys.argv[1], encoding="utf-8") as f:
            request = json.load(f)
        with open(sys.argv[2], encoding="utf-8") as f:
            result = json.load(f)
        failures = check(request, result)
    except (OSError, ValueError):
        failures = ["invalid JSON input"]
    print(json.dumps({"semantic_precheck": not failures,
                      "errors": failures, "trusted_evidence_verified": False}))
    return int(bool(failures))


if __name__ == "__main__":
    sys.exit(main())
