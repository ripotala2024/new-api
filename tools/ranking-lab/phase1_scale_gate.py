#!/usr/bin/env python3
"""Collect low-resource real-mirror scale evidence; NOT an overall P1/P5 acceptance.
Run inside a dedicated 1 CPU/1 GiB cgroup using immutable prepared snapshots.
No network or production access; no synthetic source generation.
"""
from __future__ import annotations
import argparse
import hashlib
import json
import pathlib
import sys
import time
from phase1_low_resource import current_cgroup_root, probe, SYNC_BYTES_PER_SECOND
from phase3_real import run_scale, snapshot_manifest, write_json, read_json, scale_coverage

REQUIRED=("7d","30d","8m")
SCOPES={"user","token","group","model","channel"}

def assignments(items: list[str]) -> dict[str,pathlib.Path]:
    result={}
    for item in items:
        label,sep,path=item.partition("=")
        if not sep or label not in REQUIRED or not path or label in result:
            raise ValueError("expected unique 7d/30d/8m=PATH")
        result[label]=pathlib.Path(path).resolve()
    return result

def sha256_file(path: pathlib.Path) -> str:
    h=hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda:f.read(1024*1024),b""):
            h.update(chunk)
    return h.hexdigest()

def counter_map(value):
    return {k:int(v) for k,v in (line.split() for line in (value or "").splitlines())}

def io_map(value):
    result={}
    for line in (value or "").splitlines():
        device,*fields=line.split()
        result[device]={k:int(v) for k,v in (item.split("=") for item in fields)}
    return result

def io_delta(before,after,seconds):
    if before is None or after is None or seconds<=0:
        return {"status":"UNAVAILABLE"}
    old,new=io_map(before),io_map(after)
    rows={}
    for device,fields in new.items():
        prior=old.get(device,{})
        diff={k:v-prior.get(k,0) for k,v in fields.items() if k in {"rbytes","wbytes","rios","wios"}}
        if any(v<0 for v in diff.values()):
            return {"status":"COUNTER_RESET"}
        rows[device]={"delta":diff,"mean_read_write_bytes_per_sec":(diff.get("rbytes",0)+diff.get("wbytes",0))/seconds,
                      "mean_read_write_iops":(diff.get("rios",0)+diff.get("wios",0))/seconds}
    if not rows:
        return {"status":"UNAVAILABLE"}
    return {"status":"OBSERVED_UNMAPPED","devices":rows,"boundary":"Per-device cgroup averages for entire test workload, not sync-only or a physical hard-limit proof."}

def validate_snapshot(path,label):
    manifest=snapshot_manifest(path)
    start,end=int(manifest["report_start"]),int(manifest["report_end"])
    ok,note=scale_coverage(label,manifest,start,end)
    if not ok:
        raise ValueError(note)
    raw=path/"ranking_raw.parquet"
    if manifest.get("source")!="postgresql" or not raw.is_file() or not (path/"ranking.duckdb").is_file():
        raise ValueError("prepared PostgreSQL-labelled immutable snapshot required")
    digest=sha256_file(raw)
    if digest!=manifest.get("raw_sha256"):
        raise ValueError("raw Parquet checksum mismatch")
    import duckdb
    conn=duckdb.connect()
    try:
        conn.execute("SET threads=1")
        conn.execute("SET memory_limit='400MB'")
        actual=conn.execute("SELECT count(*), min(created_at), max(created_at), count(*) FILTER (WHERE created_at BETWEEN ? AND ?) FROM read_parquet(?)",[start,end,str(raw)]).fetchone()
    finally:
        conn.close()
    if actual[0]!=int(manifest["row_count"]) or actual[1]!=manifest.get("min_created_at") or actual[2]!=manifest.get("max_created_at"):
        raise ValueError("manifest row count/time range differs from actual Parquet")
    if actual[3]<=0 or (label=="8m" and actual[3]<7_000_000):
        raise ValueError("requested report window has insufficient actual rows")
    return {"raw_sha256":digest,"row_count":actual[0],"window_row_count":actual[3],"start":start,"end":end,
            "provenance":"PostgreSQL source declared by manifest; raw checksum/count verified, exporter provenance still subject to operator review"}

def check_reconcile(path,fingerprint):
    if not path or not path.is_file():
        return {"status":"MISSING"}
    data=read_json(path)
    # Standard reconcile schema v3 does not carry source fingerprint. Require
    # a sidecar evidence wrapper binding it to the same snapshot and window.
    if data.get("raw_sha256")!=fingerprint["raw_sha256"] or data.get("start")!=fingerprint["start"] or data.get("end")!=fingerprint["end"]:
        return {"status":"UNBOUND"}
    report=data.get("reconcile",{})
    scopes={row.get("scope") for row in report.get("scopes",[])}
    if not SCOPES.issubset(scopes):
        return {"status":"INCOMPLETE_SCOPES"}
    if report.get("business_difference_count")!=0 or report.get("ordering_difference_count")!=0 or any(
        row.get("business_difference_count")!=0 or row.get("ordering_difference_count")!=0 for row in report["scopes"] if row.get("scope") in SCOPES
    ):
        return {"status":"FAIL"}
    return {"status":"ZERO_DIFF","boundary":"supplied same-window reconcile evidence; provenance review required"}

def main(argv=None):
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--case",action="append",default=[],help="7d/30d/8m=prepared snapshot directory")
    p.add_argument("--pg-reference",action="append",default=[],help="label=PG timing JSON (add raw_sha256/start/end to bind)")
    p.add_argument("--reconcile",action="append",default=[],help="label=JSON wrapper {raw_sha256,start,end,reconcile: standard report}")
    p.add_argument("--output",type=pathlib.Path,required=True)
    args=p.parse_args(argv)
    cases,refs,recs=map(assignments,(args.case,args.pg_reference,args.reconcile))
    root=current_cgroup_root()
    result={"schema_version":1,"status":"NOT_RUN","resource":probe(root),"cases":{},
            "sync_app_budget_bytes_per_sec":SYNC_BYTES_PER_SECOND,
            "boundary":"Scale evidence only. No sync traffic or actual application pacing exercised; P1/P5 acceptance still requires full log parity and multi-round real incremental evidence."}
    for label in REQUIRED:
        if label not in cases:
            result["cases"][label]={"status":"NOT_RUN","reason":"missing real snapshot"}
            continue
        if result["resource"]["status"]!="RESOURCE_LIMITS_OBSERVED":
            result["cases"][label]={"status":"NOT_RUN","reason":"1 CPU/1 GiB cgroup not attested"}
            continue
        before=probe(root)
        started=time.monotonic()
        try:
            fingerprint=validate_snapshot(cases[label],label)
        except (ValueError, OSError, KeyError, ImportError, TypeError) as exc:
            result["cases"][label]={"status":"NOT_RUN","reason":str(exc)}
            continue
        pg=refs.get(label)
        reference=read_json(pg) if pg and pg.is_file() else {}
        bound=all(reference.get(k)==fingerprint[k] for k in ("raw_sha256","start","end"))
        output=args.output.parent/(args.output.stem+"-"+label+"-"+str(time.time_ns())+".json")
        report=run_scale(argparse.Namespace(label=label,snapshot=str(cases[label]),start=fingerprint["start"],end=fingerprint["end"],scope="all",variants="a,b,c0,c1,c2,d1,d2,f",threads=1,memory_limit="400MB",cold_runs=3,hot_runs=3,temp_directory=None,pg_reference=str(pg) if bound else None,skip_profile=False,output=str(output)))
        elapsed=time.monotonic()-started
        after=probe(root)
        oom_before=counter_map(before.get("memory_events"))
        oom_after=counter_map(after.get("memory_events"))
        oom_delta=None if "oom_kill" not in oom_before or "oom_kill" not in oom_after else oom_after["oom_kill"]-oom_before["oom_kill"]
        reconciliation=check_reconcile(recs.get(label),fingerprint)
        physical_io=io_delta(before.get("io_stat"),after.get("io_stat"),elapsed)
        status="EVIDENCE_READY_FOR_REVIEW"
        if report.get("status")!="PASS" or reconciliation["status"]=="FAIL" or (oom_delta is not None and oom_delta!=0):
            status="FAIL"
        elif not bound or report.get("comparison",{}).get("status")!="available" or reconciliation["status"]!="ZERO_DIFF" or oom_delta is None or after["status"]!="RESOURCE_LIMITS_OBSERVED" or physical_io["status"]!="OBSERVED_UNMAPPED":
            status="INCOMPLETE"
        result["cases"][label]={"status":status,"fingerprint":fingerprint,"benchmark_report":str(output),"pg_reference_bound":bound,
                               "reconciliation":reconciliation,"oom_kill_delta":oom_delta,"elapsed_seconds":elapsed,
                               "resource_before":before,"resource_after":after,"physical_io":physical_io}
    statuses={v["status"] for v in result["cases"].values()}
    result["status"]="FAIL" if "FAIL" in statuses else "EVIDENCE_READY_FOR_REVIEW" if statuses=={"EVIDENCE_READY_FOR_REVIEW"} else "NOT_RUN" if statuses=={"NOT_RUN"} else "INCOMPLETE"
    write_json(args.output,result)
    print(json.dumps({"status":result["status"],"output":str(args.output)}))
    return 0 if result["status"]=="EVIDENCE_READY_FOR_REVIEW" else 1 if result["status"]=="FAIL" else 2

if __name__=="__main__":
    sys.exit(main())
