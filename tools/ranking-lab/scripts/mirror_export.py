#!/usr/bin/env python3
"""Export a masked ranking snapshot from the isolated mirror PostgreSQL.

The script reads through kubectl and writes only a local DuckDB snapshot. It
does not modify Kubernetes resources or PostgreSQL.
"""

from __future__ import annotations

import argparse
import csv
import datetime as dt
import functools
import hashlib
import ipaddress
import json
import math
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tempfile
import time
from zoneinfo import ZoneInfo

import duckdb

NULL = "\\N"
COLUMNS = {
    "log_id": "BIGINT",
    "created_at": "BIGINT",
    "type": "INTEGER",
    "site": "VARCHAR",
    "request_id": "VARCHAR",
    "user_id": "BIGINT",
    "username": "VARCHAR",
    "token_id": "BIGINT",
    "token_name": "VARCHAR",
    "group_name": "VARCHAR",
    "model_name": "VARCHAR",
    "channel_id": "BIGINT",
    "quota": "BIGINT",
    "prompt_tokens": "BIGINT",
    "completion_tokens": "BIGINT",
    "use_time": "DOUBLE",
    "other": "VARCHAR",
}
DUCKDB_LIMITS = {"threads": "1", "memory_limit": "1024MB", "max_temp_directory_size": "6GB"}
SALT = b""


def checked(argv: list[str], timeout: int = 8) -> str:
    result = subprocess.run(argv, capture_output=True, text=True, timeout=timeout, check=False)
    if result.returncode:
        raise RuntimeError(f"环境检查失败：{argv[0]} 退出码 {result.returncode}")
    return result.stdout.strip()


def verify_mirror(host: str, namespace: str) -> str:
    addresses = checked(["ip", "-o", "-4", "addr", "show", "scope", "global"])
    api = checked(["kubectl", "config", "view", "--minify", "-o", "jsonpath={.clusters[0].cluster.server}"])
    if not re.search(rf"\binet {re.escape(host)}/", addresses) or api != "https://127.0.0.1:6443":
        raise RuntimeError("没有确认目标镜像主机或本机 k3s API。")
    pods = json.loads(checked([
        "kubectl", "--request-timeout=8s", "-n", namespace, "get", "pod", "-l", "app=postgres",
        "--field-selector=status.phase=Running", "-o", "json",
    ]))["items"]
    if len(pods) != 1 or pods[0]["status"].get("hostIP") != host or pods[0]["metadata"].get("deletionTimestamp"):
        raise RuntimeError("没有确认唯一的镜像 PostgreSQL Pod。")
    if ipaddress.ip_address(pods[0]["status"]["podIP"]) not in ipaddress.ip_network("10.42.0.0/16"):
        raise RuntimeError("数据库 Pod 地址不在预期镜像网段。")
    return pods[0]["metadata"]["name"]


def parse_time(value: str, timezone: ZoneInfo) -> dt.datetime:
    try:
        parsed = dt.datetime.fromisoformat(value)
    except ValueError as exc:
        raise argparse.ArgumentTypeError("时间格式应为 2026-11-01 或 2026-11-01T00:00:00") from exc
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone)
    return parsed.astimezone(timezone)


def masked(value: str, kind: str) -> str:
    if value in ("", NULL):
        return value
    match = re.fullmatch(r"(\s*)(.*?)(\s*)", value, re.S)
    left, key, right = match.groups()
    if not key:
        return value
    digest = hashlib.blake2b(key.encode(), key=SALT, digest_size=16).hexdigest()
    return f"{left}{kind}_{digest}{right}"


@functools.lru_cache(maxsize=32000)
def dimension(value: str, kind: str) -> str:
    return masked(value, kind)


def metrics(value: str) -> str:
    if value in ("", "{}", NULL):
        return value
    try:
        obj = json.loads(value)
    except (ValueError, RecursionError):
        return "{}"
    if not isinstance(obj, dict):
        return "{}"
    result = {}
    for key in ("cache_tokens", "cache_creation_tokens", "user_group_ratio", "group_ratio"):
        raw = obj.get(key)
        if isinstance(raw, bool) or not isinstance(raw, (int, float, str)):
            continue
        text = str(raw)
        if len(text) > 128:
            continue
        try:
            if key.endswith("ratio"):
                number = float(text)
                if math.isfinite(number):
                    result[key] = number
            elif re.fullmatch(r"[+-]?[0-9]+", text.strip()):
                number = int(text)
                if -(2**63) <= number < 2**63:
                    result[key] = number
        except (ValueError, OverflowError):
            pass
    return json.dumps(result, separators=(",", ":"), allow_nan=False)


class CopyFailure(RuntimeError):
    pass


def extract_slice(
    conn: duckdb.DuckDBPyConnection,
    pod: str,
    namespace: str,
    start: int,
    end: int,
    batch: Path,
    rows_per_insert: int = 30000,
    rate_mbps: float = 0.0,
    batch_delay_seconds: float = 0.0,
) -> int:
    remote = (
        'exec timeout 75s env -u PGHOST -u PGHOSTADDR -u PGSERVICE PGCONNECT_TIMEOUT=3 '
        'PGOPTIONS="-c default_transaction_read_only=on -c statement_timeout=45000 -c lock_timeout=750" '
        'psql -X -qAt -w -h /var/run/postgresql -U "${POSTGRES_USER:-postgres}" '
        '-d "${POSTGRES_DB:-${POSTGRES_USER:-postgres}}" -v ON_ERROR_STOP=1 -v VERBOSITY=sqlstate'
    )
    argv = ["kubectl", "--request-timeout=85s", "-n", namespace, "exec", "-i", pod, "-c", "postgres", "--", "sh", "-c", remote]
    sql = f"""BEGIN READ ONLY;
SET LOCAL max_parallel_workers_per_gather=0;
COPY (SELECT id,created_at,type,site,request_id,user_id,username,token_id,token_name,"group",model_name,
             channel_id,quota,prompt_tokens,completion_tokens,use_time,other
      FROM public.logs WHERE type IN (2,5) AND created_at>={start} AND created_at<{end})
TO STDOUT WITH (FORMAT CSV, NULL '\\N');
ROLLBACK;
"""
    columns = "{" + ",".join(f"'{key}':'{value}'" for key, value in COLUMNS.items()) + "}"
    insert = (
        "INSERT INTO sanitized SELECT * FROM read_csv(?, columns=" + columns +
        ", header=false, nullstr='\\N', allow_quoted_nulls=false, auto_detect=false)"
    )
    conn.execute("BEGIN TRANSACTION")
    count = 0
    try:
        # COPY 完成后再解析；匿名临时文件在进程终止时也不会留下原始日志文件。
        with tempfile.TemporaryFile(mode="w+", encoding="utf-8", newline="", dir=batch.parent) as raw_handle:
            proc = subprocess.run(
                argv,
                input=sql.encode(),
                stdout=raw_handle,
                stderr=subprocess.PIPE,
                timeout=90,
                check=False,
            )
            if proc.returncode:
                error = proc.stderr.decode(errors="replace")
                match = re.search(r"ERROR:\s*([0-9A-Z]{5})\b", error)
                raise CopyFailure(f"只读 COPY 未完成，退出码 {proc.returncode}，SQLSTATE {match[1] if match else '未取得'}。")
            raw_handle.seek(0)
            with batch.open("w", encoding="utf-8", newline="") as handle:
                writer = csv.writer(handle)
                insert_started = time.monotonic()

                def flush_batch() -> None:
                    nonlocal insert_started
                    handle.flush()
                    if rate_mbps > 0:
                        size = os.fstat(handle.fileno()).st_size
                        delay = size / (rate_mbps * 1024 * 1024) - (time.monotonic() - insert_started)
                        if delay > 0:
                            time.sleep(delay)
                    conn.execute(insert, [str(batch)])
                    handle.seek(0)
                    handle.truncate()
                    if batch_delay_seconds > 0:
                        time.sleep(batch_delay_seconds)
                    insert_started = time.monotonic()

                for row in csv.reader(raw_handle, strict=True):
                    if len(row) != len(COLUMNS):
                        raise CopyFailure(f"COPY 输出字段数量异常：收到 {len(row)} 列，预期 {len(COLUMNS)} 列。")
                    for position, kind in ((3, "site"), (6, "user"), (8, "token"), (9, "group"), (10, "model")):
                        row[position] = dimension(row[position], kind)
                    row[4] = masked(row[4], "req")
                    row[16] = metrics(row[16])
                    writer.writerow(row)
                    count += 1
                    if count % rows_per_insert == 0:
                        flush_batch()
                if count % rows_per_insert:
                    flush_batch()
        conn.execute("INSERT INTO export_slices VALUES (?, ?, ?)", [start, end, count])
        conn.execute("COMMIT")
    except csv.Error as exc:
        conn.execute("ROLLBACK")
        raise CopyFailure("COPY 输出不是完整 CSV，已回滚当前批次。") from exc
    except subprocess.TimeoutExpired as exc:
        conn.execute("ROLLBACK")
        raise CopyFailure("只读 COPY 超过 90 秒，已回滚当前批次。") from exc
    except BaseException:
        conn.execute("ROLLBACK")
        raise
    return count


def extract_with_retry(conn: duckdb.DuckDBPyConnection, pod: str, namespace: str, start: int, end: int, batch: Path, timezone: ZoneInfo, rows_per_insert: int = 30000, rate_mbps: float = 0.0, batch_delay_seconds: float = 0.0) -> None:
    if conn.execute("SELECT 1 FROM export_slices WHERE start_epoch=?", [start]).fetchone():
        return
    try:
        count = extract_slice(conn, pod, namespace, start, end, batch, rows_per_insert, rate_mbps, batch_delay_seconds)
        print(dt.datetime.fromtimestamp(start, timezone).isoformat(), count, flush=True)
    except CopyFailure as exc:
        if end - start <= 1800:
            raise
        print(str(exc), "缩小当前批次继续。", flush=True)
        middle = (start + end) // 2
        extract_with_retry(conn, pod, namespace, start, middle, batch, timezone, rows_per_insert, rate_mbps, batch_delay_seconds)
        extract_with_retry(conn, pod, namespace, middle, end, batch, timezone, rows_per_insert, rate_mbps, batch_delay_seconds)


def main() -> int:
    global SALT
    parser = argparse.ArgumentParser(description="从隔离镜像 PostgreSQL 导出脱敏排行快照")
    parser.add_argument("--start", required=True, help="开始时间，如 2026-11-01 或完整 ISO 时间")
    parser.add_argument("--end", required=True, help="结束时间，按整日输入时包含该日")
    parser.add_argument("--timezone", default="Asia/Shanghai")
    parser.add_argument("--output", required=True)
    parser.add_argument("--resume", action="store_true")
    parser.add_argument("--namespace", default="newapi-master")
    parser.add_argument("--mirror-host", default="172.17.94.180")
    parser.add_argument("--batch-seconds", type=int, default=21600)
    parser.add_argument("--rows-per-insert", type=int, default=30000)
    parser.add_argument("--rate-mbps", type=float, default=0.0, help="脱敏 CSV 送入 DuckDB 的批次节流目标（MiB/s），不是物理磁盘或 PG COPY 限速；0 表示不限")
    parser.add_argument("--batch-delay-seconds", type=float, default=0.0, help="每批写入后的固定停顿；仅在未设置速率上限时使用")
    args = parser.parse_args()
    if args.batch_seconds < 1800:
        parser.error("--batch-seconds 不能小于 1800")
    if args.rows_per_insert < 1000:
        parser.error("--rows-per-insert 不能小于 1000")
    if not all(math.isfinite(v) and v >= 0 for v in (args.rate_mbps, args.batch_delay_seconds)):
        parser.error("速率和批次停顿必须是非负有限数值")
    if args.rate_mbps > 0 and args.batch_delay_seconds > 0:
        parser.error("--rate-mbps 与 --batch-delay-seconds 只能使用一个")
    if args.rate_mbps > 0 and args.rate_mbps < 0.1:
        parser.error("--rate-mbps 不能低于 0.1")
    timezone = ZoneInfo(args.timezone)
    start_time = parse_time(args.start, timezone)
    end_time = parse_time(args.end, timezone)
    if end_time.hour == end_time.minute == end_time.second == end_time.microsecond == 0 and "T" not in args.end:
        end_time += dt.timedelta(days=1)
    if end_time <= start_time:
        parser.error("--end 必须晚于 --start")
    window_start, export_end = int(start_time.timestamp()), int(end_time.timestamp())

    csv.field_size_limit(16 * 1024 * 1024)
    pod = verify_mirror(args.mirror_host, args.namespace)
    os.umask(0o077)
    output = Path(args.output).resolve()
    state_path = output / ".export-state.json"
    if args.resume:
        if not state_path.is_file() or not (output / "staging.duckdb").is_file():
            raise RuntimeError("无法续传：缺少状态文件或 staging 数据库。")
        state = json.loads(state_path.read_text())
        if (state["window_start"], state["export_end"]) != (window_start, export_end):
            raise RuntimeError("续传参数与原导出范围不一致。")
        SALT = bytes.fromhex(state["local_salt"])
    else:
        output.mkdir(parents=True, exist_ok=True)
        if any(output.iterdir()):
            raise RuntimeError("输出目录不为空；续传请加 --resume。")
        SALT = secrets.token_bytes(32)
        state_path.write_text(json.dumps({"local_salt": SALT.hex(), "window_start": window_start, "export_end": export_end}))

    limits = {**DUCKDB_LIMITS, "temp_directory": str(output / "spill")}
    started = time.monotonic()
    conn = duckdb.connect(str(output / "staging.duckdb"), config=limits)
    try:
        conn.execute("CREATE TABLE IF NOT EXISTS sanitized (" + ",".join(f"{key} {value}" for key, value in COLUMNS.items()) + ")")
        conn.execute("CREATE TABLE IF NOT EXISTS export_slices (start_epoch BIGINT PRIMARY KEY, end_epoch BIGINT, row_count BIGINT)")
        cursor = window_start
        while cursor < export_end:
            existing = conn.execute("SELECT end_epoch FROM export_slices WHERE start_epoch=?", [cursor]).fetchone()
            if existing:
                cursor = existing[0]
                continue
            batch_end = min(window_start + (((cursor - window_start) // args.batch_seconds) + 1) * args.batch_seconds, export_end)
            future = conn.execute("SELECT min(start_epoch) FROM export_slices WHERE start_epoch>?", [cursor]).fetchone()[0]
            if future is not None:
                batch_end = min(batch_end, future)
            extract_with_retry(conn, pod, args.namespace, cursor, batch_end, output / "sanitized-batch.csv", timezone, args.rows_per_insert, args.rate_mbps, args.batch_delay_seconds)
            cursor = batch_end
        got = conn.execute("SELECT COUNT(*), min(created_at), max(created_at) FROM sanitized").fetchone()
        batches = conn.execute("SELECT start_epoch, end_epoch, row_count FROM export_slices ORDER BY start_epoch").fetchall()
        cursor = window_start
        for batch_start, batch_end, _ in batches:
            if batch_start != cursor or batch_end <= batch_start:
                raise RuntimeError("导出批次存在缺口或重叠。")
            cursor = batch_end
        if cursor != export_end or got[0] != sum(count for _, _, count in batches):
            raise RuntimeError("导出范围不完整或入表行数不一致。")
        temporary = output / "ranking-prepare.parquet"
        temporary.unlink(missing_ok=True)
        conn.execute("COPY sanitized TO ? (FORMAT PARQUET, COMPRESSION ZSTD)", [str(temporary)])
        temporary.replace(output / "ranking_raw.parquet")
    finally:
        conn.close()
    (output / "sanitized-batch.csv").unlink(missing_ok=True)
    with (output / "ranking_raw.parquet").open("rb") as handle:
        digest = hashlib.sha256()
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    manifest = {
        "schema_version": 1,
        "created_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        "source": "postgresql",
        "report_start": window_start,
        "report_end": export_end - 1,
        "export_start": window_start,
        "export_end": export_end - 1,
        "guard_days": 0,
        "log_columns": list(COLUMNS),
        "row_count": got[0],
        "min_created_at": got[1],
        "max_created_at": got[2],
        "raw_sha256": digest.hexdigest(),
        "channels_exported": False,
        "dimensions_masked": True,
        "raw_other_exported": False,
        "extract_s": round(time.monotonic() - started, 2),
    }
    (output / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
    (output / "staging.duckdb").unlink()
    state_path.unlink()
    print(json.dumps({"output": str(output), "rows": got[0]}, ensure_ascii=False), flush=True)
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (RuntimeError, ValueError, OSError, subprocess.SubprocessError, duckdb.Error) as exc:
        raise SystemExit(str(exc) if isinstance(exc, RuntimeError) else f"导出未完成：{type(exc).__name__}") from None
