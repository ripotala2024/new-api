"""Portable deterministic protocol collector. No model, third-party SDK or browser."""
import json
import urllib.error
import urllib.request
from urllib.parse import urlsplit
from decimal import Decimal, DecimalException

PATHS = {"new-api": "/api/user/self", "sub2api": "/v1/usage",
         "kimi": "/v1/users/me/balance", "teamo": "/v1/billing/balance",
         "kiro": "/api/slots/balances", "tinsura": "/api/v1/balance"}
CURRENCIES = {"new-api":"USD", "sub2api":"USD", "kimi":"CNY", "kiro":"CREDIT", "tinsura":"USD"}

class CollectError(Exception):
    def __init__(self, code):
        super().__init__(code)
        self.code = code

def origin(url):
    try:
        u = urlsplit(url)
        if u.scheme not in ("http", "https") or not u.hostname or u.username is not None or u.password is not None:
            raise ValueError()
        # Reject userinfo, whitespace, backslash and malformed port.
        if any(ord(x) <= 32 or x == "\\" for x in url):
            raise ValueError()
        _ = u.port
        return u.scheme + "://" + u.netloc.lower()
    except (ValueError, TypeError):
        raise CollectError("forbidden") from None

def number(value, limit=10**9, strings=False, integer=False):
    if type(value) not in (int, float, Decimal) and not (strings and type(value) is str):
        raise CollectError("data_missing")
    try:
        text = str(value)
        if len(text) > 128:
            raise ValueError()
        d = Decimal(text)
        if not d.is_finite() or d.copy_abs() > Decimal(limit) or (integer and d != d.to_integral_value()):
            raise ValueError()
        return d
    except (DecimalException, ValueError, OverflowError):
        raise CollectError("unverified") from None

def parse(site, obj, expected):
    """Return amount, currency, balance meaning, minimal source-field evidence."""
    if not isinstance(obj, dict):
        raise CollectError("data_missing")
    if site != "teamo" and CURRENCIES.get(site) != expected:
        raise CollectError("currency_mismatch")
    kind = "available"
    if site == "new-api":
        if obj.get("success") is not True or not isinstance(obj.get("data"), dict):
            raise CollectError("data_missing")
        field = "data.quota"
        raw = number(obj["data"].get("quota"), 5*10**14, integer=True)
        amount = raw / Decimal(500000)
    elif site == "sub2api":
        valid = obj.get("isValid")
        if valid is not None and type(valid) is not bool:
            raise CollectError("data_missing")
        if valid is False:
            raise CollectError("auth_expired")
        if obj.get("unit") is not None and obj["unit"] != "USD":
            raise CollectError("currency_mismatch")
        field = "balance" if obj.get("balance") is not None else "remaining"
        amount = raw = number(obj.get(field))
        if field == "remaining":
            # The original Go contract explicitly allows remaining in the
            # unrestricted wallet mode. Preserve it without conflating subscriptions.
            mode = obj.get("mode")
            kind = ("subscription_remaining" if mode == "subscription" else
                    "available" if mode == "unrestricted" else "unknown")
        elif obj.get("mode") not in (None, "unrestricted"):
            kind = "unknown"
    elif site == "kimi":
        if type(obj.get("code")) is not int or obj.get("code") != 0 or obj.get("status") is not True or not isinstance(obj.get("data"), dict):
            raise CollectError("data_missing")
        field = "data.available_balance"
        amount = raw = number(obj["data"].get("available_balance"), 10**7)
    elif site == "teamo":
        item = obj.get("balance")
        if not isinstance(item, dict):
            raise CollectError("data_missing")
        if item.get("currency") != expected or expected not in ("USD", "CNY"):
            raise CollectError("currency_mismatch")
        field = "balance.value"
        amount = raw = number(item.get("value"), strings=True)
    elif site == "kiro":
        slots = obj.get("balances")
        if not isinstance(slots, dict) or not slots:
            raise CollectError("data_missing")
        # A null slot can mean unavailable credentials or unreachable instance.
        # Do not silently present a partial pool as a confirmed total.
        if any(v is None for v in slots.values()):
            raise CollectError("unverified")
        if any(not isinstance(v, dict) for v in slots.values()):
            raise CollectError("data_missing")
        amount = sum((number(v.get("remaining"), 10**8) for v in slots.values()), Decimal(0))
        amount = number(amount, 10**8)
        raw, field, kind = amount, "balances.*.remaining(sum)", "credits"
    elif site == "tinsura":
        # A ledger balance is not an available balance. No implicit fallback.
        field = "available_balance_usd"
        amount = raw = number(obj.get(field), strings=True)
    else:
        raise CollectError("tool_unavailable")
    return float(amount), expected, kind, field + "=" + str(raw)

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None

def query(config, token, timeout=30):
    site = config["site_type"]
    if site not in PATHS or not token or "\n" in token or "\r" in token:
        raise CollectError("tool_unavailable")
    base = "https://api.moonshot.cn" if site == "kimi" else config["base_url"]
    u = urlsplit(base)
    if u.query or u.fragment or origin(base) not in config["allowed_origins"]:
        raise CollectError("forbidden")
    # Tokens travel only to the operator-approved origin. Redirects are denied.
    url = base.rstrip("/") + PATHS[site]
    headers = {"Accept": "application/json"}
    if site == "new-api":
        uid = config.get("user_id")
        if type(uid) is not int or uid <= 0:
            raise CollectError("forbidden")
        headers.update({"Authorization": token, "New-Api-User": str(uid)})
    elif site == "kiro":
        headers["x-api-key"] = token
    else:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(url, headers=headers, method="GET")
    try:
        # Explicit direct connection; operator network/egress policy is mandatory.
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
        with opener.open(req, timeout=timeout) as response:
            raw = response.read(1048577)
        if len(raw) > 1048576:
            raise CollectError("unverified")
        obj = json.loads(raw, parse_float=Decimal)
    except urllib.error.HTTPError as e:
        raise CollectError("auth_expired" if e.code in (401,403) else "rate_limited" if e.code == 429 else "forbidden" if 300 <= e.code < 400 else "network") from None
    except (TimeoutError,):
        raise CollectError("timeout") from None
    except (urllib.error.URLError, OSError):
        raise CollectError("network") from None
    except (ValueError, UnicodeError):
        raise CollectError("data_missing") from None
    # Where the response exposes a numeric account ID, compare it.
    if site == "new-api" and isinstance(obj, dict) and isinstance(obj.get("data"), dict):
        uid = obj["data"].get("id")
        if uid is not None and str(uid) != str(config["user_id"]):
            raise CollectError("account_mismatch")
    return parse(site, obj, config["expected_currency"])
