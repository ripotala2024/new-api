"""Run checked-in RPA scripts through an operator-owned browser backend."""
import json
import os
import pathlib
import re
import subprocess
import time
from typing import Protocol
from urllib.parse import urlsplit
from protocols import CollectError, number, origin

DIR = pathlib.Path(__file__).resolve().parent / "browser"

def cli(profile, args, deadline):
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        raise CollectError("timeout")
    env = dict(os.environ)
    env.pop("BALANCE_SKILL_TOKEN", None)
    try:
        p = subprocess.run(["octop-browser", *args, "--profile", profile, "--json"],
                           stdin=subprocess.DEVNULL, capture_output=True, env=env,
                           timeout=remaining, check=False)
    except FileNotFoundError:
        raise CollectError("tool_unavailable") from None
    except subprocess.TimeoutExpired:
        raise CollectError("timeout") from None
    if p.returncode != 0 or len(p.stdout) > 65536:
        raise CollectError("adapter_failed")
    try:
        obj = json.loads(p.stdout)
        if obj.get("success") is not True:
            raise CollectError("adapter_failed")
        if args[0] != "eval-js":
            return None
        value = obj.get("content")
        # ToolResult content can be JSON text or a structured object.
        for _ in range(2):
            if isinstance(value, str):
                value = json.loads(value)
        return value
    except (ValueError, AttributeError, TypeError):
        raise CollectError("adapter_failed") from None

class BrowserBackend(Protocol):
    """Trusted host interface, never a model-selected executable or endpoint.

    Implementations must enforce profile/account isolation and egress policy,
    await the expression on the bound page and respect the monotonic deadline.
    Return the parsed result object; raise CollectError for bounded failures.
    No raw page, credentials or session storage may cross this interface.
    """
    def evaluate(self, profile: str, expression: str, deadline: float) -> object: ...
    def reload(self, profile: str, deadline: float) -> None: ...


class OctopBackend:
    def evaluate(self, profile, expression, deadline):
        return cli(profile, ["eval-js", expression], deadline)

    def reload(self, profile, deadline):
        cli(profile, ["reload"], deadline)


def extract(config, timeout, *, backend: BrowserBackend | None = None):
    backend = OctopBackend() if backend is None else backend
    adapter = config.get("adapter")
    profile = config.get("profile", "")
    manifest = json.loads((DIR / "manifest.json").read_text(encoding="utf-8"))
    if adapter not in manifest["adapters"] or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,119}", profile):
        raise CollectError("tool_unavailable")
    base = config["base_url"]
    if origin(base) not in config["allowed_origins"] or urlsplit(base).query:
        raise CollectError("forbidden")
    entry = manifest["adapters"][adapter]
    if entry["file"] != adapter + ".js":
        raise CollectError("forbidden")
    code = (DIR / entry["file"]).read_text(encoding="utf-8").strip()
    # Fixed scripts sometimes call a separate, known API origin. An operator
    # must explicitly approve every literal backend origin before eval.
    # This is a preflight, not a substitute for network egress enforcement.
    required = set(re.findall(r"https?://[A-Za-z0-9.-]+(?::[0-9]+)?", code))
    if not required.issubset(config["allowed_origins"]):
        raise CollectError("forbidden")
    deadline = time.monotonic() + timeout
    # Require dedicated profile already at the configured balance page.
    # Do not navigate or switch a shared/unknown profile.
    guard = (
        "if (/\\/(login|signin|sign-in|auth)(\\/|$)/i.test(location.pathname)) "
        "return JSON.stringify({ok:false,err:'auth_expired'});"
        "if (location.origin !== " + json.dumps(origin(base)) + " || "
        "location.search !== '' || "
        "location.pathname.replace(/\\/$/,'') !== " + json.dumps(urlsplit(base).path.rstrip("/")) + " || "
        "location.hash !== " + json.dumps(("#" + urlsplit(base).fragment) if urlsplit(base).fragment else "") + ") "
        "return JSON.stringify({ok:false,err:'forbidden'});"
        "if (document.querySelector('iframe[src*=\"recaptcha\"],iframe[src*=\"challenges.cloudflare\"],input[autocomplete=\"one-time-code\"]')) "
        "return JSON.stringify({ok:false,err:'captcha'});"
    )
    def checked(value):
        if not isinstance(value, dict):
            raise CollectError("adapter_failed")
        if value.get("ok") is not True:
            error = value.get("err")
            raise CollectError(error if error in {"auth_expired","captcha","forbidden","data_missing","adapter_failed"} else "adapter_failed")
        return value
    if entry["reload_before_extract"]:
        checked(backend.evaluate(profile, "(async()=>{" + guard + "return JSON.stringify({ok:true});})()", deadline))
        # A failed reload is not silently accepted as a fresh reading.
        backend.reload(profile, deadline)
    expression = (
        "(async()=>{" + guard + "try{let r=await (" + code + ");"
        "if(typeof r==='string')r=JSON.parse(r);"
        "if(!r||r.ok!==true){let e=r&&r.err;return JSON.stringify({ok:false,err:"
        "e==='no-token'||e==='no-user'||e==='auth-expired'?'auth_expired':e==='no-balance'?'data_missing':'adapter_failed'});}"
        # Never return raw upstream payloads or legacy error strings.
        "let out={ok:true};for(let k of ['value','today','week','month','total'])out[k]=typeof r[k]==='number'&&Number.isFinite(r[k])?r[k]:null;"
        "return JSON.stringify(out);"
        "}catch(_){return JSON.stringify({ok:false,err:'adapter_failed'});}})()"
    )
    last = None
    for attempt in range(3 if entry["reload_before_extract"] else 1):
        try:
            result = checked(backend.evaluate(profile, expression, deadline))
            value = number(result.get("value"))
            # Legacy scripts sometimes synthesize zero, so preserve uncertainty.
            observations = {}
            for field in ('today','week','month','total'):
                if result.get(field) is not None:
                    try:
                        observations[field] = float(number(result[field]))
                    except CollectError:
                        pass
            return float(value), observations
        except CollectError as error:
            last = error
            if error.code != "data_missing" or attempt == 2 or deadline-time.monotonic() < 0.75:
                raise
            time.sleep(0.5)
    raise last or CollectError("adapter_failed")
