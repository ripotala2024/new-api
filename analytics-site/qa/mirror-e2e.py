#!/usr/bin/env python3
"""CI-only synthetic isolated mirror API smoke. Does not access production."""
import http.cookiejar
import hashlib
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request
import sys

base=os.environ.get("ANALYTICS_E2E_URL","http://127.0.0.1:3004")
prefix=base+"/api/analytics/v1"
jar=http.cookiejar.CookieJar()
opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))

def request(path,body=None,method=None,raw=False):
    data=None if body is None else json.dumps(body).encode()
    req=urllib.request.Request(prefix+path,data=data,method=method or ("POST" if body is not None else "GET"),
                               headers={"Content-Type":"application/json","X-Analytics-Action":"1"})
    with opener.open(req,timeout=90) as res:
        out=res.read()
        return out if raw else json.loads(out)

def wait_sync_idle(timeout=60):
    # 保存设置会立即触发一次同步；同步写入期间服务按设计拒绝热更新（409 sync busy）。
    deadline=time.monotonic()+timeout
    while time.monotonic()<deadline:
        if not request("/status")["sync"]["running"]:
            return
        time.sleep(0.5)
    raise AssertionError("sync did not become idle before settings update")

def wait_ready(timeout=90):
    deadline=time.monotonic()+timeout
    while time.monotonic()<deadline:
        try:
            with urllib.request.urlopen(base+"/readyz",timeout=3) as res:
                if res.status==200:return
        except (OSError,urllib.error.URLError):
            time.sleep(1)
    raise RuntimeError("service not ready")

def query(kind="common",filters=None):
    return request("/queries",{"category":kind,"preset":"7d","snapshot_id":"latest","filters":filters or {}})

def get(q,op,args=None,raw=False):
    return request("/queries/"+q["query_id"]+"/"+op+("?" + urllib.parse.urlencode(args) if args else ""),raw=raw)

def check():
    wait_ready()
    try:
        request("/status")
        raise AssertionError("unauthenticated request succeeded")
    except urllib.error.HTTPError as exc:
        assert exc.code==401,exc.code
    try:
        request("/log-exports")
        raise AssertionError("unauthenticated log export list succeeded")
    except urllib.error.HTTPError as exc:
        assert exc.code==401,exc.code
    try:
        request("/traffic/trend")
        raise AssertionError("unauthenticated traffic request succeeded")
    except urllib.error.HTTPError as exc:
        assert exc.code==401,exc.code
    request("/login",{"password":os.environ["ANALYTICS_ADMIN_PASSWORD"]})
    # No dedicated New API HTTP origin or admin credential is configured.
    # This is sourced directly from quota_data, not the mirror logs or snapshots.
    traffic=request("/traffic/trend")
    assert traffic["status"]=="ok",traffic
    chart=traffic["data"]
    assert len(chart["buckets"])==48 and chart["buckets"][-1]["partial"],chart
    assert sum(b["total"] for b in chart["buckets"])==28,chart
    assert sorted(b["total"] for b in chart["buckets"] if b["reported"])==[8,20],chart
    assert sum(m["counts"][i] for m in chart["models"] if m["name"]=="traffic-a" for i in range(48))==25,chart
    assert request("/traffic/trend")["data"]==chart
    status=request("/status")
    assert status["mode"]=="mirror" and status["redis_ok"],status
    assert status["settings"]["SyncIntervalSeconds"]==120
    assert status["settings"]["IOBytesPerSecond"]==4000000
    # Readiness may see CURRENT just before the writer's final metadata sample.
    deadline=time.monotonic()+10
    while not status["duckdb"]["sampled_at"] and time.monotonic()<deadline:
        time.sleep(0.2)
        status=request("/status")
    d=status["duckdb"]; r=status["redis"]
    assert d["memory_limit_mb"]==400 and d["threads"]==1 and d["spill_limit_mb"]==256,d
    recovery=status["memory_recovery"]
    assert recovery["strategy"]=="stable" and recovery["shared_engine_slot"],recovery
    assert d["sample_budget"]["memory_mb"]<=256,d
    assert set(d["allocator_options"])=={"allocator_background_threads","allocator_flush_threshold","allocator_bulk_deallocation_flush_threshold"},d
    assert recovery["recent"],recovery
    assert status["go_memory"]["gc_percent"]==50,status["go_memory"]
    assert d["version"] and d["sampled_at"]>0 and d["buffer_memory_bytes"]>=0 and d["temporary_storage_bytes"]>=0,d
    assert d["write_jobs"]>=1 and d["fact_files"]>=4 and d["rank_state_files"]>=1,d
    assert r["info_ok"] and r["version"] and r["used_memory_bytes"]>0 and r["peak_bytes"]>=r["used_memory_bytes"],r
    assert r["db"]==0 and r["pool_limit"]==4 and r["result_ttl_seconds"]==600,r
    assert "config_file" not in r and "redis_url" not in r,r
    assert status["sync"]["inventory"]["common"] and status["sync"]["inventory"]["task"],status
    q=query()
    page=get(q,"logs",{"limit":2})["data"]
    fast=get(q,"logs",{"limit":2,"include_total":0})["data"]
    assert fast["total_known"] is False and fast["items"]==page["items"] and fast.get("next_cursor")==page.get("next_cursor"),fast
    count=request("/query-jobs",{"query_id":q["query_id"],"operation":"log-count"})
    count_waiter=count.get("waiter_id")
    deadline=time.monotonic()+30
    while count["state"]!="success" and time.monotonic()<deadline:
        assert count["state"] not in ("failed","canceled"),count
        count=request("/query-jobs/"+count["id"]+("?waiter_id="+count_waiter if count_waiter else ""))
        if count["state"]!="success":time.sleep(0.2)
    assert count["state"]=="success" and count["result"]["total"]==page["total"],count
    assert page["total"]==4 and len(page["items"])==2 and page["next_cursor"],page
    next_page=get(q,"logs",{"limit":2,"cursor":page["next_cursor"]})["data"]
    assert len(next_page["items"])==2,next_page
    detail=get(q,"detail",{k:page["items"][0][k] for k in ("id","site","source_id")})["data"]
    assert "detail" in detail and detail["category"]=="common"
    charged=next(row for row in next_page["items"]+page["items"] if row["id"]==2)
    charged_detail=get(q,"detail",{k:charged[k] for k in ("id","site","source_id")})["data"]
    assert charged["upstream_request_id"]=="up-2" and charged_detail["upstream_request_id"]=="up-2",charged_detail
    by_upstream=query("common",{"upstream_request_id":"up-2"})
    matched=get(by_upstream,"logs")["data"]
    assert matched["total"]==1 and matched["items"][0]["id"]==2,matched
    assert charged["user_agent"]=="claude-cli/2.1.266 (external, cli)" and charged["client_name"]=="claude-cli",charged
    assert "detail" not in charged and charged["client_version"]=="2.1.266" and charged["usage_backfill_status"]=="warning"
    client=json.loads(charged_detail["detail"])
    assert client["user_agent"]==charged["user_agent"] and client["sdk_version"]=="0.112.1",client
    assert client["request_conversion"]==["OpenAI Compatible","Claude Messages"]
    assert client["usage_backfill_reason"]=="upstream_stream_abnormal" and client["usage_backfill_upstream_stream_end_reason"]=="scanner_error",client
    assert "client_headers" not in client and "never-export-this-secret" not in json.dumps(charged_detail)
    rejected=next(row for row in next_page["items"]+page["items"] if row["id"]==1)
    assert rejected["user_agent"]=="fixture-rejection/1.0" and rejected["error_code"]=="too_many_requests",rejected
    assert charged_detail["billing"]["recorded_quota"]==10,charged_detail
    assert charged_detail["billing"]["mode"]=="ratio" and charged_detail["billing"]["status"]=="different",charged_detail
    assert abs(charged_detail["billing"]["recomputed_quota"]-728)<1e-6,charged_detail
    stats=get(q,"statistics")["data"]
    assert stats["quota"]==15 and stats["total"]==2 and stats["unknown_count"]==1,stats
    # The legacy GET above populated the exact pinned key. An inline Redis
    # hit has no waiter or retained job, and must not need a poll or cancel.
    args={"query_id":q["query_id"],"operation":"statistics","limit":50}
    for _ in range(2):
        hit=request("/query-jobs",args)
        assert hit["state"]=="success" and hit["phase"]=="done" and hit["result"]==stats,hit
        assert not hit.get("waiter_id") and hit["id"].startswith("cache-"),hit
        assert all(x["id"]!=hit["id"] for x in request("/query-jobs")),hit
    # A different filter is cold; two waiters can share computation. If the
    # first completes before the second starts, the latter may return inline.
    cold=request("/queries",{"category":"common","snapshot_id":q["snapshot"]["snapshot_id"],"preset":"7d","filters":{"username":"alice"}})
    args={"query_id":cold["query_id"],"operation":"statistics","limit":50}
    first=request("/query-jobs",args)
    second=request("/query-jobs",args)
    if second["state"]!="success":
        assert first["id"]==second["id"],(first,second)
        assert second.get("waiter_id") and second["waiter_id"]!=first.get("waiter_id"),(first,second)
    if first.get("waiter_id"):
        request("/query-jobs/"+first["id"]+"/release",{"waiter_id":first["waiter_id"]})
    waiter=second.get("waiter_id")
    job=second
    deadline=time.monotonic()+30
    while (job["state"]!="success" or "result" not in job) and time.monotonic()<deadline:
        assert job["state"] not in ("failed","canceled"),job
        job=request("/query-jobs/"+job["id"]+("?waiter_id="+waiter if waiter else ""))
        if job["state"]!="success":time.sleep(0.2)
    assert job["state"]=="success" and job["result"]==get(cold,"statistics")["data"],job
    if not job["id"].startswith("cache-"):
        assert request("/query-jobs/"+job["id"]+"/cancel",{})["state"]=="success"
    coverage=request("/preaggregates")
    assert coverage["coverage"]["fact_days"]>=1 and coverage["coverage"]["overview_days"]==coverage["coverage"]["fact_days"],coverage
    assert any(x["preset"]=="7d" and x["overview"] is True for x in coverage["hot"]),coverage
    rankings=get(q,"rankings")["data"]
    assert set(rankings)=={"user","token","group","model","channel"},rankings
    assert rankings["user"]["items"][0]["quota"]==10,rankings
    assert get(q,"ranking-export",{"dimension":"user"},raw=True).startswith(bytes([0xef,0xbb,0xbf]))
    assert request("/sync/runs")[0]["result"]=="success"
    ips=get(q,"error-ips",{"code":"429"})["data"]
    assert ips[0]["ip"]=="192.0.2.1",ips
    assert len(get(q,"error-logs",{"code":"429","ip":"192.0.2.1"})["data"])==1
    scope=query("common",{"type":"2","request_id":"not-the-error"})
    error_rows=get(scope,"error-logs",{"code":"429","ip":"192.0.2.1"})["data"]
    assert len(error_rows)==1,error_rows
    error_detail=get(scope,"error-detail",{**{k:error_rows[0][k] for k in ("id","site","source_id")},"code":"429","ip":"192.0.2.1"})["data"]
    assert error_detail["id"]==1 and error_detail["upstream_request_id"]=="up-1",error_detail
    csv=get(q,"export",raw=True)
    assert csv.startswith(b"\xef\xbb\xbf") and b"alice" in csv
    # Detached log export retains the query snapshot and exact legacy bytes.
    export_job=request("/log-exports",{"query_id":q["query_id"]})
    export_id=export_job["id"]
    deadline=time.monotonic()+60
    while export_job["state"] in ("queued","running","canceling") and time.monotonic()<deadline:
        time.sleep(0.2)
        export_job=request("/log-exports/"+export_id)
    assert export_job["state"]=="succeeded",export_job
    assert export_job["query"]["snapshot_id"]==q["query"]["snapshot_id"],export_job
    assert request("/log-exports/"+export_id+"/download",raw=True)==csv
    assert export_job["sha256"]==hashlib.sha256(csv).hexdigest()
    with opener.open(urllib.request.Request(prefix+"/log-exports/"+export_id+"/download",headers={"Range":"bytes=0-2"}),timeout=30) as res:
        assert res.status==206 and res.read()==b"\xef\xbb\xbf"
        assert "attachment" in res.headers["Content-Disposition"]
    assert any(j["id"]==export_id for j in request("/log-exports"))
    assert request("/log-exports/"+export_id,method="DELETE")["deleted"]
    for kind in ("login","drawing","task"):
        sub=query(kind)
        rows=get(sub,"logs")["data"]
        assert rows["total"]==1,(kind,rows)
        item=rows["items"][0]
        detail=get(sub,"detail",{k:item[k] for k in ("id","site","source_id")})["data"]
        assert "never-export-this-secret" not in json.dumps(detail)
        if kind=="login":
            assert item["user_agent"]=="Mozilla/5.0 FixtureBrowser/1.0",item
            assert json.loads(detail["detail"])["user_agent"]==item["user_agent"]
        if kind in ("drawing","task"):
            assert item["channel_id"]==1 and item["channel_name"]=="Fixture A",item
    cfg=status["settings"]
    cfg["SyncIntervalSeconds"]=180
    cfg["DuckDBMemoryMB"]=384
    cfg["DuckDBSpillMB"]=512
    wait_sync_idle()
    updated=request("/admin/settings",cfg,method="PUT")
    assert updated["SyncIntervalSeconds"]==180 and updated["DuckDBMemoryMB"]==384 and updated["DuckDBSpillMB"]==512
    changed=request("/status")
    assert changed["duckdb"]["memory_limit_mb"]==384 and changed["duckdb"]["spill_limit_mb"]==512,changed
    # Return to 120 for subsequent rounds.
    cfg["SyncIntervalSeconds"]=120
    cfg["DuckDBMemoryMB"]=400
    cfg["DuckDBSpillMB"]=256
    wait_sync_idle()
    request("/admin/settings",cfg,method="PUT")
    assert len(request("/snapshots"))>=1
    with urllib.request.urlopen(base+"/",timeout=10) as res:
        html=res.read().decode()
    assert 'id="root"' in html and "/assets/" in html and "frontend must be built" not in html,html
    print("PASS real isolated PG -> Parquet -> DuckDB/Redis -> API; embedded frontend index, all four log categories, statistics, rankings, error down-drill, CSV, auth and settings")
    # The parent CI task supplies a second source mutation between phases.
    with open(os.environ.get("ANALYTICS_E2E_STATE","/tmp/analytics-e2e-state.json"),"w") as f:
        json.dump({"snapshot":q["snapshot"]["snapshot_id"],"query_id":q["query_id"],"cookies":[{"name":c.name,"value":c.value} for c in jar]},f)

def correction():
    request("/login",{"password":os.environ["ANALYTICS_ADMIN_PASSWORD"]})
    path=os.environ.get("ANALYTICS_E2E_STATE","/tmp/analytics-e2e-state.json")
    old=json.load(open(path))
    request("/admin/sync",{"action":"trigger"})
    deadline=time.monotonic()+90
    while time.monotonic()<deadline:
        status=request("/status")
        if status["snapshot"]["snapshot_id"]!=old["snapshot"]:
            q=query()
            stats=get(q,"statistics")["data"]
            if stats["quota"]==35:
                old_stats=request("/queries/"+old["query_id"]+"/statistics")["data"]
                assert old_stats["quota"]==15,old_stats
                print("PASS real second-round source correction, updated quota 35, old pinned quota 15")
                return
        time.sleep(1)
    raise AssertionError("correction did not publish expected snapshot")
def bootstrap_catchup():
    wait_ready(90)
    request("/login",{"password":os.environ["ANALYTICS_ADMIN_PASSWORD"]})
    seed=json.load(open(os.environ["ANALYTICS_BOOTSTRAP_META"]))
    cutoff=seed["cutoff_exclusive"]
    initial=request("/status")
    assert initial["sync"]["paused"],initial["sync"]
    assert initial["snapshot"]["data_as_of"]==cutoff,initial["snapshot"]
    # A restored or legacy warehouse has no durable operator intent yet.
    # Deliberately authorize ordinary sync only after checking the safe pause.
    request("/admin/sync",{"action":"resume"})
    deadline=time.monotonic()+90
    while time.monotonic()<deadline:
        status=request("/status")
        if status["snapshot"]["data_as_of"]>cutoff and not status["handoff_pending"]:
            q=query()
            rows=get(q,"logs",{"limit":20})["data"]
            assert rows["total"]==4,rows
            assert {item["id"] for item in rows["items"]}=={1,2,3,4},rows
            assert get(q,"statistics")["data"]["quota"]==15
            assert status["snapshot"]["coverage_start"]==seed["coverage_start"]
            assert status["settings"]["IOBytesPerSecond"]==4000000
            assert status["storage"]["path"]=="/data" and status["storage"]["capacity_known"]
            for kind in ("login","drawing","task"):
                assert get(query(kind),"logs")["data"]["total"]==1,kind
            print("PASS seed restored from offline directory, cutoff row caught up, handoff repaired, four source kinds and original pacing")
            return
        time.sleep(1)
    raise AssertionError("offline bootstrap did not catch up: "+json.dumps(status))

def restart_intent(expect_enabled):
    wait_ready(90)
    request("/login",{"password":os.environ["ANALYTICS_ADMIN_PASSWORD"]})
    status=request("/status")["sync"]
    intent=status["intent"]
    assert intent["known"] and intent["enabled"]==expect_enabled,status
    assert status["paused"]!=expect_enabled,status
    if expect_enabled:
        assert intent["reason"]=="restart_recovered" and intent["recovered_at"]>0,intent
        # Establish a durable manual pause before a second abrupt restart.
        request("/admin/sync",{"action":"pause"})
        wait_sync_idle()
        assert request("/status")["sync"]["paused"]
    else:
        assert intent["reason"]=="persisted_pause",intent
    print("PASS abrupt restart preserved enabled" if expect_enabled else "PASS abrupt restart preserved operator pause")

if __name__=="__main__":
    mode=sys.argv[1] if len(sys.argv)>1 else ""
    if mode=="correction": correction()
    elif mode=="bootstrap": bootstrap_catchup()
    elif mode=="restart-enabled": restart_intent(True)
    elif mode=="restart-paused": restart_intent(False)
    else: check()
