#!/usr/bin/env python3
"""Deterministic, conservative redaction for Kubernetes diagnostics.

The collector never calls ``kubectl get secret`` and never reads a process
environment wholesale.  This helper is a second boundary for ConfigMap,
PodSpec, event, and log output.  It is intentionally dependency-free.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import sys
from typing import Any

VERSION = "redact-v1"

SENSITIVE_KEY = re.compile(
    r"(?i)(?:^|[_-])(password|passwd|secret|token|access[_-]?token|refresh[_-]?token|"
    r"session[_-]?token|api[_-]?key|authorization|cookie|master[_-]?key|access[_-]?key|"
    r"secret[_-]?key|private[_-]?key|credential|dsn|url|uri|signature|sig)$"
)
IDENTIFIER_KEYS = {
    "name", "namespace", "pod", "podname", "pod_name", "node", "nodename",
    "node_name", "uid", "poduid", "pod_uid", "host", "hostname", "hostip",
    "podip", "ip", "containerid", "container_id", "imageid", "resourceversion",
}

PEM_RE = re.compile(r"-----BEGIN [^-]+-----.*?-----END [^-]+-----", re.I | re.S)
BEARER_RE = re.compile(r"(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+")
URL_USERINFO_RE = re.compile(r"(?i)(://[^/@\s]*:)[^@/\s]+@")
QUERY_SECRET_RE = re.compile(
    r"(?i)([?&](?:token|access[_-]?token|refresh[_-]?token|session[_-]?token|secret|password|passwd|api[_-]?key|signature|sig|access[_-]?key)=)[^&#\s]+"
)
SECRET_NAME = (
    r"(?:password|passwd|secret|token|access[_-]?token|refresh[_-]?token|session[_-]?token|"
    r"api[_-]?key|authorization|cookie|master[_-]?key|access[_-]?key|private[_-]?key|credential|"
    r"dsn|signature|sig|[A-Z][A-Z0-9_]*(?:PASSWORD|PASSWD|SECRET|TOKEN|API[_-]?KEY|ACCESS[_-]?KEY|"
    r"PRIVATE[_-]?KEY|DSN|REDIS_URL|PG_DSN))"
)
# Text logs and `kubectl describe` output can contain either JSON-like quoted
# values or shell-style unquoted values.  Redact quoted values first so a
# password containing spaces is not truncated at the first whitespace.
KEY_PREFIX = rf"(?<![A-Za-z0-9_])[\"']?{SECRET_NAME}[\"']?\s*[:=]\s*"
QUOTED_KEY_VALUE_RE = re.compile(
    rf"(?is)({KEY_PREFIX})([\"'])(?:(?!\2).|\\.)*\2"
)
UNQUOTED_KEY_VALUE_RE = re.compile(
    rf"(?i)({KEY_PREFIX})([\"']?)[^\s,;}}\"']+"
)
DOUBLE_QUOTED_KEY_VALUE_RE = re.compile(
    rf"(?i)((?<![A-Za-z0-9_])[\"']?{SECRET_NAME}[\"']?\s*[:=]\s*\")([^\"\\]|\\.)*(\")"
)
SINGLE_QUOTED_KEY_VALUE_RE = re.compile(
    rf"(?i)((?<![A-Za-z0-9_])[\"']?{SECRET_NAME}[\"']?\s*[:=]\s*')([^'\\]|\\.)*(')"
)
IP_RE = re.compile(r"(?<![\w.])(?:\d{1,3}\.){3}\d{1,3}(?![\w.])")


def stable_id(value: str) -> str:
    return "<id:" + hashlib.sha256(value.encode("utf-8", "replace")).hexdigest()[:12] + ">"


def redact_text(value: str, anonymize: bool = True) -> str:
    value = PEM_RE.sub("<redacted-pem>", value)
    value = BEARER_RE.sub(lambda m: m.group(1) + " <redacted>", value)
    value = URL_USERINFO_RE.sub(r"\1<redacted>@", value)
    value = QUERY_SECRET_RE.sub(r"\1<redacted>", value)
    value = DOUBLE_QUOTED_KEY_VALUE_RE.sub(r"\1<redacted>\3", value)
    value = SINGLE_QUOTED_KEY_VALUE_RE.sub(r"\1<redacted>\3", value)
    value = QUOTED_KEY_VALUE_RE.sub(r"\1\2<redacted>\2", value)
    value = UNQUOTED_KEY_VALUE_RE.sub(r"\1\2<redacted>", value)
    if anonymize:
        identifiers = [item for item in os.environ.get("ANALYTICS_DIAG_IDENTIFIERS", "").splitlines() if item]
        for identifier in sorted(set(identifiers), key=len, reverse=True):
            value = value.replace(identifier, stable_id(identifier))
        value = IP_RE.sub(lambda m: stable_id(m.group(0)), value)
    return value


def is_sensitive_key(key: str) -> bool:
    normalized = key.replace(".", "_").replace("/", "_")
    return bool(SENSITIVE_KEY.search(normalized))


def redact_obj(value: Any, key: str | None = None, anonymize: bool = True) -> Any:
    if key and is_sensitive_key(key):
        return "<redacted>"
    if isinstance(value, dict):
        out = {}
        # Kubernetes env entries carry the sensitive name in one field and the
        # value in another.  Redact the value even though the literal key is
        # merely "value".
        env_name = str(value.get("name", ""))
        for k, v in value.items():
            if is_sensitive_key(str(k)):
                out[k] = "<redacted>"
            elif env_name and is_sensitive_key(env_name) and str(k) == "value":
                out[k] = "<redacted>"
            elif anonymize and str(k).lower().replace("-", "_") in IDENTIFIER_KEYS:
                out[k] = stable_id(str(v)) if v not in (None, "", []) else v
            else:
                out[k] = redact_obj(v, str(k), anonymize)
        return out
    if isinstance(value, list):
        return [redact_obj(v, key, anonymize) for v in value]
    if isinstance(value, str):
        return redact_text(value, anonymize)
    return value


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--json", action="store_true", dest="json_input")
    parser.add_argument("--no-anonymize-identifiers", action="store_true")
    args = parser.parse_args()
    raw = sys.stdin.read()
    anonymize = not args.no_anonymize_identifiers
    if args.json_input:
        try:
            parsed = json.loads(raw)
        except json.JSONDecodeError:
            # Keep the shape useful without ever returning the raw input.
            sys.stdout.write(json.dumps({"redaction_error": "invalid-json"}, ensure_ascii=False))
            return 2
        sys.stdout.write(json.dumps(redact_obj(parsed, anonymize=anonymize), ensure_ascii=False, indent=2) + "\n")
    else:
        sys.stdout.write(redact_text(raw, anonymize))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
