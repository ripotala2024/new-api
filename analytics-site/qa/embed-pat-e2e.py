#!/usr/bin/env python3
"""Fixed-source receipt, real PG/Redis/HTTP regression on disposable CI only."""
import json
import os
import urllib.error
import urllib.request

BASE = os.environ.get("ANALYTICS_EMBED_E2E_BASE", "http://127.0.0.1:3004")
assert BASE == "http://127.0.0.1:3004", "fixture loopback only"
API = "/api/analytics/v1"
PARENT = "https://ops.example.test"

def call(path, method="GET", body=None, headers=None, expected=200):
    h = {"X-Analytics-Action": "1", **(headers or {})}
    raw = None
    if body is not None:
        h["Content-Type"] = "application/json"
        raw = json.dumps(body).encode()
    req = urllib.request.Request(BASE + API + path, data=raw, method=method, headers=h)
    try:
        resp = urllib.request.urlopen(req, timeout=10)
    except urllib.error.HTTPError as error:
        resp = error
    with resp:
        assert resp.status == expected, (path, resp.status, expected)
        return json.loads(resp.read())

def issue(raw, uid=105, page="bills", write=False, parent=PARENT, expected=200):
    return call("/embed/ticket", "POST", {"page": page, "parent_origin": parent, "bill_write": write},
                {"Authorization": "Bearer " + raw, "New-Api-User": str(uid)}, expected)

def receipt(c):
    return "aeg_" + c * 64

def session(grant, page="bills"):
    data = call("/embed/session", "POST", {"skey": grant["ticket"], "frame": grant["frame"], "page": page})
    return {"X-Analytics-Embed": "1", "X-Analytics-Embed-Frame": grant["frame"], "X-Analytics-Embed-Session": data["session"]}

issue("e5555555555555555555555555555555", expected=403)
issue("nap_" + "a" * 43, expected=403)
issue(receipt("9"), expected=403)
issue(receipt("a"), uid=101, expected=403)
issue(receipt("a"), page="logs", expected=403)
issue(receipt("a"), parent="https://other.example.test", expected=403)
issue(receipt("a"), write=True, expected=403)
read = session(issue(receipt("a")))
assert call("/me", headers=read)["role"] == "embed-readonly"
assert isinstance(call("/bills", headers=read), list)
issue(receipt("a"), expected=401)
for method, path in (("POST", "/bills"), ("POST", "/bills/missing/cancel"),
                     ("POST", "/bills/missing/void"), ("DELETE", "/bills/missing")):
    call(path, method, {} if method == "POST" else None, read, 403)
write = session(issue(receipt("b"), write=True))
assert call("/me", headers=write)["role"] == "embed-bill-write"
assert isinstance(call("/bills", headers=write), list)
# Real PG checks: expired/revoked token, modified scope, demoted/disabled/deleted
# owner, changed auth version, expired grant, mismatched token fingerprint.
for char, uid, wants_write in (("c",105,False),("d",105,False),("e",105,True),
                              ("f",101,False),("0",103,False),("1",104,False),
                              ("2",105,False),("3",105,False),("4",105,False)):
    issue(receipt(char), uid=uid, write=wants_write, expected=403)
issue(receipt("5"), uid=101, page="error-governance", expected=403)
normal = session(issue(receipt("6"), page="overview"), "overview")
assert call("/me", headers=normal)["role"] == "embed-readonly"
print("PASS: real source PG, retired legacy, receipt binding/replay, read/write fences and live revocation")
