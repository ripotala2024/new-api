#!/usr/bin/env python3
"""P1A semantic reference for Asia/Shanghai mixed-day and local bucket refresh.

Uses Phase 3's simplified RequestState and additive metrics. It is not the final
SQL/PG golden oracle, complete log schema, physical Parquet update algorithm, or
a low-memory implementation. Filtered windows rebuild only selected day buckets
from facts, never use a global rollup to answer a restricted scope.
"""
from __future__ import annotations

from datetime import date, datetime, time, timedelta
from typing import Iterable
from zoneinfo import ZoneInfo
from phase3_incremental import (
    DIMENSIONS, DayBucket, Query, RequestState, _business_key, _dimension_row,
    _finalise, _new_additive, _sort_result, allowed, canonical, normalize_event,
)

TZ = ZoneInfo("Asia/Shanghai")
SUPPORTED_SCOPES = {"all", "offline", "site-1-only", "site-2-only"}

def business_day(epoch: int) -> date:
    return datetime.fromtimestamp(epoch, TZ).date()

def day_bounds(day: date) -> tuple[int, int]:
    """Half-open business day; adapter converts legacy inclusive seconds."""
    return (int(datetime.combine(day,time.min,TZ).timestamp()),
            int(datetime.combine(day+timedelta(days=1),time.min,TZ).timestamp()))

def normalize_source(row: dict, local_site: str) -> dict:
    if not local_site or not str(local_site).strip():
        raise ValueError("stable local site identity required")
    raw = dict(row)
    if not raw.get("log_id") and not raw.get("id"):
        raise ValueError("source physical id required")
    raw["site"] = str(raw.get("site") or local_site).strip()
    if not raw["site"]:
        raise ValueError("site identity is empty")
    if raw.get("source_id") in (None, "", 0, "0"):
        raw["source_id"] = raw.get("log_id") or raw.get("id")
    if raw.get("type") is not None:
        typ = int(raw["type"])
        if typ not in (2,5):
            raise ValueError("only type 2/5 ranking facts supported by this reference")
        raw["is_error"] = typ == 5
    return normalize_event(raw)

def merge_buckets(buckets: Iterable[DayBucket]) -> dict:
    card = _new_additive()
    states = {}
    additive = {scope:{} for scope in DIMENSIONS}
    dim_states = {scope:{} for scope in DIMENSIONS}
    for b in buckets:
        for k,v in b.card_additive.items():
            card[k] += v
        for k,v in b.card_states.items():
            states.setdefault(k,RequestState()).merge(v)
        for scope in DIMENSIONS:
            for key,source in b.dimension_additive[scope].items():
                target=additive[scope].setdefault(key,_new_additive())
                for k,v in source.items():
                    target[k]+=v
            for key,source in b.dimension_states[scope].items():
                target=dim_states[scope].setdefault(key,{})
                for k,v in source.items():
                    target.setdefault(k,RequestState()).merge(v)
    return _sort_result({
        "statistics_card":_finalise(card,states),
        "rankings":{scope:[_dimension_row(key,row,dim_states[scope][key],states)
                           for key,row in additive[scope].items()] for scope in DIMENSIONS},
    })

def make_bucket(events: Iterable[dict]) -> DayBucket:
    bucket=DayBucket()
    for event in events:
        bucket.add(event)
    return bucket

class MixedDayRollup:
    """Offline COW day-bucket reference. In-memory indexes are copied for staging;
    this proves the rebuild set, not the eventual bounded-memory storage layout.
    All inputs are explicit authoritative row versions from an offline export.
    """
    def __init__(self, local_site: str):
        if not local_site.strip():
            raise ValueError("local site must be configured")
        self.local_site=local_site
        self.events={}
        self.days={}
        self.buckets={}

    def apply(self, changes: Iterable[dict]):
        next_state=MixedDayRollup(self.local_site)
        next_state.events=self.events.copy()
        next_state.days=self.days.copy()
        next_state.buckets=self.buckets.copy()
        dirty=set()
        changed=0
        def mutable(day):
            if day not in dirty:
                next_state.days[day]=next_state.days.get(day,{}).copy()
                dirty.add(day)
            return next_state.days[day]
        for raw in changes:
            event=normalize_source(raw,self.local_site)
            key=_business_key(event)
            old=next_state.events.get(key)
            if old is not None and canonical(old)==canonical(event):
                continue
            if old is not None:
                del mutable(business_day(old["created_at"]))[key]
            mutable(business_day(event["created_at"]))[key]=event
            next_state.events[key]=event
            changed+=1
        rebuilt=0
        for day in dirty:
            events=next_state.days[day]
            if events:
                next_state.buckets[day]=make_bucket(events.values())
                rebuilt+=len(events)
            else:
                del next_state.days[day]
                next_state.buckets.pop(day,None)
        return next_state,{"changed_rows":changed,"dirty_days":[d.isoformat() for d in sorted(dirty)],
                          "rebuilt_event_rows":rebuilt,"total_event_rows":len(next_state.events)}

    def query(self, query: Query):
        if query.end<query.start:
            raise ValueError("invalid window")
        if query.permission_scope not in SUPPORTED_SCOPES:
            raise ValueError("unsupported permission scope")
        start,end=query.start,query.end+1
        selected=[]
        full_days=[]
        fact_days=[]
        scans=0
        unrestricted=query.permission_scope in {"all","offline"} and not query.filters
        for day in sorted(self.days):
            left,right=day_bounds(day)
            if right<=start or left>=end:
                continue
            if unrestricted and start<=left and right<=end:
                selected.append(self.buckets[day])
                full_days.append(day.isoformat())
            else:
                rows=self.days[day].values()
                scans+=len(self.days[day])
                selected.append(make_bucket(e for e in rows if allowed(e,query)))
                fact_days.append(day.isoformat())
        return merge_buckets(selected),{
            "timezone":"Asia/Shanghai","rollup_days":full_days,"fact_days":fact_days,
            "fact_scan_events":scans,"filtered_fallback":not unrestricted,
            "boundary":"Phase 3 simplified metric semantics only; filtered fallback is not a production performance path",
        }
