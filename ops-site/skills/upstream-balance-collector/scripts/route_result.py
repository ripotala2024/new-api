#!/usr/bin/env python3
"""Route sanitized collector results; never authenticate evidence or authorize writes."""
import argparse
import json
import pathlib
import sys

from validate_result import FIELDS, check

HUMAN = {"auth_expired", "captcha", "mfa", "account_mismatch"}
TRANSIENT = {"network", "rate_limited", "timeout"}
DIAGNOSE = {"adapter_failed", "data_missing", "currency_mismatch",
            "window_mismatch", "unverified"}
OPERATOR = {"tool_unavailable", "internal"}


def decision(action, reason, mode=None, missing=()):
    return {"action": action, "reason": reason, "expert_mode": mode,
            "missing_fields": list(missing), "trusted_evidence_verified": False,
            "write_authorized": False}


def route(request, result, *, anomaly=False, require_all_fields=False):
    """The trusted caller supplies schema-validated, sanitized inputs and policy flags.

    verify = deterministic verifier first; call an expert only if still necessary.
    diagnose = bounded expert diagnosis. learn is never started automatically.
    review = return to trusted operator, NOT automatic success/write approval.
    """
    invalid = decision("stop", "invalid_contract")
    try:
        fields = request["fields"]
        if (not isinstance(request, dict) or not isinstance(result, dict)
                or request["version"] != "1" or not isinstance(fields, list)
                or "balance" not in fields
                or any(type(field) is not str or field not in FIELDS for field in fields)
                or len(set(fields)) != len(fields) or check(request, result)):
            return invalid
        status, error = result["status"], result["error_code"]
        if error is not None and type(error) is not str:
            return invalid
        missing = [field for field in fields if result[field] is None]
        if status == "human_required":
            return decision("human", error) if error in HUMAN else invalid
        if error in HUMAN:
            return invalid
        if status == "success":
            if error is not None:
                return invalid
            if anomaly:
                return decision("verify", "operator_anomaly", "verify", missing)
            if require_all_fields and missing:
                return decision("verify", "requested_fields_missing", "verify", missing)
            return decision("review", "collector_success", missing=missing)
        if status == "candidate":
            if error not in DIAGNOSE:
                return invalid
            return decision("verify", error, "verify", missing)
        if status != "failed":
            return invalid
        if error in TRANSIENT:
            return decision("retry", error)
        if error in OPERATOR:
            return decision("review", error)
        if error in DIAGNOSE:
            return decision("diagnose", error, "diagnose")
        if error == "forbidden":
            return decision("stop", error)
        return invalid
    except (KeyError, TypeError, ValueError, AttributeError, OverflowError):
        return invalid


def load(path):
    with pathlib.Path(path).open("rb") as stream:
        raw = stream.read(65537)
    if len(raw) > 65536:
        raise ValueError("input too large")
    return json.loads(raw)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("request")
    parser.add_argument("result")
    parser.add_argument("--anomaly", action="store_true")
    parser.add_argument("--require-all-fields", action="store_true")
    args = parser.parse_args()
    try:
        output = route(load(args.request), load(args.result),
                       anomaly=args.anomaly, require_all_fields=args.require_all_fields)
    except (OSError, ValueError):
        output = decision("stop", "invalid_contract")
    print(json.dumps(output, ensure_ascii=False))
    return 2 if output["reason"] == "invalid_contract" else 0


if __name__ == "__main__":
    sys.exit(main())
