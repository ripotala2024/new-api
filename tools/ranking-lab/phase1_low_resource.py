#!/usr/bin/env python3
"""P1A offline resource-evidence probe. No network, no DB credentials, no claims
of production acceptance. Run inside the actual isolated test cgroup.
"""
from __future__ import annotations
import argparse
import json
import pathlib
import sys

CPU_MAX = 1.0
MEMORY_MAX = 1024**3
SYNC_BYTES_PER_SECOND = 4_000_000

def read_value(path: pathlib.Path):
    try:
        return path.read_text().strip()
    except OSError:
        return None

def probe(root: pathlib.Path) -> dict:
    cpu = read_value(root / "cpu.max")
    memory = read_value(root / "memory.max")
    io_max = read_value(root / "io.max")
    io_stat = read_value(root / "io.stat")
    cpu_limit = None
    memory_limit = None
    try:
        quota, period = cpu.split()
        if quota != "max" and int(period)>0:
            cpu_limit = int(quota)/int(period)
    except (AttributeError, ValueError):
        pass
    try:
        memory_limit = int(memory)
    except (TypeError, ValueError):
        pass
    hard = []
    for line in (io_max or "").splitlines():
        device, *fields = line.split()
        values = dict(x.split("=",1) for x in fields if "=" in x)
        try:
            rbps, wbps = int(values["rbps"]), int(values["wbps"])
        except (KeyError, ValueError):
            rbps = wbps = None
        hard.append({"device":device,"configured":values,"combined_bytes_per_second":None if rbps is None else rbps+wbps,
                     "within_default_budget":None if rbps is None else rbps+wbps<=SYNC_BYTES_PER_SECOND})
    verified = cpu_limit is not None and 0<cpu_limit<=CPU_MAX and memory_limit is not None and 0<memory_limit<=MEMORY_MAX
    return {"schema_version":1,"status":"RESOURCE_LIMITS_OBSERVED" if verified else "NOT_ATTESTED",
            "cpu_limit":cpu_limit,"memory_limit_bytes":memory_limit,
            "memory_current":read_value(root/"memory.current"),"memory_peak":read_value(root/"memory.peak"),
            "memory_events":read_value(root/"memory.events"),"cpu_stat":read_value(root/"cpu.stat"),
            "io_stat":io_stat,"io_max":hard,"default_app_budget_bytes_per_second":SYNC_BYTES_PER_SECOND,
            "hard_limit_status":"CONFIGURED_UNMAPPED" if hard else "UNAVAILABLE_OR_UNCONFIGURED",
            "boundary":"Raw cgroup v2 observation only; not device mapping, throughput, continuous load or production acceptance."}

def current_cgroup_root() -> pathlib.Path:
    # Containers normally expose the current cgroup as root; on hosts resolve the
    # process's unified cgroup path rather than sampling an unrelated parent.
    root=pathlib.Path("/sys/fs/cgroup")
    membership=read_value(pathlib.Path("/proc/self/cgroup"))
    for line in (membership or "").splitlines():
        if line.startswith("0::"):
            candidate=root/line[3:].lstrip("/")
            if (candidate/"cpu.max").is_file():
                root=candidate
            elif line[3:]!="/":
                # Nonstandard mount root: fail closed rather than attest unrelated root.
                root=root/"__unresolved_cgroup__"
            break
    return root

def main() -> int:
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--output",type=pathlib.Path,required=True)
    args=p.parse_args()
    result=probe(current_cgroup_root())
    args.output.parent.mkdir(parents=True,exist_ok=True)
    args.output.write_text(json.dumps(result,indent=2)+"\n",encoding="utf-8")
    print(result["status"])
    return 0 if result["status"]=="RESOURCE_LIMITS_OBSERVED" else 2

if __name__=="__main__":
    sys.exit(main())
