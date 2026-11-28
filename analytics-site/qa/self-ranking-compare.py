#!/usr/bin/env python3
"""Compare old/new self ranking on explicitly isolated mirror origins.
Credentials are read only from env; report contains no source rows or user IDs.
"""
import argparse
import datetime as dt
import decimal
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None

OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
MAX_BODY = 8 * 1024 * 1024
FLOATS = {"original_quota", "error_rate", "avg_use_time"}

class ComparisonError(Exception):
    pass

def origin(s):
    u = urllib.parse.urlsplit(s)
    if (u.scheme not in ("http", "https") or not u.hostname or
            u.username or u.password or u.query or u.fragment or
            u.path not in ("", "/")):
        raise argparse.ArgumentTypeError("expected an http(s) origin with no path or credentials")
    return s.rstrip("/")

def fail(reason):
    raise ComparisonError(reason)

def fetch(base, params, headers, timeout):
    req = urllib.request.Request(base + "/api/log/self/ranking?" +
                                 urllib.parse.urlencode(params), headers=headers)
    start = time.monotonic()
    try:
        with OPENER.open(req, timeout=timeout) as response:
            raw = response.read(MAX_BODY + 1)
            status = response.status
            snapshot = response.headers.get("X-Analytics-Snapshot")
    except urllib.error.HTTPError as exc:
        fail("HTTP " + str(exc.code))
    except (OSError, ValueError):
        fail("connection/timeout")
    if status != 200 or len(raw) > MAX_BODY:
        fail("unexpected HTTP status or response size")
    try:
        obj = json.loads(raw, parse_float=decimal.Decimal)
    except (ValueError, UnicodeError):
        fail("invalid JSON")
    if not isinstance(obj, dict) or obj.get("success") is not True:
        fail("API reported failure")
    if "data" not in obj or (obj["data"] is not None and not isinstance(obj["data"], list)):
        fail("invalid data field")
    return obj, round((time.monotonic()-start)*1000, 1), snapshot

def key(row):
    return (row.get("id", 0), row.get("name", ""),
            row.get("user_name", ""), row.get("group", ""))

def model_key(row):
    return row.get("model_name", "")

def near(a, b):
    try:
        a, b = decimal.Decimal(a), decimal.Decimal(b)
        return abs(a-b) <= max(decimal.Decimal("0.00000001"),
                               max(abs(a), abs(b))*decimal.Decimal("0.00000001"))
    except (ValueError, TypeError, decimal.InvalidOperation):
        return False

def equal_rows(a, b, detail=False):
    sort_key = model_key if detail else key
    if len(a) != len(b):
        fail("different row count")
    for old, new in zip(sorted(a, key=sort_key), sorted(b, key=sort_key)):
        if sort_key(old) != sort_key(new):
            fail("different grouping identity")
        if set(old) != set(new):
            fail("different response fields")
        for name in old:
            x, y = old[name], new[name]
            if name == "model_details":
                if not isinstance(x, list) or not isinstance(y, list):
                    fail("invalid model_details")
                equal_rows(x, y, True)
            elif name in FLOATS:
                if (not isinstance(x, (int, decimal.Decimal)) or
                        not isinstance(y, (int, decimal.Decimal)) or not near(x,y)):
                    fail("floating-point mismatch: " + name)
            elif type(x) is not type(y) or x != y:
                fail("value/type mismatch: " + name)

def sorted_quota(rows):
    if any(a["quota"] < b["quota"] for a,b in zip(rows, rows[1:])):
        fail("quota order not descending")

def get_all_pages(base, params, headers, args, require_snapshot=False):
    rows, durations, snaps = [], [], set()
    page = 1
    total = None
    while True:
        obj, elapsed, snapshot = fetch(base, dict(params, page=page,
                    page_size=args.page_size), headers, args.timeout)
        durations.append(elapsed)
        if require_snapshot and not snapshot:
            fail("new endpoint missing snapshot header")
        if snapshot: snaps.add(snapshot)
        pg = obj.get("pagination")
        if not isinstance(pg, dict):
            fail("missing pagination")
        if pg.get("page") != page or pg.get("page_size") != args.page_size:
            fail("pagination page/size mismatch")
        if type(pg.get("total")) is not int or pg["total"] < 0:
            fail("invalid pagination total")
        if total is None: total=pg["total"]
        if total != pg["total"] or pg.get("total_pages") != (total+args.page_size-1)//args.page_size:
            fail("unstable pagination metadata")
        batch = obj["data"] or []
        expected = min(args.page_size, max(0, total-(page-1)*args.page_size))
        if len(batch) != expected:
            fail("unexpected page size")
        rows.extend(batch)
        if len(rows) >= total:
            break
        page += 1
        if page > args.max_pages:
            fail("page bound exceeded; use a smaller fixture or explicitly raise the bound")
    if len({key(row) for row in rows}) != len(rows):
        fail("duplicate page grouping")
    sorted_quota(rows)
    return rows, durations, snaps

def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--old", type=origin, required=True)
    ap.add_argument("--new", type=origin, required=True)
    ap.add_argument("--date", type=dt.date.fromisoformat, help="one completed Shanghai calendar day")
    ap.add_argument("--from-date", type=dt.date.fromisoformat, help="inclusive Shanghai start date")
    ap.add_argument("--to-date", type=dt.date.fromisoformat, help="exclusive Shanghai end date")
    ap.add_argument("--ack", choices=["isolated-test"], required=True)
    ap.add_argument("--page-date", type=dt.date.fromisoformat, action="append", help="completed day inside the range; repeat to check more days (default: first day)")
    ap.add_argument("--page-size", type=int, default=50, choices=range(1,101), metavar="1..100")
    ap.add_argument("--max-pages", type=int, default=100)
    ap.add_argument("--timeout", type=int, default=35)
    args=ap.parse_args()
    if args.date and not (args.from_date or args.to_date):
        start, end = args.date, args.date + dt.timedelta(days=1)
    elif not args.date and args.from_date and args.to_date:
        start, end = args.from_date, args.to_date
    else:
        ap.error("use --date or both --from-date and --to-date (exclusive)")
    today = dt.datetime.now(dt.timezone(dt.timedelta(hours=8))).date()
    if end > today or not 1 <= (end-start).days <= 365 or not 1 <= args.max_pages <= 1000 or not 1 <= args.timeout <= 90:
        ap.error("use 1..365 completed Shanghai days and bounded timeout/page count")
    if args.old == args.new:
        ap.error("old and new comparison origins must differ")
    page_dates = sorted(set(args.page_date or [start]))
    if len(page_dates)>31 or any(not start<=d<end for d in page_dates):
        ap.error("select 1..31 pagination dates within the requested range")
    uid=os.environ.get("ANALYTICS_COMPARE_USER_ID","")
    auth=os.environ.get("ANALYTICS_COMPARE_AUTHORIZATION","")
    cookie=os.environ.get("ANALYTICS_COMPARE_COOKIE","")
    if not uid.isdecimal() or int(uid)<=0 or not (auth or cookie):
        ap.error("set test user ID and Authorization or session Cookie via environment")
    headers={"New-Api-User":uid,"Accept":"application/json"}
    if auth: headers["Authorization"]=auth
    if cookie: headers["Cookie"]=cookie
    first=start.isoformat()
    last=(end-dt.timedelta(days=1)).isoformat()
    report=[]
    reference_snapshot=None
    for scope,models in [("token",False),("token",True),("group",False),("model",False)]:
        item={"scope":scope,"include_models":models,"from_date":first,"to_date":end.isoformat()}
        try:
            params={"scope":scope,"period":"custom","start_date":first,
                    "end_date":last,"include_models":str(models).lower()}
            old,old_ms,_=fetch(args.old,dict(params,limit=0),headers,args.timeout)
            new,new_ms,snapshot=fetch(args.new,dict(params,limit=0),headers,args.timeout)
            if not snapshot:
                fail("new endpoint missing snapshot header")
            if reference_snapshot is None:
                reference_snapshot=snapshot
            elif snapshot != reference_snapshot:
                fail("new snapshot changed between comparison scopes")
            if set(old)!=set(new) or (old["data"] is None)!=(new["data"] is None):
                fail("top-level response/null mismatch")
            old_rows,new_rows=old["data"] or [],new["data"] or []
            sorted_quota(old_rows);sorted_quota(new_rows)
            equal_rows(old_rows,new_rows)
            item.update(groups=len(new_rows),old_unlimited_ms=old_ms,new_unlimited_ms=new_ms)
            # The legacy paginated contract accepts only a single calendar
            # day. Never send a multi-day pagination request or combine daily
            # distinct/retry counts to simulate the full-period result.
            checks=[]
            item["pagination_checks"]=checks
            for page_date in page_dates:
                page_params=dict(params,start_date=page_date.isoformat(),end_date=page_date.isoformat())
                if (end-start).days==1:
                    day_old,day_new=old_rows,new_rows
                else:
                    day_old_obj,_,_=fetch(args.old,dict(page_params,limit=0),headers,args.timeout)
                    day_new_obj,_,day_snapshot=fetch(args.new,dict(page_params,limit=0),headers,args.timeout)
                    if day_snapshot != snapshot:
                        fail("new snapshot changed before daily pagination")
                    if set(day_old_obj)!=set(day_new_obj) or (day_old_obj["data"] is None)!=(day_new_obj["data"] is None):
                        fail("daily response/null mismatch")
                    day_old,day_new=day_old_obj["data"] or [],day_new_obj["data"] or []
                    sorted_quota(day_old);sorted_quota(day_new)
                    equal_rows(day_old,day_new)
                old_pages,old_page_ms,_=get_all_pages(args.old,page_params,headers,args)
                new_pages,new_page_ms,snaps=get_all_pages(args.new,page_params,headers,args,require_snapshot=True)
                if snaps != {snapshot}:
                    fail("new snapshot changed during pagination")
                equal_rows(old_pages,new_pages)
                equal_rows(day_old,old_pages);equal_rows(day_new,new_pages)
                checks.append(dict(date=page_date.isoformat(),groups=len(day_new),old_pages_ms=old_page_ms,new_pages_ms=new_page_ms))
            if len(checks)==1:
                item.update(old_pages_ms=checks[0]["old_pages_ms"],new_pages_ms=checks[0]["new_pages_ms"])
            item.update(ok=True,snapshot_changed_during_pages=False)
        except ComparisonError as exc:
            item.update(ok=False,reason=str(exc))
        except (KeyError,TypeError,ValueError,decimal.InvalidOperation):
            item.update(ok=False,reason="malformed response field")
        report.append(item)
        print(json.dumps(item,ensure_ascii=False),flush=True)
    return 0 if all(i["ok"] for i in report) else 1

if __name__=="__main__":
    sys.exit(main())
