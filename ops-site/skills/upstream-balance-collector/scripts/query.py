#!/usr/bin/env python3
"""Single-shot, deterministic, operator-only collector; never invokes a model."""
import argparse
import datetime as dt
import hashlib
import json
import os
import pathlib
import re
import sys
import tempfile
from protocols import CollectError, PATHS, origin, query as protocol_query
from browser_query import extract as browser_query

REF = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_.:-]{0,119}$")
HUMAN = {"auth_expired","captcha","mfa","account_mismatch"}
FIELDS = ("today", "week", "month", "total")

def configuration(raw):
    if len(raw) > 32768:
        raise CollectError("forbidden")
    c = json.loads(raw)
    allowed = {"target_id","account_ref","site_type","base_url","allowed_origins",
               "expected_currency","user_id","profile","adapter","account_binding_verified",
               "timeout_seconds"}
    required = {"target_id","account_ref","site_type","base_url","allowed_origins","expected_currency"}
    if not isinstance(c, dict) or set(c)-allowed or required-set(c):
        raise CollectError("forbidden")
    if not all(isinstance(c[k], str) and REF.fullmatch(c[k]) for k in ("target_id","account_ref")):
        raise CollectError("forbidden")
    if c["site_type"] not in (*PATHS,"rpa"):
        raise CollectError("tool_unavailable")
    if c["expected_currency"] not in ("CNY","USD","CREDIT"):
        raise CollectError("currency_mismatch")
    origins = c["allowed_origins"]
    if not isinstance(origins, list) or not 1 <= len(origins) <= 10 or any(not isinstance(x,str) or origin(x) != x for x in origins):
        raise CollectError("forbidden")
    if origin(c["base_url"]) not in origins:
        raise CollectError("forbidden")
    if type(c.get("account_binding_verified",False)) is not bool:
        raise CollectError("forbidden")
    timeout = c.get("timeout_seconds",30)
    if type(timeout) is not int or not 1 <= timeout <= 120:
        raise CollectError("forbidden")
    return c

def receipt(directory, evidence):
    # Store only minimal, selected response-field evidence; never full body or key.
    # Directory must be pre-provisioned, isolated from the model.
    directory = pathlib.Path(directory)
    if not directory.is_dir():
        raise CollectError("unverified")
    blob = json.dumps(evidence, ensure_ascii=False, sort_keys=True, separators=(",",":"), allow_nan=False).encode()
    ref = hashlib.sha256(blob).hexdigest()
    fd, name = tempfile.mkstemp(prefix=".receipt-", dir=directory)
    try:
        with os.fdopen(fd,"wb") as f:
            f.write(blob)
        os.replace(name,directory/(ref+".json"))
    finally:
        if os.path.exists(name):
            os.unlink(name)
    return "sha256:"+ref

def run(c, token="", evidence_dir=None, *, browser_backend=None):
    result = dict(version="1",status="candidate",target_id=c["target_id"],account_ref=c["account_ref"],
                  site_type=c["site_type"],account_verified=False,source="none",balance=None,
                  currency=None,balance_kind="unknown",today=None,week=None,month=None,total=None,
                  windows={},evidence=[],collected_at=None,error_code="unverified",
                  human_action_required=False,recipe_ref=None)
    try:
        timeout = c.get("timeout_seconds",30)
        if c["site_type"] == "rpa":
            if token:
                raise CollectError("forbidden")
            value, observations = browser_query(c, timeout, backend=browser_backend)
            # Retain the observed zero as a receipt, not a confirmed balance.
            result.update(source="legacy_rpa",balance=value if value != 0 else None)
            result["evidence"].append(dict(kind="receipt",artifact_ref=None,field="balance",amount=value,
                                           currency=None,raw_excerpt="legacy field; explicit source unverified",account_verified=False))
            for field, amount in observations.items():
                result["evidence"].append(dict(kind="receipt",artifact_ref=None,field=field,amount=amount,
                                               currency=None,raw_excerpt="legacy field; window unverified",account_verified=False))
            if evidence_dir:
                # Store only the numeric candidate receipt and the version of the
                # actual fixed adapter; never the page, token, or session storage.
                path = pathlib.Path(__file__).resolve().parent / "browser" / (c["adapter"] + ".js")
                ref = receipt(evidence_dir, dict(target_id=c["target_id"],account_ref=c["account_ref"],
                              site_type="rpa",adapter=c["adapter"],adapter_sha256=hashlib.sha256(path.read_bytes()).hexdigest(),
                              collected_at=dt.datetime.now(dt.timezone.utc).isoformat(),evidence=result["evidence"]))
                for item in result["evidence"]:
                    item["artifact_ref"] = ref
        else:
            value, currency, kind, excerpt = protocol_query(c,token,timeout)
            result.update(source="approved_protocol",balance=value,currency=currency,balance_kind=kind)
            verified = c.get("account_binding_verified",False) is True
            # Account binding is an operator attestation, never a model-provided flag.
            proof = dict(kind="api",artifact_ref=None,field="balance",amount=value,currency=currency,
                         raw_excerpt=excerpt,account_verified=verified)
            if verified and evidence_dir and kind != "unknown":
                document = dict(target_id=c["target_id"],account_ref=c["account_ref"],site_type=c["site_type"],
                                collected_at=dt.datetime.now(dt.timezone.utc).isoformat(),evidence=proof)
                proof["artifact_ref"] = receipt(evidence_dir,document)
                result.update(status="success",account_verified=True,error_code=None)
            result["evidence"].append(proof)
    except CollectError as exc:
        human = exc.code in HUMAN
        result.update(status="human_required" if human else "failed",error_code=exc.code,
                      human_action_required=human,balance=None,currency=None,balance_kind="unknown",evidence=[])
    result["collected_at"] = dt.datetime.now(dt.timezone.utc).isoformat()
    return result

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--evidence-dir", help="Operator-owned existing receipt directory")
    p.add_argument("--list", action="store_true", help="Print supported deterministic providers")
    args = p.parse_args()
    if args.list:
        manifest = json.loads((pathlib.Path(__file__).resolve().parent/"browser/manifest.json").read_text())
        print(json.dumps({"protocols":sorted(PATHS),"browser":sorted(manifest["adapters"])}))
        return 0
    try:
        c = configuration(sys.stdin.buffer.read(32769))
        result = run(c, os.environ.get("BALANCE_SKILL_TOKEN",""), args.evidence_dir)
        print(json.dumps(result,ensure_ascii=False,allow_nan=False))
        return 0 if result["status"] == "success" else 3 if result["status"] == "candidate" else 4
    except (CollectError, ValueError, TypeError, KeyError, OSError, AttributeError):
        print("collector configuration or execution failed",file=sys.stderr)
        return 2

if __name__ == "__main__":
    sys.exit(main())
