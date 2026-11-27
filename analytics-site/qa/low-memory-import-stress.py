#!/usr/bin/env python3
"""CI-only hard-limit regression for 200,000+ rows on one Shanghai day.

Does not take arbitrary server URLs or container names. The workflow creates
an explicitly labeled disposable container with synthetic data.
"""
import collections
import datetime as dt
import http.cookiejar
import json
import os
import pathlib
import subprocess
import time
import urllib.parse
import urllib.request
import urllib.error

BASE = "http://127.0.0.1:3004"
NAME = "analytics-low-memory-ci"
ROWS = int(os.environ["STRESS_ROWS"])
START = int(os.environ["STRESS_FROM_EPOCH"])
END = START + 86400
ART = pathlib.Path(os.environ["STRESS_ARTIFACT_DIR"])
ART.mkdir(parents=True, exist_ok=True)
TZ = dt.timezone(dt.timedelta(hours=8))
FROM = dt.datetime.fromtimestamp(START, TZ).date().isoformat()
TO = dt.datetime.fromtimestamp(END, TZ).date().isoformat()
BATCH = 3000
RESOURCES = {"memory_mb": 512, "threads": 1, "spill_mb": 8192}
REPORT = {"synthetic_rows": ROWS, "source_range": [FROM, TO], "resources": RESOURCES,
          "hard_memory_bytes": 1073741824, "hard_cpu": 1, "phases": [], "result": "failed"}
OPENER = None
DEADLINE = time.monotonic() + 32 * 60

def require(ok, message):
    if not ok:
        raise AssertionError(message)

def inspect():
    raw = subprocess.check_output(["docker", "inspect", NAME], text=True)
    item = json.loads(raw)[0]
    require(item["Config"]["Labels"].get("analytics.test") == "low-memory-ci", "not an isolated test container")
    require(item["HostConfig"]["Memory"] == 1073741824, "memory hard limit differs")
    require(item["HostConfig"]["NanoCpus"] == 1000000000, "CPU hard limit differs")
    return {"running": item["State"]["Running"], "oom_killed": item["State"]["OOMKilled"],
            "started_at": item["State"]["StartedAt"], "restart_count": item["RestartCount"]}

def request(path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(BASE + "/api/analytics/v1" + path, data=data,
                                 headers={"Content-Type": "application/json", "X-Analytics-Action": "1"})
    try:
        with OPENER.open(req, timeout=90) as res:
            return json.loads(res.read())
    except urllib.error.HTTPError as exc:
        # Do not expose arbitrary upstream data or credentials.
        raise RuntimeError("API " + path + " returned " + str(exc.code) + ": " +
                           exc.read(2048).decode(errors="replace")) from None

def ready():
    until = time.monotonic() + 120
    while time.monotonic() < until:
        try:
            with urllib.request.urlopen(BASE + "/readyz", timeout=3) as res:
                if res.status == 200:
                    return
        except (OSError, urllib.error.URLError):
            time.sleep(1)
    raise RuntimeError("service readiness failed")

def login():
    global OPENER
    OPENER = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    request("/login", {"password": os.environ["ANALYTICS_ADMIN_PASSWORD"]})

def sample(status):
    sync = status["sync"]
    job = sync["bulk_import"]
    resource = status["resource"]["sample"]
    events = {}
    for line in resource.get("memory_events", "").splitlines():
        key, _, value = line.partition(" ")
        if value.isdigit():
            events[key] = int(value)
    peak = resource.get("memory_peak", "")
    entry = {"elapsed_seconds": round(time.monotonic() - BEGIN, 2),
             "state": job.get("state"), "phase": job.get("phase"), "rows": job.get("rows", 0),
             "pages": job.get("pages", 0), "effective_batch_size": job.get("effective_batch_size"),
             "retries": job.get("retries", 0), "rank_day": job.get("rank_day"),
             "memory_current": resource.get("memory_current"), "memory_peak": peak,
             "memory_events": events, "active_budget": status.get("duckdb", {}).get("active_budget"),
             "error": job.get("error", "")}
    with (ART / "samples.jsonl").open("a") as fp:
        fp.write(json.dumps(entry) + "\n")
    if peak.isdigit():
        REPORT["max_observed_memory_peak"] = max(REPORT.get("max_observed_memory_peak", 0), int(peak))
    require(events.get("oom_kill", 0) == 0, "cgroup reports an OOM kill")
    return job

def wait_for(predicate, label, timeout=120, poll=0.5, fail_on_job_failure=True):
    until = min(DEADLINE, time.monotonic() + timeout)
    while time.monotonic() < until:
        status = request("/status")
        job = sample(status)
        if fail_on_job_failure and job.get("state") == "failed":
            raise RuntimeError("bulk task failed: " + job.get("error", "unknown error"))
        if predicate(status, job):
            return status
        time.sleep(poll)
    raise TimeoutError(label)

def state_ok(before, after):
    require(after["running"] and not after["oom_killed"], "container stopped or OOM killed")
    require(before["started_at"] == after["started_at"], "unexpected container restart")
    require(before["restart_count"] == after["restart_count"], "unexpected restart count")

def query(category):
    q = request("/queries", {"category": category, "preset": "custom", "snapshot_id": "latest",
                             "start": START, "end_exclusive": END, "filters": {}})
    require(not q["partial"], "requested day not completely covered")
    return q

def get(q, operation, params=None):
    suffix = "?" + urllib.parse.urlencode(params) if params else ""
    return request("/queries/" + q["query_id"] + "/" + operation + suffix)["data"]

def expected():
    totals = collections.Counter()
    dimensions = {k: {} for k in ("user", "token", "group", "model", "channel")}
    for i in range(1, ROWS + 1):
        g = (i - 1) // 2
        error = i % 2 == 1 and g % 5 == 0
        quota = 0 if error else 3 + i % 7
        prompt, completion, cache = 100 + i % 31, 10 + i % 11, i % 17
        totals["total"] = ROWS // 2
        totals["failed_count" if error else "success_count"] += 1
        if not error:
            totals.update({"quota": quota, "prompt_tokens": prompt,
                           "completion_tokens": completion, "cache_tokens": cache})
        keys = {"user": 1 + g % 2, "token": 10 + g % 8, "group": "stress-group-" + str(g % 4),
                "model": "stress-model-" + str(g % 6), "channel": 1 + i % 2}
        for dim, key in keys.items():
            bucket = dimensions[dim].setdefault(key, {"requests": set(), "metrics": collections.Counter()})
            bucket["requests"].add(g)
            bucket["metrics"].update({"quota": quota, "prompt_tokens": prompt,
                                      "completion_tokens": completion, "cache_tokens": cache,
                                      "retry_success_count": int(error)})
    for buckets in dimensions.values():
        for bucket in buckets.values():
            bucket["metrics"]["request_count"] = len(bucket["requests"])
            bucket["metrics"]["error_count"] = 0
    return totals, dimensions

def validate_data():
    totals, dimensions = expected()
    q = query("common")
    logs = get(q, "logs", {"limit": 1})
    require(logs["total"] == ROWS, "logical rows differ: " + str(logs["total"]))
    require(logs["items"][0]["upstream_request_id"] == "stress-upstream-" + str(ROWS), "latest upstream id mismatch")
    stats = get(q, "statistics")
    for key, value in totals.items():
        require(stats[key] == value, "statistics mismatch: " + key + " " + str(stats[key]) + " != " + str(value))
    rankings = get(q, "rankings", {"limit": 50})
    fields = {"user": "user_id", "token": "token_id", "group": "group_name", "model": "model_name", "channel": "channel_id"}
    for dim, field in fields.items():
        actual = {item[field]: item for item in rankings[dim]["items"]}
        require(set(actual) == set(dimensions[dim]), "ranking keys differ: " + dim)
        for key, bucket in dimensions[dim].items():
            for metric, value in bucket["metrics"].items():
                require(actual[key][metric] == value, f"ranking mismatch: {dim}/{key}/{metric}: {actual[key][metric]} != {value}")
    for kind in ("login", "drawing", "task"):
        require(get(query(kind), "logs", {"limit": 1})["total"] == 1, kind + " count mismatch")
    REPORT["reconciliation"] = {"logical_rows": ROWS, "statistics": dict(totals),
                                "ranking_dimensions": sorted(fields), "other_categories": 3}

def main():
    require(os.environ.get("GITHUB_ACTIONS") == "true", "CI-only regression")
    require(200000 <= ROWS <= 300000 and ROWS % 2 == 0, "invalid stress size")
    before = inspect()
    require(before["running"] and not before["oom_killed"], "container not healthy")
    ready()
    login()
    request("/admin/sync", {"action": "pause"})
    wait_for(lambda s, j: s["sync"]["paused"] and not s["sync"]["running"], "initial pause")
    payload = {"from_date": FROM, "to_date": TO, "batch_size": BATCH, "resources": RESOURCES}
    job = request("/admin/bulk-import/start", payload)
    require(job["budget"] == RESOURCES, "maintenance budget not accepted")
    status = wait_for(lambda s, j: j.get("pages", 0) >= 48, "48 committed pages", timeout=900)
    require(status["sync"]["running"], "fixture finished before interruption")
    request("/admin/bulk-import/stop", {"id": job["id"]})
    stopped = wait_for(lambda s, j: not s["sync"]["running"], "safe stop", timeout=120)
    cp = stopped["sync"].get("bulk_checkpoint")
    require(stopped["sync"]["bulk_import"]["state"] == "stopped" and cp, "missing stopped checkpoint")
    require(cp["pages"] >= 48 and 0 < cp["rows"] < ROWS, "unexpected checkpoint " + str(cp))
    require(cp["kind_index"] == 0 and cp["cursor"]["id"] > 0, "missing native source cursor")
    state_ok(before, inspect())
    REPORT["phases"].append({"phase": "before_restart", "checkpoint": cp, "container": inspect()})
    ready()
    subprocess.run(["docker", "restart", "-t", "30", NAME], check=True, timeout=60)
    after_restart = inspect()
    require(after_restart["started_at"] != before["started_at"], "explicit restart did not occur")
    ready()
    login()
    recovered = request("/status")
    require(recovered["sync"]["paused"] and not recovered["sync"]["running"], "restart lost pause")
    require(recovered["sync"]["bulk_import"]["state"] == "interrupted", "restart lost interruption status")
    require(recovered["sync"]["bulk_checkpoint"] == cp, "restart lost durable checkpoint")
    resumed = request("/admin/bulk-import/start", {**payload, "resume_id": cp["id"]})
    require(resumed["rows"] == cp["rows"] and resumed["pages"] == cp["pages"], "resume reset counters")
    final = wait_for(lambda s, j: not s["sync"]["running"], "resume completion", timeout=1200)
    job = final["sync"]["bulk_import"]
    require(job["state"] == "success" and job["rows"] == ROWS + 3, "unexpected completed job " + str(job))
    require(job["pages"] > 49 and job["completed_kinds"] == 4, "not all stress pages/categories completed")
    require(not final["sync"].get("bulk_checkpoint"), "checkpoint not cleared at success")
    require(final["sync"]["paused"], "ordinary sync resumed automatically")
    require(final["duckdb"]["memory_limit_mb"] == 400, "maintenance changed ordinary memory budget")
    require(final["duckdb"]["spill_limit_mb"] == 8192, "ordinary spill budget changed")
    state_ok(after_restart, inspect())
    REPORT["phases"].append({"phase": "import_complete", "job": job, "container": inspect(),
                             "snapshot": final["snapshot"], "storage": final.get("storage")})
    validate_data()
    sample(request("/status"))
    ready()
    state_ok(after_restart, inspect())
    REPORT["result"] = "passed"
    print("PASS 1 CPU / 1 GiB, 512 MB import, >49 pages, restart/resume, logical counts and five-dimension reconciliation")

BEGIN = time.monotonic()
try:
    main()
except Exception as exc:
    REPORT["failure"] = str(exc)
    raise
finally:
    REPORT["elapsed_seconds"] = round(time.monotonic() - BEGIN, 2)
    (ART / "report.json").write_text(json.dumps(REPORT, indent=2) + "\n")
