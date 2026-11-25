#!/usr/bin/env python3
"""Offline DuckDB prototype for new-api ranking validation.

The tool deliberately stays outside the online new-api request path. It takes a
repeatable PostgreSQL snapshot, materializes narrow ranking events, evaluates
all ranking scopes with one request-state implementation, and emits artifacts
for reconciliation and benchmarking.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import hashlib
import pathlib
import time
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from typing import Any, Iterable


SCOPES = ("user", "token", "group", "model", "channel")
RAW_COLUMNS = (
    "log_id",
    "created_at",
    "type",
    "site",
    "request_id",
    "user_id",
    "username",
    "token_id",
    "token_name",
    "group_name",
    "model_name",
    "channel_id",
    "quota",
    "prompt_tokens",
    "completion_tokens",
    "use_time",
    "other",
)


@dataclass(frozen=True)
class QueryParams:
    scope: str
    start: int
    end: int
    username: str | None = None
    user_id: int | None = None
    limit: int = 0
    offset: int = 0
    include_models: bool = False


def require_duckdb():
    try:
        import duckdb  # type: ignore
    except ImportError as exc:
        raise SystemExit(
            "缺少 DuckDB Python 包，请先执行: pip install -r requirements.txt"
        ) from exc
    return duckdb


def sql_literal(value: str) -> str:
    return "'" + value.replace("'", "''") + "'"


def normalized_request_key(site: Any, request_id: Any, log_id: Any) -> str:
    request = "" if request_id is None else str(request_id).strip()
    if request:
        return f"{'' if site is None else site}\x1f{request}"
    return f"__missing__:{'' if site is None else site}:{log_id}"


def parse_epoch(value: str) -> int:
    try:
        parsed = int(value)
    except ValueError as exc:
        raise argparse.ArgumentTypeError(f"时间必须是 Unix 秒级整数: {value}") from exc
    if parsed <= 0:
        raise argparse.ArgumentTypeError("时间必须大于 0")
    return parsed


def load_json(path: pathlib.Path) -> Any:
    with path.open(encoding="utf-8") as handle:
        return json.load(handle)


def file_sha256(path: pathlib.Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def write_json(path: pathlib.Path, value: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("w", encoding="utf-8") as handle:
        json.dump(value, handle, ensure_ascii=False, indent=2, sort_keys=True)
        handle.write("\n")


def write_manifest(path: pathlib.Path, manifest: dict[str, Any]) -> None:
    write_json(path, manifest)


def open_readonly_database(
    path: pathlib.Path,
    threads: int | None = None,
    memory_limit: str | None = None,
    temp_directory: str | None = None,
):
    duckdb = require_duckdb()
    conn = duckdb.connect(str(path), read_only=True)
    # All result queries have explicit ORDER BY clauses. Disabling insertion
    # order preservation reduces temporary memory pressure during wide scans.
    conn.execute("SET preserve_insertion_order = false")
    if threads is not None:
        if threads <= 0:
            raise ValueError("threads 必须大于 0")
        conn.execute(f"SET threads = {threads}")
    if memory_limit:
        conn.execute(f"SET memory_limit = {sql_literal(memory_limit)}")
    if temp_directory:
        conn.execute(f"SET temp_directory = {sql_literal(str(pathlib.Path(temp_directory).resolve()))}")
    return conn


def snapshot(args: argparse.Namespace) -> int:
    duckdb = require_duckdb()
    output = pathlib.Path(args.output).resolve()
    if output.exists() and any(output.iterdir()) and not args.force:
        raise SystemExit(f"输出目录已有文件，请使用 --force 覆盖: {output}")
    output.mkdir(parents=True, exist_ok=True)
    if args.force:
        for artifact in ("ranking_raw.parquet", "channels.parquet", "ranking.duckdb", "manifest.json"):
            artifact_path = output / artifact
            if artifact_path.exists():
                artifact_path.unlink()
    raw_path = output / "ranking_raw.parquet"
    channels_path = output / "channels.parquet"
    exported_start = args.start - args.guard_days * 86400
    exported_end = args.end + args.guard_days * 86400

    conn = duckdb.connect()
    try:
        conn.execute("INSTALL postgres")
        conn.execute("LOAD postgres")
        conn.execute("SET pg_pool_max_connections = 1")
        conn.execute("SET pg_use_ctid_scan = false")
        conn.execute(
            f"ATTACH {sql_literal(args.dsn)} AS pg "
            "(TYPE postgres, READ_ONLY, SCHEMA 'public')"
        )
        select_columns = ", ".join(
            [
                "id AS log_id",
                "created_at",
                "type",
                "site",
                "request_id",
                "user_id",
                "username",
                "token_id",
                "token_name",
                "\"group\" AS group_name",
                "model_name",
                "channel_id",
                "quota",
                "prompt_tokens",
                "completion_tokens",
                "use_time",
                "other",
            ]
        )
        export_sql = f"""
            COPY (
                SELECT {select_columns}
                FROM pg.logs
                WHERE type IN (2, 5)
                  AND created_at >= {exported_start}
                  AND created_at <= {exported_end}
                ORDER BY created_at, id
            ) TO {sql_literal(str(raw_path))}
            (FORMAT PARQUET, COMPRESSION ZSTD)
        """
        conn.execute(export_sql)

        if args.channels_dsn:
            conn.execute(
                f"ATTACH {sql_literal(args.channels_dsn)} AS main_pg "
                "(TYPE postgres, READ_ONLY, SCHEMA 'public')"
            )
            conn.execute(
                f"COPY (SELECT id, name FROM main_pg.channels ORDER BY id) "
                f"TO {sql_literal(str(channels_path))} "
                "(FORMAT PARQUET, COMPRESSION ZSTD)"
            )
    finally:
        conn.close()

    check = duckdb.connect()
    try:
        stats = check.execute(
            f"SELECT COUNT(*) AS row_count, MIN(created_at), MAX(created_at) "
            f"FROM read_parquet({sql_literal(str(raw_path))})"
        ).fetchone()
    finally:
        check.close()

    manifest = {
        "schema_version": 1,
        "created_at": datetime.now(timezone.utc).isoformat(),
        "source": "postgresql",
        "report_start": args.start,
        "report_end": args.end,
        "export_start": exported_start,
        "export_end": exported_end,
        "guard_days": args.guard_days,
        "log_columns": list(RAW_COLUMNS),
        "row_count": stats[0],
        "min_created_at": stats[1],
        "max_created_at": stats[2],
        "raw_sha256": file_sha256(raw_path),
        "channels_exported": channels_path.exists(),
    }
    write_manifest(output / "manifest.json", manifest)
    print(json.dumps(manifest, ensure_ascii=False, indent=2))
    return 0


def prepare(args: argparse.Namespace) -> int:
    duckdb = require_duckdb()
    snapshot_dir = pathlib.Path(args.snapshot).resolve()
    raw_path = snapshot_dir / "ranking_raw.parquet"
    if not raw_path.exists():
        raise SystemExit(f"缺少快照文件: {raw_path}")
    database_path = snapshot_dir / "ranking.duckdb"
    if database_path.exists() and args.force:
        database_path.unlink()
    conn = duckdb.connect(str(database_path))
    try:
        raw = sql_literal(str(raw_path))
        conn.execute(
            f"""
            CREATE OR REPLACE TABLE ranking_events AS
            WITH raw AS (
                SELECT
                    CAST(log_id AS BIGINT) AS log_id,
                    created_at,
                    CAST(type AS INTEGER) AS type,
                    CAST(site AS VARCHAR) AS site,
                    CAST(request_id AS VARCHAR) AS request_id,
                    CAST(user_id AS BIGINT) AS user_id,
                    CAST(username AS VARCHAR) AS username,
                    CAST(token_id AS BIGINT) AS token_id,
                    CAST(token_name AS VARCHAR) AS token_name,
                    CAST(group_name AS VARCHAR) AS group_name,
                    CAST(model_name AS VARCHAR) AS model_name,
                    CAST(channel_id AS BIGINT) AS channel_id,
                    COALESCE(CAST(quota AS BIGINT), 0) AS quota,
                    COALESCE(CAST(prompt_tokens AS BIGINT), 0) AS prompt_tokens,
                    COALESCE(CAST(completion_tokens AS BIGINT), 0) AS completion_tokens,
                    COALESCE(CAST(use_time AS DOUBLE), 0) AS use_time,
                    CAST(other AS VARCHAR) AS other
                FROM read_parquet({raw})
            ), parsed AS (
                SELECT
                    *,
                    NULLIF(TRIM(COALESCE(request_id, '')), '') AS request_key,
                    json_valid(COALESCE(other, '')) AS other_valid,
                    CASE WHEN json_valid(COALESCE(other, ''))
                        THEN TRY_CAST(json_extract_string(other, '$.cache_tokens') AS BIGINT)
                        ELSE NULL END AS cache_tokens,
                    CASE WHEN json_valid(COALESCE(other, ''))
                        THEN TRY_CAST(json_extract_string(other, '$.cache_creation_tokens') AS BIGINT)
                        ELSE NULL END AS cache_creation_tokens,
                    CASE WHEN json_valid(COALESCE(other, ''))
                        THEN TRY_CAST(json_extract_string(other, '$.user_group_ratio') AS DOUBLE)
                        ELSE NULL END AS user_group_ratio,
                    CASE WHEN json_valid(COALESCE(other, ''))
                        THEN TRY_CAST(json_extract_string(other, '$.group_ratio') AS DOUBLE)
                        ELSE NULL END AS group_ratio
                FROM raw
            )
            SELECT
                *,
                CASE
                    WHEN type = 2 AND COALESCE(user_group_ratio, 0) > 0
                        THEN quota / user_group_ratio
                    WHEN type = 2 AND COALESCE(group_ratio, 0) > 0
                        THEN quota / group_ratio
                    WHEN type = 2 THEN quota
                    ELSE 0
                END AS original_quota,
                request_id AS pg_compat_key,
                CASE
                    WHEN request_key IS NOT NULL
                        THEN COALESCE(site, '') || chr(31) || request_key
                    ELSE '__missing__:' || COALESCE(site, '') || ':' || CAST(log_id AS VARCHAR)
                END AS canonical_key,
                CASE
                    WHEN request_key IS NOT NULL
                        THEN COALESCE(site, '') || chr(31) || request_key
                    ELSE '__missing__:' || COALESCE(site, '') || ':' || CAST(log_id AS VARCHAR)
                END AS request_identity
            FROM parsed
            """
        )
        channels_path = snapshot_dir / "channels.parquet"
        if channels_path.exists():
            conn.execute(
                f"CREATE OR REPLACE TABLE channels AS SELECT CAST(id AS BIGINT) AS id, CAST(name AS VARCHAR) AS name FROM read_parquet({sql_literal(str(channels_path))})"
            )
        else:
            conn.execute("CREATE OR REPLACE TABLE channels (id BIGINT, name VARCHAR)")
        conn.execute(
            """
            CREATE OR REPLACE TABLE request_facts AS
            SELECT
                request_identity,
                BOOL_OR(type = 2) AS has_success,
                MIN(CASE WHEN type = 5 THEN created_at END) AS first_error_at,
                MIN(CASE WHEN type = 2 THEN created_at END) AS first_success_at,
                MAX(created_at) AS last_event_at,
                SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END)::BIGINT AS error_attempts,
                MAX(type)::INTEGER AS final_type
            FROM ranking_events
            WHERE type IN (2, 5)
            GROUP BY request_identity
            """
        )
        count = conn.execute("SELECT COUNT(*) FROM ranking_events").fetchone()[0]
        facts = conn.execute("SELECT COUNT(*) FROM request_facts").fetchone()[0]
    finally:
        conn.close()

    manifest_path = snapshot_dir / "manifest.json"
    manifest = load_json(manifest_path) if manifest_path.exists() else {}
    manifest.update(
        {
            "database": str(database_path),
            "ranking_events_count": count,
            "request_facts_count": facts,
            "prepared_at": datetime.now(timezone.utc).isoformat(),
        }
    )
    write_manifest(snapshot_dir / "manifest.json", manifest)
    print(json.dumps({"database": str(database_path), "events": count, "facts": facts}, indent=2))
    return 0


def scope_columns(scope: str) -> list[str]:
    if scope == "user":
        return ["user_id", "username"]
    if scope == "token":
        return ["token_id", "token_name", "username", "group_name"]
    if scope == "group":
        return ["group_name"]
    if scope == "model":
        return ["model_name"]
    if scope == "channel":
        return ["channel_id", "channel_name"]
    raise ValueError(f"不支持的排行维度: {scope}")


def result_key(scope: str, row: dict[str, Any]) -> tuple[Any, ...]:
    if scope == "user":
        return (row.get("user_id"), row.get("username"))
    if scope == "token":
        return tuple(row.get(key) for key in ("token_id", "token_name", "username", "group_name"))
    if scope == "group":
        return (row.get("group_name"),)
    if scope == "model":
        return (row.get("model_name"),)
    if scope == "channel":
        return (row.get("channel_id"),)
    raise ValueError(f"不支持的排行维度: {scope}")


def build_filters(params: QueryParams) -> tuple[str, list[Any]]:
    clauses = ["created_at >= ?", "created_at <= ?"]
    values: list[Any] = [params.start, params.end]
    if params.username:
        clauses.append("username = ?")
        values.append(params.username)
    if params.user_id is not None:
        clauses.append("user_id = ?")
        values.append(params.user_id)
    return " AND ".join(clauses), values


def aggregate_sql(scope: str, limit: int) -> str:
    groups = ", ".join(scope_columns(scope))
    if scope == "user":
        order = "quota DESC, user_id NULLS LAST, username NULLS LAST"
    elif scope == "token":
        order = "quota DESC, token_id NULLS LAST, token_name NULLS LAST, group_name NULLS LAST"
    elif scope == "group":
        order = "quota DESC, group_name NULLS LAST"
    elif scope == "model":
        order = "quota DESC, model_name NULLS LAST"
    else:
        order = "quota DESC, channel_id NULLS LAST, channel_name NULLS LAST"
    limit_sql = "" if limit <= 0 else " LIMIT ? OFFSET ?"
    return f"""
        SELECT
            {groups},
            COALESCE(SUM(CASE WHEN type = 2 THEN quota ELSE 0 END), 0)::BIGINT AS quota,
            COALESCE(SUM(CASE WHEN type = 2 THEN original_quota ELSE 0 END), 0)::DOUBLE AS original_quota,
            COALESCE(SUM(prompt_tokens), 0)::BIGINT AS prompt_tokens,
            COALESCE(SUM(completion_tokens), 0)::BIGINT AS completion_tokens,
            COALESCE(SUM(cache_tokens), 0)::BIGINT AS cache_tokens,
            COALESCE(SUM(cache_creation_tokens), 0)::BIGINT AS cache_creation_tokens,
            COUNT(DISTINCT request_identity)::BIGINT AS request_count,
            COUNT(DISTINCT CASE WHEN type = 5 AND NOT success_by_end THEN request_identity END)::BIGINT AS error_count,
            COUNT(DISTINCT CASE WHEN type = 5 AND success_by_end THEN request_identity END)::BIGINT AS retry_success_request_count,
            COUNT(DISTINCT CASE WHEN type = 5 AND NOT success_by_end THEN request_identity END)::BIGINT AS retry_failed_request_count,
            COUNT(DISTINCT CASE WHEN type = 5 AND NOT success_by_end AND error_attempts = 1 THEN request_identity END)::BIGINT AS single_failure_request_count,
            SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END)::BIGINT AS error_attempt_count,
            SUM(CASE WHEN type = 5 AND request_key IS NULL THEN 1 ELSE 0 END)::BIGINT AS missing_id_error_count,
            COALESCE(AVG(use_time), 0)::DOUBLE AS avg_use_time
        FROM window_events
        GROUP BY {groups}
        ORDER BY {order}{limit_sql}
    """


def row_to_dict(description: Iterable[Any], row: Iterable[Any]) -> dict[str, Any]:
    result: dict[str, Any] = {}
    for column, value in zip(description, row):
        if isinstance(value, float) and (math.isnan(value) or math.isinf(value)):
            value = None
        result[column[0]] = value
    return result


def prepare_window_events(conn: Any, params: QueryParams) -> float:
    filter_sql, filter_values = build_filters(params)
    started = time.perf_counter()
    conn.execute("DROP TABLE IF EXISTS window_events")
    conn.execute(
        f"""
        CREATE TEMP TABLE window_events AS
        SELECT
            e.user_id,
            e.username,
            e.token_id,
            e.token_name,
            e.group_name,
            e.model_name,
            e.channel_id,
            COALESCE(c.name, 'Channel #' || CAST(e.channel_id AS VARCHAR)) AS channel_name,
            e.type,
            e.request_key,
            e.request_identity,
            e.quota,
            e.original_quota,
            e.prompt_tokens,
            e.completion_tokens,
            e.cache_tokens,
            e.cache_creation_tokens,
            e.use_time,
            COALESCE(f.first_success_at IS NOT NULL AND f.first_success_at <= ?, FALSE) AS success_by_end,
            COALESCE(f.error_attempts, 0)::BIGINT AS error_attempts
        FROM ranking_events e
        JOIN request_facts f USING (request_identity)
        LEFT JOIN channels c ON c.id = e.channel_id
        WHERE e.type IN (2, 5) AND {filter_sql}
        """,
        [params.end, *filter_values],
    )
    return (time.perf_counter() - started) * 1000


def decorate_rows(rows: list[dict[str, Any]]) -> None:
    for row in rows:
        row["total_tokens"] = sum(
            int(row.get(key) or 0)
            for key in ("prompt_tokens", "completion_tokens", "cache_tokens", "cache_creation_tokens")
        )
        request_count = int(row.get("request_count") or 0)
        row["error_rate"] = (int(row.get("error_count") or 0) / request_count * 100) if request_count else 0.0


def query_scope(
    conn: Any, params: QueryParams, prepare: bool = True
) -> tuple[list[dict[str, Any]], dict[str, Any]]:
    prep_ms = prepare_window_events(conn, params) if prepare else 0.0
    query = aggregate_sql(params.scope, params.limit)
    values: list[Any] = []
    if params.limit > 0:
        values.extend([params.limit, params.offset])
    started = time.perf_counter()
    cursor = conn.execute(query, values)
    rows = [row_to_dict(cursor.description, row) for row in cursor.fetchall()]
    aggregate_ms = (time.perf_counter() - started) * 1000
    decorate_rows(rows)
    return rows, {"window_prepare_ms": prep_ms, "aggregate_ms": aggregate_ms}


def execute_scope_batch(conn: Any, params_list: list[QueryParams]) -> tuple[list[dict[str, Any]], float]:
    if not params_list:
        return [], 0.0
    base = asdict(params_list[0])
    base.pop("scope")
    for params in params_list[1:]:
        candidate = asdict(params)
        candidate.pop("scope")
        if candidate != base:
            raise ValueError("同一批次的排行参数必须一致，只有 scope 可以不同")
    batch_started = time.perf_counter()
    shared_prepare_ms = prepare_window_events(conn, params_list[0])
    results: list[dict[str, Any]] = []
    for params in params_list:
        scope_started = time.perf_counter()
        rows, timings = query_scope(conn, params, prepare=False)
        model_details = query_model_details(conn, params, rows)
        timings["window_prepare_ms"] = shared_prepare_ms
        timings["shared_window_prepare_ms"] = shared_prepare_ms
        timings["scope_total_ms"] = (time.perf_counter() - scope_started) * 1000
        results.append(
            {
                "schema_version": 1,
                "scope": params.scope,
                "parameters": asdict(params),
                "rows": rows,
                "model_details": model_details,
                "timings": timings,
            }
        )
    return results, (time.perf_counter() - batch_started) * 1000


def run_scope_batch(
    database: pathlib.Path,
    params_list: list[QueryParams],
    threads: int | None = None,
    memory_limit: str | None = None,
    temp_directory: str | None = None,
) -> tuple[list[dict[str, Any]], float]:
    conn = open_readonly_database(database, threads, memory_limit, temp_directory)
    try:
        return execute_scope_batch(conn, params_list)
    finally:
        conn.close()

def query_model_details(conn: Any, params: QueryParams, ranking_rows: list[dict[str, Any]]) -> list[dict[str, Any]]:
    if params.scope != "token" or not params.include_models or not ranking_rows:
        return []
    # Model details follow the selected token rows, including pagination, just
    # like the current new-api endpoint.
    conn.execute("DROP TABLE IF EXISTS selected_tokens")
    conn.execute(
        """
        CREATE TEMP TABLE selected_tokens (
            token_id BIGINT,
            token_name VARCHAR,
            username VARCHAR,
            group_name VARCHAR
        )
        """
    )
    conn.executemany(
        "INSERT INTO selected_tokens VALUES (?, ?, ?, ?)",
        [
            (row.get("token_id"), row.get("token_name"), row.get("username"), row.get("group_name"))
            for row in ranking_rows
        ],
    )
    cursor = conn.execute(
        """
        SELECT
            e.token_id, e.token_name, e.username, e.group_name, e.model_name,
            COALESCE(SUM(CASE WHEN e.type = 2 THEN e.quota ELSE 0 END), 0)::BIGINT AS quota,
            COALESCE(SUM(CASE WHEN e.type = 2 THEN e.original_quota ELSE 0 END), 0)::DOUBLE AS original_quota,
            COALESCE(SUM(e.prompt_tokens), 0)::BIGINT AS prompt_tokens,
            COALESCE(SUM(e.completion_tokens), 0)::BIGINT AS completion_tokens,
            COALESCE(SUM(e.cache_tokens), 0)::BIGINT AS cache_tokens,
            COALESCE(SUM(e.cache_creation_tokens), 0)::BIGINT AS cache_creation_tokens,
            COUNT(DISTINCT e.request_identity)::BIGINT AS request_count,
            COUNT(DISTINCT CASE WHEN e.type = 5 AND NOT e.success_by_end THEN e.request_identity END)::BIGINT AS error_count,
            COUNT(DISTINCT CASE WHEN e.type = 5 AND e.success_by_end THEN e.request_identity END)::BIGINT AS retry_success_request_count,
            COUNT(DISTINCT CASE WHEN e.type = 5 AND NOT e.success_by_end THEN e.request_identity END)::BIGINT AS retry_failed_request_count,
            COALESCE(AVG(e.use_time), 0)::DOUBLE AS avg_use_time
        FROM window_events e
        JOIN selected_tokens s
          ON e.token_id IS NOT DISTINCT FROM s.token_id
         AND e.token_name IS NOT DISTINCT FROM s.token_name
         AND e.username IS NOT DISTINCT FROM s.username
         AND e.group_name IS NOT DISTINCT FROM s.group_name
        GROUP BY e.token_id, e.token_name, e.username, e.group_name, e.model_name
        ORDER BY quota DESC, e.token_id NULLS LAST, e.model_name NULLS LAST
        """
    )
    details = [row_to_dict(cursor.description, row) for row in cursor.fetchall()]
    for row in details:
        row["total_tokens"] = sum(
            int(row.get(key) or 0)
            for key in ("prompt_tokens", "completion_tokens", "cache_tokens", "cache_creation_tokens")
        )
        request_count = int(row.get("request_count") or 0)
        row["error_rate"] = (int(row.get("error_count") or 0) / request_count * 100) if request_count else 0.0
    return details


def query_one(
    database: pathlib.Path,
    params: QueryParams,
    threads: int | None = None,
    memory_limit: str | None = None,
    temp_directory: str | None = None,
) -> dict[str, Any]:
    results, batch_total_ms = run_scope_batch(database, [params], threads, memory_limit, temp_directory)
    result = results[0]
    result["timings"]["total_ms"] = batch_total_ms
    result["timings"]["batch_total_ms"] = batch_total_ms
    return result


def query(args: argparse.Namespace) -> int:
    snapshot_dir = pathlib.Path(args.snapshot).resolve()
    database = snapshot_dir / "ranking.duckdb"
    if not database.exists():
        raise SystemExit(f"缺少 DuckDB 文件，请先执行 prepare: {database}")
    scopes = SCOPES if args.scope == "all" else (args.scope,)
    params_list = [
        QueryParams(
            scope=scope,
            start=args.start,
            end=args.end,
            username=args.username,
            user_id=args.user_id,
            limit=args.limit,
            offset=args.offset,
            include_models=args.include_models,
        )
        for scope in scopes
    ]
    output = pathlib.Path(args.output).resolve() if args.output else snapshot_dir / "duckdb-results"
    output.mkdir(parents=True, exist_ok=True)
    results, batch_total_ms = run_scope_batch(
        database, params_list, args.threads, args.memory_limit, args.temp_directory
    )
    for result in results:
        result["timings"]["batch_total_ms"] = batch_total_ms
        path = output / f"{result['scope']}.json"
        write_json(path, result)
        print(f"{result['scope']}: {result['timings']['scope_total_ms']:.1f} ms, shared window {result['timings']['shared_window_prepare_ms']:.1f} ms -> {path}")
    print(f"batch total: {batch_total_ms:.1f} ms")
    return 0


def benchmark(args: argparse.Namespace) -> int:
    snapshot_dir = pathlib.Path(args.snapshot).resolve()
    database = snapshot_dir / "ranking.duckdb"
    scopes = SCOPES if args.scope == "all" else (args.scope,)
    params_list = [
        QueryParams(
            scope=scope,
            start=args.start,
            end=args.end,
            username=args.username,
            user_id=args.user_id,
            limit=args.limit,
            offset=args.offset,
            include_models=args.include_models,
        )
        for scope in scopes
    ]
    output = pathlib.Path(args.output).resolve() if args.output else snapshot_dir / "benchmark"
    output.mkdir(parents=True, exist_ok=True)
    report: dict[str, Any] = {
        "schema_version": 1,
        "scopes": {},
        "created_at": datetime.now(timezone.utc).isoformat(),
        "database_size_bytes": database.stat().st_size,
        "parquet_size_bytes": (snapshot_dir / "ranking_raw.parquet").stat().st_size if (snapshot_dir / "ranking_raw.parquet").exists() else 0,
        "runtime": {
            "threads": args.threads,
            "memory_limit": args.memory_limit,
            "temp_directory": args.temp_directory,
            "preserve_insertion_order": False,
        },
        "batch": {"cold_ms": [], "hot_ms": []},
    }
    scope_samples = {
        scope: {"cold_ms": [], "hot_ms": [], "window_prepare_ms": []}
        for scope in scopes
    }
    for _ in range(args.cold_runs):
        results, batch_ms = run_scope_batch(
            database, params_list, args.threads, args.memory_limit, args.temp_directory
        )
        report["batch"]["cold_ms"].append(batch_ms)
        for result in results:
            scope = result["scope"]
            scope_samples[scope]["cold_ms"].append(result["timings"]["scope_total_ms"])
            scope_samples[scope]["window_prepare_ms"].append(result["timings"]["shared_window_prepare_ms"])
    conn = open_readonly_database(
        database, args.threads, args.memory_limit, args.temp_directory
    )
    try:
        for _ in range(args.hot_runs):
            results, batch_ms = execute_scope_batch(conn, params_list)
            report["batch"]["hot_ms"].append(batch_ms)
            for result in results:
                scope = result["scope"]
                scope_samples[scope]["hot_ms"].append(result["timings"]["scope_total_ms"])
                scope_samples[scope]["window_prepare_ms"].append(result["timings"]["shared_window_prepare_ms"])
    finally:
        conn.close()
    for scope, samples in scope_samples.items():
        report["scopes"][scope] = {
            **samples,
            "cold_avg_ms": sum(samples["cold_ms"]) / len(samples["cold_ms"]) if samples["cold_ms"] else 0,
            "hot_avg_ms": sum(samples["hot_ms"]) / len(samples["hot_ms"]) if samples["hot_ms"] else 0,
            "window_prepare_avg_ms": sum(samples["window_prepare_ms"]) / len(samples["window_prepare_ms"]) if samples["window_prepare_ms"] else 0,
        }
    report["batch"]["cold_avg_ms"] = sum(report["batch"]["cold_ms"]) / len(report["batch"]["cold_ms"]) if report["batch"]["cold_ms"] else 0
    report["batch"]["hot_avg_ms"] = sum(report["batch"]["hot_ms"]) / len(report["batch"]["hot_ms"]) if report["batch"]["hot_ms"] else 0
    path = output / "benchmark.json"
    write_json(path, report)
    print(json.dumps(report, ensure_ascii=False, indent=2))
    return 0


def iter_result_files(path: pathlib.Path) -> dict[str, pathlib.Path]:
    if path.is_file():
        payload = load_json(path)
        scope = payload.get("scope")
        if not scope:
            raise ValueError(f"结果文件缺少 scope: {path}")
        return {scope: path}
    result = {}
    for scope in SCOPES:
        candidate = path / f"{scope}.json"
        if candidate.exists():
            result[scope] = candidate
    return result


def scalar_equal(left: Any, right: Any, absolute: float, relative: float) -> bool:
    if left is None or right is None:
        return left == right
    if isinstance(left, (int, float)) and isinstance(right, (int, float)):
        return math.isclose(float(left), float(right), abs_tol=absolute, rel_tol=relative)
    return left == right


def compare_rows(
    left_rows: list[dict[str, Any]],
    right_rows: list[dict[str, Any]],
    key_fields: tuple[str, ...],
    absolute: float,
    relative: float,
) -> list[dict[str, Any]]:
    left_by_key = {tuple(row.get(field) for field in key_fields): row for row in left_rows}
    right_by_key = {tuple(row.get(field) for field in key_fields): row for row in right_rows}
    keys = sorted(set(left_by_key) | set(right_by_key), key=str)
    differences: list[dict[str, Any]] = []
    fields = sorted({field for row in left_by_key.values() for field in row} | {field for row in right_by_key.values() for field in row})
    for key in keys:
        lrow = left_by_key.get(key)
        rrow = right_by_key.get(key)
        if lrow is None or rrow is None:
            differences.append({"key": key, "kind": "missing_row", "left": lrow, "right": rrow})
            continue
        for field in fields:
            if field in ("error_rate", "total_tokens") or field in key_fields:
                continue
            if not scalar_equal(lrow.get(field), rrow.get(field), absolute, relative):
                differences.append({"key": key, "field": field, "left": lrow.get(field), "right": rrow.get(field)})
    return differences


def reconcile_scope(scope: str, left: dict[str, Any], right: dict[str, Any], absolute: float, relative: float) -> dict[str, Any]:
    key_fields = {
        "user": ("user_id", "username"),
        "token": ("token_id", "token_name", "username", "group_name"),
        "group": ("group_name",),
        "model": ("model_name",),
        "channel": ("channel_id",),
    }[scope]
    differences = compare_rows(left.get("rows", []), right.get("rows", []), key_fields, absolute, relative)
    detail_differences: list[dict[str, Any]] = []
    if scope == "token":
        detail_differences = compare_rows(
            left.get("model_details", []),
            right.get("model_details", []),
            ("token_id", "token_name", "username", "group_name", "model_name"),
            absolute,
            relative,
        )
    return {
        "scope": scope,
        "left_rows": len(left.get("rows", [])),
        "right_rows": len(right.get("rows", [])),
        "difference_count": len(differences) + len(detail_differences),
        "differences": differences,
        "model_detail_difference_count": len(detail_differences),
        "model_detail_differences": detail_differences,
    }


def reconcile(args: argparse.Namespace) -> int:
    left_files = iter_result_files(pathlib.Path(args.postgres).resolve())
    right_files = iter_result_files(pathlib.Path(args.duckdb).resolve())
    scopes = sorted(set(left_files) | set(right_files))
    reports = []
    for scope in scopes:
        if scope not in left_files or scope not in right_files:
            reports.append({"scope": scope, "difference_count": 1, "kind": "missing_scope"})
            continue
        reports.append(
            reconcile_scope(
                scope,
                load_json(left_files[scope]),
                load_json(right_files[scope]),
                args.absolute_tolerance,
                args.relative_tolerance,
            )
        )
    report = {"schema_version": 1, "scopes": reports, "difference_count": sum(item.get("difference_count", 0) for item in reports)}
    output = pathlib.Path(args.output).resolve()
    write_json(output, report)
    print(json.dumps(report, ensure_ascii=False, indent=2))
    return 1 if report["difference_count"] else 0


def add_range_args(parser: argparse.ArgumentParser) -> None:
    parser.add_argument("--start", type=parse_epoch, required=True, help="报告起始时间，Unix 秒，闭区间")
    parser.add_argument("--end", type=parse_epoch, required=True, help="报告结束时间，Unix 秒，闭区间")


def add_runtime_args(parser: argparse.ArgumentParser) -> None:
    parser.add_argument(
        "--threads",
        type=int,
        default=int(os.getenv("RANKING_DUCKDB_THREADS", "0")) or None,
        help="DuckDB 线程数，默认使用自动值，可传 1 复现单线程基线",
    )
    parser.add_argument(
        "--memory-limit",
        default=os.getenv("RANKING_DUCKDB_MEMORY_LIMIT"),
        help="DuckDB memory_limit，例如 1GB 或 4GB",
    )
    parser.add_argument(
        "--temp-directory",
        default=os.getenv("RANKING_DUCKDB_TEMP_DIRECTORY"),
        help="DuckDB 溢写目录",
    )


def add_query_args(parser: argparse.ArgumentParser, include_scope: bool = True) -> None:
    if include_scope:
        parser.add_argument("--scope", choices=(*SCOPES, "all"), default="all")
    add_range_args(parser)
    parser.add_argument("--username")
    parser.add_argument("--user-id", type=int)
    parser.add_argument("--limit", type=int, default=0, help="0 表示返回全部分组")
    parser.add_argument("--offset", type=int, default=0)
    parser.add_argument("--include-models", action="store_true")
    add_runtime_args(parser)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="new-api 分类排行 DuckDB 离线验证工具")
    sub = parser.add_subparsers(dest="command", required=True)

    item = sub.add_parser("snapshot", help="从 PostgreSQL 导出固定日志快照")
    item.add_argument("--dsn", default=os.getenv("RANKING_LOG_SQL_DSN"), required=not os.getenv("RANKING_LOG_SQL_DSN"))
    item.add_argument("--channels-dsn", default=os.getenv("RANKING_MAIN_SQL_DSN"))
    add_range_args(item)
    item.add_argument("--guard-days", type=int, default=1)
    item.add_argument("--output", required=True)
    item.add_argument("--force", action="store_true")
    item.set_defaults(func=snapshot)

    item = sub.add_parser("prepare", help="生成窄列明细和请求事实表")
    item.add_argument("--snapshot", required=True)
    item.add_argument("--force", action="store_true")
    item.set_defaults(func=prepare)

    item = sub.add_parser("query", help="执行完整排行查询")
    item.add_argument("--snapshot", required=True)
    add_query_args(item)
    item.add_argument("--output")
    item.set_defaults(func=query)

    item = sub.add_parser("benchmark", help="执行冷态和热态完整查询测试")
    item.add_argument("--snapshot", required=True)
    add_query_args(item)
    item.add_argument("--cold-runs", type=int, default=3)
    item.add_argument("--hot-runs", type=int, default=3)
    item.add_argument("--output")
    item.set_defaults(func=benchmark)

    item = sub.add_parser("reconcile", help="对账 PostgreSQL 与 DuckDB JSON 结果")
    item.add_argument("--postgres", required=True, help="PostgreSQL 基线结果文件或目录")
    item.add_argument("--duckdb", required=True, help="DuckDB 结果文件或目录")
    item.add_argument("--absolute-tolerance", type=float, default=1e-6)
    item.add_argument("--relative-tolerance", type=float, default=1e-9)
    item.add_argument("--output", required=True)
    item.set_defaults(func=reconcile)
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    if getattr(args, "start", 0) > getattr(args, "end", 0):
        raise SystemExit("--start 不能晚于 --end")
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
