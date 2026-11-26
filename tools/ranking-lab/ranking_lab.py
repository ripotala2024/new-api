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
import shutil
import statistics
import threading
import time
from dataclasses import asdict, dataclass
from datetime import date, datetime, timezone
from typing import Any, Iterable
from zoneinfo import ZoneInfo


SCOPES = ("user", "token", "group", "model", "channel")
VARIANTS = ("a", "b", "c0", "c1", "c2", "d1", "d2", "f")

# These request-level fields were added while validating the request-fact
# model.  They are useful diagnostics, but they are not part of the current
# Go RankingItem/ModelDetail business contract.  Keep them in the result JSON
# so that a test run can inspect the semantics, while keeping them out of the
# formal PostgreSQL/DuckDB business reconciliation.
DIAGNOSTIC_FIELDS = frozenset(
    {
        "error_attempt_count",
        "missing_id_error_count",
        "retry_failed_request_count",
        "retry_success_request_count",
        "single_failure_request_count",
    }
)


# Every ranking scope is ordered by the same primary metric and then by all
# of its business key columns.  The explicit NULLS LAST and ASC clauses make
# ties deterministic in both DuckDB and the PostgreSQL reference exporter,
# which is required for stable LIMIT/OFFSET pages.
SCOPE_TIE_BREAKERS: dict[str, tuple[str, ...]] = {
    "user": ("user_id", "username"),
    "token": ("token_id", "token_name", "username", "group_name"),
    "group": ("group_name",),
    "model": ("model_name",),
    "channel": ("channel_id", "channel_name"),
}

# ``ranking_raw.parquet`` is the audit source of truth.  Keep every persisted
# PostgreSQL ``logs`` column that is present in model.Log, including columns
# that are not needed by the five ranking aggregates.  ``channel_name`` is a
# read-only projection from channels and ``id_is_display_only`` is API-only,
# so neither is a logs-table column.  The ranking materialization below still
# deliberately projects a narrow set for the A/B/C/D/F performance candidates.
SOURCE_LOG_COLUMNS = (
    "log_id",
    "user_id",
    "created_at",
    "type",
    "content",
    "username",
    "token_name",
    "model_name",
    "quota",
    "prompt_tokens",
    "completion_tokens",
    "use_time",
    "is_stream",
    "channel_id",
    "token_id",
    "group_name",
    "ip",
    "request_id",
    "upstream_request_id",
    "other",
    "usage_backfill_status",
    "site",
    "source_id",
    "frt_ms",
    "stream_error",
)

# This is the intentionally narrow typed projection used by the ranking
# candidates.  It is a projection of SOURCE_LOG_COLUMNS, never a replacement
# for the full-fidelity raw snapshot.
RANKING_COLUMNS = (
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

# Backwards-compatible name used by a few offline callers.  The manifest now
# exposes both lists so a report cannot confuse the audit snapshot with the
# ranking projection.
RAW_COLUMNS = SOURCE_LOG_COLUMNS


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
    variant: str = "a"
    timezone: str = "UTC"
    permission_scope: str = "offline"
    authorization_version: str = "offline"
    statistics_rule_version: str = "ranking-v1"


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


def write_text(path: pathlib.Path, value: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(value, encoding="utf-8")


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
        # Keep the raw snapshot lossless for offline analysis/reconciliation.
        # ``channel_name`` is intentionally not selected here: it is a
        # read-only channels-table projection and is exported separately with
        # the same snapshot.  ``group`` is aliased to a stable Parquet name.
        select_columns = ", ".join(
            [
                "id AS log_id",
                "user_id",
                "created_at",
                "type",
                "content",
                "username",
                "token_name",
                "model_name",
                "quota",
                "prompt_tokens",
                "completion_tokens",
                "use_time",
                "is_stream",
                "channel_id",
                "token_id",
                '"group" AS group_name',
                "ip",
                "request_id",
                "upstream_request_id",
                "other",
                "usage_backfill_status",
                "site",
                "source_id",
                "frt_ms",
                "stream_error",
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
        "schema_version": 2,
        "created_at": datetime.now(timezone.utc).isoformat(),
        "source": "postgresql",
        "report_start": args.start,
        "report_end": args.end,
        "export_start": exported_start,
        "export_end": exported_end,
        "guard_days": args.guard_days,
        "log_columns": list(SOURCE_LOG_COLUMNS),
        "ranking_columns": list(RANKING_COLUMNS),
        "raw_fidelity": "full_logs_projection",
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
    timezone_name = getattr(args, "timezone", "UTC")
    try:
        ZoneInfo(timezone_name)
    except Exception as exc:
        raise SystemExit(f"无效的业务时区: {timezone_name}") from exc
    raw_path = snapshot_dir / "ranking_raw.parquet"
    if not raw_path.exists():
        raise SystemExit(f"缺少快照文件: {raw_path}")
    database_path = snapshot_dir / "ranking.duckdb"
    if database_path.exists() and args.force:
        database_path.unlink()
    conn = duckdb.connect(str(database_path))
    try:
        raw = sql_literal(str(raw_path))
        # Keep a native full-fidelity copy for ad-hoc analysis and
        # log-level reconciliation.  The ranking tables below intentionally
        # remain narrow so the performance candidates measure the ranking
        # operators rather than the cost of carrying large audit text columns.
        conn.execute(
            f"CREATE OR REPLACE TABLE ranking_log_details AS "
            f"SELECT * FROM read_parquet({raw})"
        )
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
                    -- Preserve NULL: PostgreSQL AVG ignores NULL samples and
                    -- the daily candidate needs a valid-sample denominator.
                    CAST(use_time AS DOUBLE) AS use_time,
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
                END AS request_identity,
                CAST(to_timestamp(created_at) AT TIME ZONE {sql_literal(timezone_name)} AS DATE) AS log_date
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
        # Phase 2 candidates.  All candidates are derived from the same
        # snapshot and keep request_identity plus event time so a report-end
        # success decision remains dynamic.
        conn.execute("CREATE OR REPLACE TABLE ranking_events_ordered AS SELECT * FROM ranking_events ORDER BY created_at, log_id")
        conn.execute("""
            CREATE OR REPLACE TABLE ranking_wide_events AS
            SELECT e.*, COALESCE(c.name, 'Channel #' || CAST(e.channel_id AS VARCHAR)) AS channel_name,
                f.has_success, f.first_error_at, f.first_success_at, f.last_event_at,
                f.error_attempts AS request_error_attempts, f.final_type
            FROM ranking_events_ordered e
            JOIN request_facts f USING (request_identity)
            LEFT JOIN channels c ON c.id = e.channel_id
        """)
        conn.execute("""
            CREATE OR REPLACE TABLE daily_additive AS
            SELECT log_date, user_id, username, token_id, token_name, group_name, model_name,
                channel_id, MAX(COALESCE(channel_name, 'Channel #' || CAST(channel_id AS VARCHAR))) AS channel_name,
                SUM(CASE WHEN type = 2 THEN quota ELSE 0 END)::BIGINT AS quota,
                SUM(CASE WHEN type = 2 THEN original_quota ELSE 0 END)::DOUBLE AS original_quota,
                SUM(prompt_tokens)::BIGINT AS prompt_tokens, SUM(completion_tokens)::BIGINT AS completion_tokens,
                SUM(COALESCE(cache_tokens, 0))::BIGINT AS cache_tokens,
                SUM(COALESCE(cache_creation_tokens, 0))::BIGINT AS cache_creation_tokens,
                SUM(use_time)::DOUBLE AS use_time_sum, COUNT(*)::BIGINT AS log_count,
                COUNT(CASE WHEN use_time IS NOT NULL THEN 1 END)::BIGINT AS use_time_count,
                SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END)::BIGINT AS error_attempt_count,
                SUM(CASE WHEN type = 5 AND request_key IS NULL THEN 1 ELSE 0 END)::BIGINT AS missing_id_error_count
            FROM ranking_wide_events GROUP BY ALL
        """)
        conn.execute("""
            CREATE OR REPLACE TABLE daily_request_states AS
            SELECT log_date, user_id, username, token_id, token_name, group_name, model_name,
                channel_id, channel_name, request_identity,
                MAX(request_key IS NULL) AS missing_id,
                MAX(CASE WHEN request_key IS NULL AND type = 5 THEN 1 ELSE 0 END)::BOOLEAN AS missing_id_error,
                MAX(CASE WHEN type = 5 THEN 1 ELSE 0 END)::BOOLEAN AS has_error,
                MAX(CASE WHEN type = 2 THEN 1 ELSE 0 END)::BOOLEAN AS has_success,
                SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END)::BIGINT AS error_attempts_day,
                SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END)::BIGINT AS request_error_attempts,
                MIN(first_success_at)::BIGINT AS first_success_at
            FROM ranking_wide_events GROUP BY ALL
        """)
        variants_dir = snapshot_dir / "variants"
        if variants_dir.exists() and args.force:
            shutil.rmtree(variants_dir)
        variants_dir.mkdir(parents=True, exist_ok=True)
        def copy_events(table: str, directory: pathlib.Path, partition: str | None = None) -> None:
            directory.mkdir(parents=True, exist_ok=True)
            if partition:
                conn.execute(f"COPY (SELECT * FROM {table} ORDER BY created_at, log_id) TO {sql_literal(str(directory))} (FORMAT PARQUET, COMPRESSION ZSTD, PARTITION_BY ({partition}))")
            else:
                conn.execute(f"COPY (SELECT * FROM {table} ORDER BY created_at, log_id) TO {sql_literal(str(directory / 'part-000.parquet'))} (FORMAT PARQUET, COMPRESSION ZSTD)")
        copy_events("ranking_events_ordered", variants_dir / "c0" / "events")
        copy_events("ranking_events_ordered", variants_dir / "c1" / "events", "log_date")
        conn.execute("CREATE OR REPLACE TEMP VIEW ranking_events_monthly AS SELECT *, strftime(log_date, '%Y-%m') AS log_month FROM ranking_events_ordered")
        copy_events("ranking_events_monthly", variants_dir / "c2" / "events", "log_month")
        variant_manifest = {
            "a": {"kind": "native", "relation": "ranking_events"},
            "b": {"kind": "native", "relation": "ranking_events_ordered"},
            "c0": {"kind": "parquet", "path": str(variants_dir / "c0" / "events" / "part-000.parquet")},
            "c1": {"kind": "parquet", "path": str(variants_dir / "c1" / "events")},
            "c2": {"kind": "parquet", "path": str(variants_dir / "c2" / "events")},
            "d1": {"kind": "native", "relation": "ranking_wide_events"},
            "d2": {"kind": "native", "relation": "ranking_wide_events"},
            "f": {"kind": "daily", "relation": "daily_additive", "request_relation": "daily_request_states"},
        }
        count = conn.execute("SELECT COUNT(*) FROM ranking_events").fetchone()[0]
        raw_count = conn.execute("SELECT COUNT(*) FROM ranking_log_details").fetchone()[0]
        facts = conn.execute("SELECT COUNT(*) FROM request_facts").fetchone()[0]
        for variant, entry in variant_manifest.items():
            relation = entry.get("relation")
            if relation:
                entry["row_count"] = conn.execute(f"SELECT COUNT(*) FROM {relation}").fetchone()[0]
            raw_variant_path = entry.get("path")
            if raw_variant_path:
                variant_path = pathlib.Path(raw_variant_path)
                files = [variant_path] if variant_path.is_file() else sorted(variant_path.glob("**/*.parquet"))
                entry["file_count"] = len(files)
                entry["bytes"] = sum(item.stat().st_size for item in files if item.exists())
                row_groups = 0
                for parquet_file in files:
                    try:
                        row_groups += conn.execute(
                            f"SELECT COUNT(DISTINCT row_group_id) FROM parquet_metadata({sql_literal(str(parquet_file))})"
                        ).fetchone()[0]
                    except Exception:
                        entry["row_group_count_status"] = "unavailable"
                entry["row_group_count"] = row_groups
    finally:
        conn.close()

    manifest_path = snapshot_dir / "manifest.json"
    manifest = load_json(manifest_path) if manifest_path.exists() else {}
    manifest.update(
        {
            "database": str(database_path),
            "ranking_events_count": count,
            "ranking_log_details_count": raw_count,
            "request_facts_count": facts,
            "prepared_at": datetime.now(timezone.utc).isoformat(),
            "business_timezone": timezone_name,
            "variants": variant_manifest,
            "prepared_version": hashlib.sha256(
                (
                    str(database_path)
                    + str(count)
                    + str(raw_count)
                    + str(facts)
                    + str(manifest.get("raw_sha256", ""))
                    + str(manifest.get("raw_fidelity", ""))
                ).encode()
            ).hexdigest()[:16],
        }
    )
    write_manifest(snapshot_dir / "manifest.json", manifest)
    print(json.dumps({"database": str(database_path), "events": count, "facts": facts}, indent=2))
    return 0


def scope_columns(scope: str) -> list[str]:
    try:
        return list(SCOPE_TIE_BREAKERS[scope])
    except KeyError as exc:
        raise ValueError(f"不支持的排行维度: {scope}") from exc


def result_key(scope: str, row: dict[str, Any]) -> tuple[Any, ...]:
    return tuple(row.get(key) for key in scope_columns(scope))


def stable_order_clause(scope: str, qualifier: str | None = None) -> str:
    """Return the shared, deterministic ordering contract for a scope.

    ``qualifier`` is used by the model-detail query where the ranking source
    is explicitly aliased.  Ranking rows themselves select the key columns as
    aliases, so the unqualified form is used there and in the daily rollup.
    """

    if scope not in SCOPE_TIE_BREAKERS:
        raise ValueError(f"不支持的排行维度: {scope}")
    prefix = f"{qualifier}." if qualifier else ""
    tie_breakers = ", ".join(
        f"{prefix}{field} ASC NULLS LAST" for field in SCOPE_TIE_BREAKERS[scope]
    )
    return f"quota DESC, {tie_breakers}"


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


def aggregate_sql(scope: str, limit: int, relation: str = "window_events") -> str:
    groups = ", ".join(scope_columns(scope))
    order = stable_order_clause(scope)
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
            SUM(CASE WHEN type = 5 AND request_key IS NOT NULL AND success_by_end THEN 1 ELSE 0 END)::BIGINT AS retry_success_count,
            SUM(CASE WHEN type = 5 AND request_key IS NOT NULL AND NOT success_by_end THEN 1 ELSE 0 END)::BIGINT AS retry_failed_count,
            SUM(CASE WHEN type = 5 AND request_key IS NULL THEN 1 ELSE 0 END)::BIGINT AS direct_error_count,
            SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END)::BIGINT AS error_attempt_count,
            SUM(CASE WHEN type = 5 AND request_key IS NULL THEN 1 ELSE 0 END)::BIGINT AS missing_id_error_count,
            COALESCE(AVG(use_time), 0)::DOUBLE AS avg_use_time
        FROM {relation}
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


def _variant_relation(snapshot_dir: pathlib.Path, variant: str) -> str:
    if variant == "a":
        return "ranking_events"
    if variant == "b":
        return "ranking_events_ordered"
    if variant in ("d1", "d2"):
        return "ranking_wide_events"
    manifest = load_json(snapshot_dir / "manifest.json") if (snapshot_dir / "manifest.json").exists() else {}
    entry = manifest.get("variants", {}).get(variant, {})
    if variant == "c0":
        path = entry.get("path", str(snapshot_dir / "variants/c0/events/part-000.parquet"))
        return f"read_parquet({sql_literal(path)})"
    if variant == "c1":
        path = entry.get("path", str(snapshot_dir / "variants/c1/events"))
        return f"read_parquet({sql_literal(str(path) + '/**/*.parquet')}, hive_partitioning=true)"
    if variant == "c2":
        path = entry.get("path", str(snapshot_dir / "variants/c2/events"))
        return f"read_parquet({sql_literal(str(path) + '/**/*.parquet')}, hive_partitioning=true)"
    if variant == "f":
        return "ranking_events"
    raise ValueError(f"不支持的实验变体: {variant}")

def _variant_partition_filter(params: QueryParams) -> tuple[str, list[Any]]:
    if params.variant not in ("c1", "c2"):
        return "", []
    zone = ZoneInfo(params.timezone)
    start = datetime.fromtimestamp(params.start, zone).date()
    end = datetime.fromtimestamp(params.end, zone).date()
    if params.variant == "c1":
        return "e.log_date >= ? AND e.log_date <= ?", [start, end]
    return "e.log_month >= ? AND e.log_month <= ?", [start.strftime("%Y-%m"), end.strftime("%Y-%m")]

def prepare_window_events(conn: Any, params: QueryParams, snapshot_dir: pathlib.Path | None = None) -> float:
    snapshot_dir = snapshot_dir or pathlib.Path(".")
    relation = _variant_relation(snapshot_dir, params.variant)
    filter_sql, filter_values = build_filters(params)
    partition_sql, partition_values = _variant_partition_filter(params)
    if partition_sql:
        filter_sql += " AND " + partition_sql
        filter_values.extend(partition_values)
    started = time.perf_counter()
    conn.execute("DROP TABLE IF EXISTS window_events")
    if params.variant in ("d1", "d2"):
        conn.execute(
            f"""
            CREATE TEMP TABLE window_events AS
            SELECT e.user_id, e.username, e.token_id, e.token_name, e.group_name, e.model_name,
                e.channel_id, e.channel_name, e.type, e.request_key, e.request_identity,
                e.quota, e.original_quota, e.prompt_tokens, e.completion_tokens, e.cache_tokens,
                e.cache_creation_tokens, e.use_time,
                COALESCE(e.first_success_at BETWEEN ? AND ?, FALSE) AS success_by_end,
                SUM(CASE WHEN e.type = 5 THEN 1 ELSE 0 END) OVER (PARTITION BY e.request_identity)::BIGINT AS error_attempts
            FROM {relation} e
            WHERE e.type IN (2, 5) AND {filter_sql}
            """,
            [params.start, params.end, *filter_values],
        )
    else:
        conn.execute(
            f"""
            CREATE TEMP TABLE window_events AS
            SELECT e.user_id, e.username, e.token_id, e.token_name, e.group_name, e.model_name,
                e.channel_id, COALESCE(c.name, 'Channel #' || CAST(e.channel_id AS VARCHAR)) AS channel_name,
                e.type, e.request_key, e.request_identity, e.quota, e.original_quota,
                e.prompt_tokens, e.completion_tokens, e.cache_tokens, e.cache_creation_tokens, e.use_time,
                COALESCE(f.first_success_at BETWEEN ? AND ?, FALSE) AS success_by_end,
                SUM(CASE WHEN e.type = 5 THEN 1 ELSE 0 END) OVER (PARTITION BY e.request_identity)::BIGINT AS error_attempts
            FROM {relation} e
            JOIN request_facts f USING (request_identity)
            LEFT JOIN channels c ON c.id = e.channel_id
            WHERE e.type IN (2, 5) AND {filter_sql}
            """,
            [params.start, params.end, *filter_values],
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


def direct_wide_relation(params: QueryParams) -> tuple[str, list[Any]]:
    """Build the D2 relation and its bound values without creating a TEMP table."""
    clauses = ["e.created_at >= ?", "e.created_at <= ?"]
    values: list[Any] = [params.start, params.end]
    if params.username:
        clauses.append("e.username = ?")
        values.append(params.username)
    if params.user_id is not None:
        clauses.append("e.user_id = ?")
        values.append(params.user_id)
    relation = f"""(
        SELECT e.user_id, e.username, e.token_id, e.token_name, e.group_name, e.model_name,
            e.channel_id, e.channel_name, e.type, e.request_key, e.request_identity,
            e.quota, e.original_quota, e.prompt_tokens, e.completion_tokens, e.cache_tokens,
            e.cache_creation_tokens, e.use_time,
            COALESCE(e.first_success_at BETWEEN {params.start} AND {params.end}, FALSE) AS success_by_end,
            SUM(CASE WHEN e.type = 5 THEN 1 ELSE 0 END) OVER (PARTITION BY e.request_identity)::BIGINT AS error_attempts
        FROM ranking_wide_events e WHERE {' AND '.join(clauses)}
    )"""
    return relation, values


def query_scope(
    conn: Any, params: QueryParams, prepare: bool = True, snapshot_dir: pathlib.Path | None = None
) -> tuple[list[dict[str, Any]], dict[str, Any]]:
    snapshot_dir = snapshot_dir or pathlib.Path(".")
    if params.variant == "d2" and not params.include_models:
        relation, values = direct_wide_relation(params)
        started = time.perf_counter()
        cursor = conn.execute(aggregate_sql(params.scope, params.limit, relation), values + ([params.limit, params.offset] if params.limit > 0 else []))
        rows = [row_to_dict(cursor.description, row) for row in cursor.fetchall()]
        decorate_rows(rows)
        return rows, {"window_prepare_ms": 0.0, "aggregate_ms": (time.perf_counter() - started) * 1000, "compute_mode": "direct", "path": "wide-direct"}
    prep_ms = prepare_window_events(conn, params, snapshot_dir) if prepare else 0.0
    values = [params.limit, params.offset] if params.limit > 0 else []
    started = time.perf_counter()
    cursor = conn.execute(aggregate_sql(params.scope, params.limit), values)
    rows = [row_to_dict(cursor.description, row) for row in cursor.fetchall()]
    aggregate_ms = (time.perf_counter() - started) * 1000
    decorate_rows(rows)
    return rows, {"window_prepare_ms": prep_ms, "aggregate_ms": aggregate_ms, "compute_mode": "window-temp", "path": "window"}


def _complete_natural_days(params: QueryParams) -> tuple[date, date] | None:
    zone = ZoneInfo(params.timezone)
    start = datetime.fromtimestamp(params.start, zone)
    end = datetime.fromtimestamp(params.end, zone)
    if start.time() != datetime.min.time() or end.time().replace(microsecond=0) != datetime.max.time().replace(microsecond=0):
        return None
    return start.date(), end.date()


def query_daily(conn: Any, params: QueryParams) -> tuple[list[dict[str, Any]], dict[str, Any]]:
    days = _complete_natural_days(params)
    if days is None:
        return [], {"path": "fallback", "fallback_reason": "partial-natural-day"}
    if params.include_models:
        return [], {"path": "fallback", "fallback_reason": "model-details-require-event-grain"}
    groups = scope_columns(params.scope)
    group_sql = ", ".join(groups)
    filters = ["log_date >= ?", "log_date <= ?"]
    filter_values: list[Any] = [days[0], days[1]]
    if params.username:
        filters.append("username = ?")
        filter_values.append(params.username)
    if params.user_id is not None:
        filters.append("user_id = ?")
        filter_values.append(params.user_id)
    where = " AND ".join(filters)
    coalesced = ", ".join(f"COALESCE(a.{field}, r.{field}) AS {field}" for field in groups)
    order = stable_order_clause(params.scope)
    limit_sql = "" if params.limit <= 0 else " LIMIT ? OFFSET ?"
    started = time.perf_counter()
    query = f"""
        WITH additive AS (
            SELECT {group_sql}, SUM(quota)::BIGINT AS quota, SUM(original_quota)::DOUBLE AS original_quota,
                SUM(prompt_tokens)::BIGINT AS prompt_tokens, SUM(completion_tokens)::BIGINT AS completion_tokens,
                SUM(cache_tokens)::BIGINT AS cache_tokens, SUM(cache_creation_tokens)::BIGINT AS cache_creation_tokens,
                SUM(use_time_sum)::DOUBLE AS use_time_sum, SUM(use_time_count)::BIGINT AS use_time_count
            FROM daily_additive WHERE {where} GROUP BY {group_sql}
        ), request_rows AS (
            SELECT {group_sql}, request_identity, MAX(has_error)::BOOLEAN AS has_error,
                MAX(CASE WHEN first_success_at IS NOT NULL AND first_success_at BETWEEN ? AND ? THEN 1 ELSE 0 END)::BOOLEAN AS success_by_end,
                SUM(error_attempts_day)::BIGINT AS request_error_attempts,
                SUM(error_attempts_day)::BIGINT AS error_attempt_count,
                MAX(CASE WHEN missing_id_error THEN 1 ELSE 0 END)::BIGINT AS missing_id_error_count
            FROM daily_request_states WHERE {where}
            GROUP BY {group_sql}, request_identity
        ), requests AS (
            SELECT {group_sql}, COUNT(*)::BIGINT AS request_count,
                COUNT(CASE WHEN has_error AND NOT success_by_end THEN 1 END)::BIGINT AS error_count,
                COUNT(CASE WHEN has_error AND success_by_end THEN 1 END)::BIGINT AS retry_success_request_count,
                COUNT(CASE WHEN has_error AND NOT success_by_end THEN 1 END)::BIGINT AS retry_failed_request_count,
                COUNT(CASE WHEN has_error AND NOT success_by_end AND request_error_attempts = 1 THEN 1 END)::BIGINT AS single_failure_request_count,
                SUM(CASE WHEN has_error AND success_by_end THEN error_attempt_count - missing_id_error_count ELSE 0 END)::BIGINT AS retry_success_count,
                SUM(CASE WHEN has_error AND NOT success_by_end THEN error_attempt_count - missing_id_error_count ELSE 0 END)::BIGINT AS retry_failed_count,
                SUM(missing_id_error_count)::BIGINT AS direct_error_count,
                SUM(error_attempt_count)::BIGINT AS error_attempt_count,
                SUM(missing_id_error_count)::BIGINT AS missing_id_error_count
            FROM request_rows GROUP BY {group_sql}
        )
        SELECT {coalesced}, COALESCE(a.quota, 0)::BIGINT AS quota,
            COALESCE(a.original_quota, 0)::DOUBLE AS original_quota,
            COALESCE(a.prompt_tokens, 0)::BIGINT AS prompt_tokens,
            COALESCE(a.completion_tokens, 0)::BIGINT AS completion_tokens,
            COALESCE(a.cache_tokens, 0)::BIGINT AS cache_tokens,
            COALESCE(a.cache_creation_tokens, 0)::BIGINT AS cache_creation_tokens,
            COALESCE(r.request_count, 0)::BIGINT AS request_count,
            COALESCE(r.error_count, 0)::BIGINT AS error_count,
            COALESCE(r.retry_success_request_count, 0)::BIGINT AS retry_success_request_count,
            COALESCE(r.retry_failed_request_count, 0)::BIGINT AS retry_failed_request_count,
            COALESCE(r.single_failure_request_count, 0)::BIGINT AS single_failure_request_count,
            COALESCE(r.retry_success_count, 0)::BIGINT AS retry_success_count,
            COALESCE(r.retry_failed_count, 0)::BIGINT AS retry_failed_count,
            COALESCE(r.direct_error_count, 0)::BIGINT AS direct_error_count,
            COALESCE(r.error_attempt_count, 0)::BIGINT AS error_attempt_count,
            COALESCE(r.missing_id_error_count, 0)::BIGINT AS missing_id_error_count,
            CASE WHEN COALESCE(a.use_time_count, 0) > 0 THEN a.use_time_sum / a.use_time_count ELSE 0 END::DOUBLE AS avg_use_time
        FROM additive a FULL OUTER JOIN requests r USING ({group_sql})
        ORDER BY {order}{limit_sql}
    """
    values = filter_values + [params.start, params.end] + filter_values
    if params.limit > 0:
        values.extend([params.limit, params.offset])
    cursor = conn.execute(query, values)
    rows = [row_to_dict(cursor.description, row) for row in cursor.fetchall()]
    decorate_rows(rows)
    return rows, {"path": "daily", "daily_ms": (time.perf_counter() - started) * 1000, "fallback_reason": None}


def execute_scope_batch(conn: Any, params_list: list[QueryParams], snapshot_dir: pathlib.Path | None = None) -> tuple[list[dict[str, Any]], float]:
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
    snapshot_dir = snapshot_dir or pathlib.Path(".")
    shared_prepare_ms = 0.0 if params_list[0].variant in ("f", "d2") and not params_list[0].include_models else prepare_window_events(conn, params_list[0], snapshot_dir)
    results: list[dict[str, Any]] = []
    for params in params_list:
        scope_started = time.perf_counter()
        if params.variant == "f":
            rows, daily_timings = query_daily(conn, params)
            if daily_timings.get("path") == "daily":
                model_details = []
                timings = {"window_prepare_ms": 0.0, "aggregate_ms": daily_timings.get("daily_ms", 0.0), **daily_timings}
            else:
                fallback = QueryParams(**{**asdict(params), "variant": "a"})
                shared_prepare_ms = prepare_window_events(conn, fallback, snapshot_dir)
                rows, timings = query_scope(conn, fallback, prepare=False, snapshot_dir=snapshot_dir)
                model_details = query_model_details(conn, fallback, rows)
                timings.update(daily_timings); timings["window_prepare_ms"] = shared_prepare_ms
        else:
            if params.variant == "d2" and params.include_models:
                prep = prepare_window_events(conn, params, snapshot_dir)
                rows, timings = query_scope(conn, params, prepare=False, snapshot_dir=snapshot_dir)
                timings["window_prepare_ms"] = prep
            else:
                rows, timings = query_scope(conn, params, prepare=False, snapshot_dir=snapshot_dir)
            model_details = query_model_details(conn, params, rows)
        timings["window_prepare_ms"] = timings.get("window_prepare_ms", shared_prepare_ms)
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
        return execute_scope_batch(conn, params_list, database.parent)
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
            SUM(CASE WHEN e.type = 5 AND e.request_key IS NOT NULL AND e.success_by_end THEN 1 ELSE 0 END)::BIGINT AS retry_success_count,
            SUM(CASE WHEN e.type = 5 AND e.request_key IS NOT NULL AND NOT e.success_by_end THEN 1 ELSE 0 END)::BIGINT AS retry_failed_count,
            SUM(CASE WHEN e.type = 5 AND e.request_key IS NULL THEN 1 ELSE 0 END)::BIGINT AS direct_error_count,
            COALESCE(AVG(e.use_time), 0)::DOUBLE AS avg_use_time
        FROM window_events e
        JOIN selected_tokens s
          ON e.token_id IS NOT DISTINCT FROM s.token_id
         AND e.token_name IS NOT DISTINCT FROM s.token_name
         AND e.username IS NOT DISTINCT FROM s.username
         AND e.group_name IS NOT DISTINCT FROM s.group_name
        GROUP BY e.token_id, e.token_name, e.username, e.group_name, e.model_name
        ORDER BY quota DESC, e.token_id ASC NULLS LAST, e.token_name ASC NULLS LAST,
            e.username ASC NULLS LAST, e.group_name ASC NULLS LAST,
            e.model_name ASC NULLS LAST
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
            variant=getattr(args, "variant", "a"),
            timezone=getattr(args, "timezone", "UTC"),
            permission_scope=getattr(args, "permission_scope", "offline"),
            authorization_version=getattr(args, "authorization_version", "offline"),
            statistics_rule_version=getattr(args, "statistics_rule_version", "ranking-v1"),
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
    if getattr(args, "variants", None):
        variants = [item.strip() for item in args.variants.split(",") if item.strip()]
        output = pathlib.Path(args.output).resolve() if args.output else snapshot_dir / "benchmark"
        output.mkdir(parents=True, exist_ok=True)
        reports = {variant: benchmark_variant(snapshot_dir, args, variant) for variant in variants}
        write_json(output / "benchmark.json", {"schema_version": 2, "snapshot": str(snapshot_dir), "variants": reports})
        print(json.dumps({"schema_version": 2, "variants": reports}, ensure_ascii=False, indent=2, default=str))
        return 0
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
            variant=getattr(args, "variant", "a"),
            timezone=getattr(args, "timezone", "UTC"),
            permission_scope=getattr(args, "permission_scope", "offline"),
            authorization_version=getattr(args, "authorization_version", "offline"),
            statistics_rule_version=getattr(args, "statistics_rule_version", "ranking-v1"),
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
            results, batch_ms = execute_scope_batch(conn, params_list, database.parent)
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


def _stable_value(value: Any) -> tuple[int, int, Any]:
    """Make nullable identifiers comparable across PG and DuckDB JSON.

    Numeric PostgreSQL/DuckDB identifiers must retain numeric ordering (10
    after 2), while text identifiers use lexical ordering.  The type marker
    keeps mixed or legacy exports comparable without relying on Python's
    cross-type comparison rules.
    """

    if value is None:
        return (1, 0, "")
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return (0, 0, float(value))
    return (0, 1, str(value))


def stable_result_sort_key(scope: str, row: dict[str, Any]) -> tuple[Any, ...]:
    """Sort one result page using the SQL ranking order contract."""

    quota = row.get("quota")
    if isinstance(quota, int) and not isinstance(quota, bool):
        numeric_quota: int | float = quota
    else:
        try:
            numeric_quota = float(quota or 0)
        except (TypeError, ValueError):
            numeric_quota = 0.0
    return (-numeric_quota, *(_stable_value(row.get(field)) for field in SCOPE_TIE_BREAKERS[scope]))


def _canonical_row_sort_key(row: dict[str, Any]) -> str:
    return json.dumps(row, ensure_ascii=False, sort_keys=True, default=str, separators=(",", ":"))


def compare_rows(
    left_rows: list[dict[str, Any]],
    right_rows: list[dict[str, Any]],
    key_fields: tuple[str, ...],
    absolute: float,
    relative: float,
    fields: Iterable[str] | None = None,
) -> list[dict[str, Any]]:
    def grouped(rows: list[dict[str, Any]]) -> dict[tuple[Any, ...], list[dict[str, Any]]]:
        result: dict[tuple[Any, ...], list[dict[str, Any]]] = {}
        for row in rows:
            result.setdefault(tuple(row.get(field) for field in key_fields), []).append(row)
        return result

    left_by_key = grouped(left_rows)
    right_by_key = grouped(right_rows)
    keys = sorted(set(left_by_key) | set(right_by_key), key=str)
    differences: list[dict[str, Any]] = []
    if fields is None:
        compare_fields = sorted(
            {field for rows in left_by_key.values() for row in rows for field in row}
            | {field for rows in right_by_key.values() for row in rows for field in row}
        )
    else:
        compare_fields = sorted(set(fields))
    for key in keys:
        # Ordering should never decide which duplicate row is compared to
        # which.  Canonicalizing duplicate groups also makes the output
        # reproducible when a source exporter omitted a tie-breaker.
        lrows = sorted(left_by_key.get(key, []), key=_canonical_row_sort_key)
        rrows = sorted(right_by_key.get(key, []), key=_canonical_row_sort_key)
        if len(lrows) > 1:
            differences.append({"key": key, "kind": "duplicate_key", "side": "left", "count": len(lrows)})
        if len(rrows) > 1:
            differences.append({"key": key, "kind": "duplicate_key", "side": "right", "count": len(rrows)})
        if not lrows or not rrows:
            differences.append({"key": key, "kind": "missing_row", "left": lrows or None, "right": rrows or None})
            continue
        for index, (lrow, rrow) in enumerate(zip(lrows, rrows)):
            for field in compare_fields:
                if field in key_fields:
                    continue
                if not scalar_equal(lrow.get(field), rrow.get(field), absolute, relative):
                    differences.append({"key": key, "row_index": index, "field": field, "left": lrow.get(field), "right": rrow.get(field)})
        if len(lrows) != len(rrows):
            differences.append({"key": key, "kind": "duplicate_count", "left": len(lrows), "right": len(rrows)})
    return differences


def reconcile_scope(scope: str, left: dict[str, Any], right: dict[str, Any], absolute: float, relative: float) -> dict[str, Any]:
    key_fields = tuple(scope_columns(scope))
    business_fields = sorted(
        (
            {field for row in left.get("rows", []) for field in row}
            | {field for row in right.get("rows", []) for field in row}
        )
        - DIAGNOSTIC_FIELDS
    )
    differences = compare_rows(
        left.get("rows", []),
        right.get("rows", []),
        key_fields,
        absolute,
        relative,
        fields=business_fields,
    )
    # The five request-level fields are deliberately retained in each result
    # JSON, but reported in a separate section.  A mismatch here is evidence
    # for debugging the request-fact implementation and must not turn a
    # formally equal Go RankingItem reconciliation into a business failure.
    diagnostic_differences = [
        item
        for item in compare_rows(
            left.get("rows", []),
            right.get("rows", []),
            key_fields,
            absolute,
            relative,
            fields=DIAGNOSTIC_FIELDS,
        )
        if "field" in item
    ]
    detail_differences: list[dict[str, Any]] = []
    if scope == "token":
        detail_differences = compare_rows(
            left.get("model_details", []),
            right.get("model_details", []),
            ("token_id", "token_name", "username", "group_name", "model_name"),
            absolute,
            relative,
        )
    left_rows = left.get("rows", [])
    right_rows = right.get("rows", [])
    left_order = [result_key(scope, row) for row in left_rows]
    right_order = [result_key(scope, row) for row in right_rows]
    expected_left_order = [
        result_key(scope, row) for row in sorted(left_rows, key=lambda row: stable_result_sort_key(scope, row))
    ]
    expected_right_order = [
        result_key(scope, row) for row in sorted(right_rows, key=lambda row: stable_result_sort_key(scope, row))
    ]
    # Compare canonical stable order, so a legacy reference file that was
    # emitted without the tie-breaker cannot turn an otherwise equal page into
    # a business mismatch. Keep source-order evidence separately so the report
    # still tells the operator that the old exporter needs regeneration.
    ordering_differences: list[dict[str, Any]] = []
    source_ordering_differences: list[dict[str, Any]] = []
    canonical_left_order = expected_left_order
    canonical_right_order = expected_right_order
    if canonical_left_order != canonical_right_order:
        ordering_differences.append(
            {"kind": "ordering", "left": canonical_left_order, "right": canonical_right_order}
        )
    if left_order != right_order:
        source_ordering_differences.append(
            {"kind": "source_ordering", "left": left_order, "right": right_order}
        )
    if left_order != expected_left_order or right_order != expected_right_order:
        source_ordering_differences.append(
            {
                "kind": "unstable_order",
                "left_is_stable": left_order == expected_left_order,
                "right_is_stable": right_order == expected_right_order,
                "expected_left": expected_left_order,
                "expected_right": expected_right_order,
            }
        )
    return {
        "scope": scope,
        "left_rows": len(left_rows),
        "right_rows": len(right_rows),
        "difference_count": len(differences) + len(detail_differences),
        "business_difference_count": len(differences) + len(detail_differences),
        "diagnostic_difference_count": len(diagnostic_differences),
        "ordering_difference_count": len(ordering_differences),
        "source_ordering_difference_count": len(source_ordering_differences),
        "differences": differences,
        "diagnostic_differences": diagnostic_differences,
        "ordering_differences": ordering_differences,
        "source_ordering_differences": source_ordering_differences,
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
            reports.append(
                {
                    "scope": scope,
                    "difference_count": 1,
                    "business_difference_count": 1,
                    "diagnostic_difference_count": 0,
                    "ordering_difference_count": 0,
                    "source_ordering_difference_count": 0,
                    "kind": "missing_scope",
                }
            )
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
    report = {
        "schema_version": 3,
        "field_contract": {
            "diagnostic_fields": sorted(DIAGNOSTIC_FIELDS),
            "diagnostic_fields_are_business_output": False,
            "ordering_is_reported_separately": True,
        },
        "scopes": reports,
        "difference_count": sum(item.get("business_difference_count", item.get("difference_count", 0)) for item in reports),
        "business_difference_count": sum(item.get("business_difference_count", item.get("difference_count", 0)) for item in reports),
        "diagnostic_difference_count": sum(item.get("diagnostic_difference_count", 0) for item in reports),
        "ordering_difference_count": sum(item.get("ordering_difference_count", 0) for item in reports),
        "source_ordering_difference_count": sum(item.get("source_ordering_difference_count", 0) for item in reports),
        "tolerances": {"absolute": args.absolute_tolerance, "relative": args.relative_tolerance},
    }
    output = pathlib.Path(args.output).resolve()
    write_json(output, report)
    print(json.dumps(report, ensure_ascii=False, indent=2))
    return 1 if report["difference_count"] else 0



def _percentile(values: list[float], percentile: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    index = (len(ordered) - 1) * percentile
    lower = math.floor(index)
    upper = math.ceil(index)
    if lower == upper:
        return ordered[lower]
    return ordered[lower] + (ordered[upper] - ordered[lower]) * (index - lower)


def sample_summary(values: list[float]) -> dict[str, Any]:
    return {
        "samples": values,
        "count": len(values),
        "min_ms": min(values) if values else 0.0,
        "median_ms": statistics.median(values) if values else 0.0,
        "p95_ms": _percentile(values, 0.95),
        "max_ms": max(values) if values else 0.0,
        "average_ms": statistics.mean(values) if values else 0.0,
    }


def params_from_args(args: argparse.Namespace, scope: str, variant: str | None = None) -> QueryParams:
    return QueryParams(
        scope=scope,
        start=args.start,
        end=args.end,
        username=args.username,
        user_id=args.user_id,
        limit=args.limit,
        offset=args.offset,
        include_models=args.include_models,
        variant=variant or getattr(args, "variant", "a"),
        timezone=getattr(args, "timezone", "UTC"),
        permission_scope=getattr(args, "permission_scope", "offline"),
        authorization_version=getattr(args, "authorization_version", "offline"),
        statistics_rule_version=getattr(args, "statistics_rule_version", "ranking-v1"),
    )


def variant_storage_metrics(snapshot_dir: pathlib.Path, variant: str) -> dict[str, Any]:
    manifest = load_json(snapshot_dir / "manifest.json") if (snapshot_dir / "manifest.json").exists() else {}
    entry = manifest.get("variants", {}).get(variant, {})
    paths: list[pathlib.Path] = []
    relation = entry.get("relation")
    if variant in ("d1", "d2"):
        relation = "ranking_wide_events"
    elif variant == "a":
        relation = "ranking_events"
    elif variant == "b":
        relation = "ranking_events_ordered"
    elif variant == "f":
        relation = "daily_additive"
    if variant in ("a", "b", "d1", "d2", "f"):
        database = snapshot_dir / "ranking.duckdb"
        paths = [database] if database.exists() else []
    else:
        raw_path = entry.get("path")
        path = pathlib.Path(raw_path) if raw_path else pathlib.Path("__missing_variant__")
        if path.is_file():
            paths = [path]
        elif path.is_dir():
            paths = sorted(path.glob("**/*.parquet"))
    total = sum(path.stat().st_size for path in paths if path.exists())
    result: dict[str, Any] = {
        "file_count": len(paths),
        "bytes": total,
        "paths": [str(path) for path in paths],
        "status": "available" if paths else "unavailable",
        "bytes_scope": "candidate-files" if variant.startswith("c") else "whole-ranking.duckdb",
        "relation": relation,
        "relation_row_count": None,
        "relation_column_count": None,
        "storage_info_row_count": None,
        "note": "DuckDB does not expose reliable per-table byte attribution here; native candidates report whole database size.",
    }
    database = snapshot_dir / "ranking.duckdb"
    if relation and database.exists():
        conn = None
        try:
            conn = open_readonly_database(database)
            result["relation_row_count"] = conn.execute(f"SELECT COUNT(*) FROM {relation}").fetchone()[0]
            result["relation_column_count"] = len(conn.execute(f"DESCRIBE {relation}").fetchall())
            result["storage_info_row_count"] = len(conn.execute(f"PRAGMA storage_info({sql_literal(relation)})").fetchall())
        except Exception as exc:
            result["inspection_error"] = str(exc)
        finally:
            if conn is not None:
                conn.close()
    return result


def benchmark_variant(snapshot_dir: pathlib.Path, args: argparse.Namespace, variant: str) -> dict[str, Any]:
    database = snapshot_dir / "ranking.duckdb"
    scopes = SCOPES if args.scope == "all" else (args.scope,)
    params_list = [params_from_args(args, scope, variant) for scope in scopes]
    report: dict[str, Any] = {
        "schema_version": 2,
        "variant": variant,
        "snapshot": str(snapshot_dir),
        "snapshot_manifest_sha256": file_sha256(snapshot_dir / "manifest.json") if (snapshot_dir / "manifest.json").exists() else None,
        "parameters": [asdict(item) for item in params_list],
        "runtime": {"threads": args.threads, "memory_limit": args.memory_limit, "temp_directory": args.temp_directory, "python": os.sys.version},
        "cold_semantics": "connection-cold; operating-system page cache was not flushed",
        "notes": ["Cold runs recreate the DuckDB connection only. Treat them separately from an OS page-cache-cold benchmark.", "Run the same matrix on the test machine when controlled page-cache eviction is available."],
        "storage": variant_storage_metrics(snapshot_dir, variant),
        "scopes": {},
        "batch": {"cold_ms": [], "hot_ms": []},
    }
    scope_samples = {scope: {"cold": [], "hot": [], "prepare": []} for scope in scopes}
    for _ in range(args.cold_runs):
        results, batch_ms = run_scope_batch(database, params_list, args.threads, args.memory_limit, args.temp_directory)
        report["batch"]["cold_ms"].append(batch_ms)
        for result in results:
            scope = result["scope"]
            scope_samples[scope]["cold"].append(result["timings"]["scope_total_ms"])
            scope_samples[scope]["prepare"].append(result["timings"].get("shared_window_prepare_ms", result["timings"].get("window_prepare_ms", 0)))
    conn = open_readonly_database(database, args.threads, args.memory_limit, args.temp_directory)
    try:
        for _ in range(args.hot_runs):
            results, batch_ms = execute_scope_batch(conn, params_list, database.parent)
            report["batch"]["hot_ms"].append(batch_ms)
            for result in results:
                scope = result["scope"]
                scope_samples[scope]["hot"].append(result["timings"]["scope_total_ms"])
                scope_samples[scope]["prepare"].append(result["timings"].get("shared_window_prepare_ms", result["timings"].get("window_prepare_ms", 0)))
    finally:
        conn.close()
    for scope, values in scope_samples.items():
        report["scopes"][scope] = {key: sample_summary(value) for key, value in values.items()}
    report["batch"]["cold_summary"] = sample_summary(report["batch"]["cold_ms"])
    report["batch"]["hot_summary"] = sample_summary(report["batch"]["hot_ms"])
    return report


def profile(args: argparse.Namespace) -> int:
    snapshot_dir = pathlib.Path(args.snapshot).resolve()
    database = snapshot_dir / "ranking.duckdb"
    output = pathlib.Path(args.output).resolve() if args.output else snapshot_dir / "profile" / args.variant
    output.mkdir(parents=True, exist_ok=True)
    params = params_from_args(args, args.scope if args.scope != "all" else "user")
    conn = open_readonly_database(database, args.threads, args.memory_limit, args.temp_directory)
    profile_path = output / "duckdb-profile.json"
    plan = ""
    profile_error = None
    result: dict[str, Any]
    try:
        try:
            conn.execute("PRAGMA enable_profiling='json'")
            conn.execute(f"PRAGMA profiling_output={sql_literal(str(profile_path))}")
        except Exception as exc:
            profile_error = str(exc)
        if params.variant == "d2" and not params.include_models:
            relation, relation_values = direct_wide_relation(params)
            aggregate_query = aggregate_sql(params.scope, params.limit, relation)
            query_values = relation_values + ([params.limit, params.offset] if params.limit > 0 else [])
            profile_path_name = "wide-direct"
        else:
            prepare_window_events(conn, params, snapshot_dir)
            aggregate_query = aggregate_sql(params.scope, params.limit)
            query_values = [params.limit, params.offset] if params.limit > 0 else []
            profile_path_name = "window-temp"
        explain = conn.execute("EXPLAIN ANALYZE " + aggregate_query, query_values).fetchall()
        plan = "\n".join(" | ".join(str(value) for value in row) for row in explain)
        cursor = conn.execute(aggregate_query, query_values)
        rows = [row_to_dict(cursor.description, row) for row in cursor.fetchall()]
        decorate_rows(rows)
        result = {"scope": params.scope, "rows": rows, "compute_path": profile_path_name}
    except Exception as exc:
        result = {"error": str(exc)}
    finally:
        try:
            conn.execute("PRAGMA disable_profiling")
        except Exception:
            pass
        conn.close()
    profile_payload: Any = {"status": "not-produced", "error": profile_error}
    if profile_path.exists():
        try:
            profile_payload = load_json(profile_path)
        except Exception as exc:
            profile_payload = {"status": "invalid-json", "error": str(exc)}
    write_text(output / "explain-analyze.txt", plan)
    write_json(output / "profile.json", {
        "schema_version": 2,
        "variant": args.variant,
        "parameters": asdict(params),
        "result": result,
        "profile": profile_payload,
        "storage": variant_storage_metrics(snapshot_dir, args.variant),
        "notes": ["Profiling is collected separately from benchmark timings.", "Child operator cumulative times must not be summed as wall-clock time."],
    })
    print(f"profile written to {output}")
    return 0


class ResultCache:
    """Filesystem result cache used only by the offline request-sequence test."""

    def __init__(self, root: pathlib.Path, ttl_seconds: int = 600, max_entries: int = 64):
        self.root = root
        self.ttl_seconds = ttl_seconds
        self.max_entries = max_entries
        self.lock = threading.RLock()
        self.inflight: dict[str, threading.Event] = {}
        self.root.mkdir(parents=True, exist_ok=True)

    @staticmethod
    def key(payload: dict[str, Any]) -> str:
        canonical = json.dumps(payload, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
        return hashlib.sha256(canonical.encode()).hexdigest()

    def _path(self, key: str) -> pathlib.Path:
        return self.root / f"{key}.json"

    def get(self, key: str) -> dict[str, Any] | None:
        path = self._path(key)
        with self.lock:
            if not path.exists():
                return None
            try:
                value = load_json(path)
            except (OSError, ValueError):
                return None
            if time.time() - float(value.get("created_unix", 0)) > self.ttl_seconds:
                path.unlink(missing_ok=True)
                return None
            os.utime(path, None)
            return value

    def acquire_singleflight(self, key: str) -> tuple[bool, threading.Event]:
        """Return (owner, event). Waiters can await the event before retrying get."""
        with self.lock:
            event = self.inflight.get(key)
            if event is not None:
                return False, event
            event = threading.Event()
            self.inflight[key] = event
            return True, event

    def release_singleflight(self, key: str) -> None:
        with self.lock:
            event = self.inflight.pop(key, None)
            if event is not None:
                event.set()

    def put(self, key: str, value: dict[str, Any]) -> None:
        temp = self._path(key).with_suffix(".tmp")
        with self.lock:
            write_json(temp, {**value, "cache_key": key, "created_unix": time.time()})
            os.replace(temp, self._path(key))
            files = sorted(self.root.glob("*.json"), key=lambda item: item.stat().st_atime, reverse=True)
            for old in files[self.max_entries:]:
                old.unlink(missing_ok=True)
            windows = sorted(self.root.glob("*.parquet"), key=lambda item: item.stat().st_atime, reverse=True)
            for old in windows[self.max_entries:]:
                old.unlink(missing_ok=True)


def cache_window_key(snapshot_dir: pathlib.Path, params: QueryParams) -> str:
    manifest = load_json(snapshot_dir / "manifest.json") if (snapshot_dir / "manifest.json").exists() else {}
    return ResultCache.key({
        "snapshot_version": manifest.get("prepared_version", manifest.get("snapshot_version")),
        "source": str(snapshot_dir),
        "variant": params.variant,
        "start": params.start,
        "end": params.end,
        "username": params.username,
        "user_id": params.user_id,
        "permission_scope": params.permission_scope,
        "authorization_version": params.authorization_version,
        "statistics_rule_version": params.statistics_rule_version,
        "timezone": params.timezone,
    })


def cache_result_key(window_key: str, params: QueryParams) -> str:
    return ResultCache.key({"window_key": window_key, "scope": params.scope, "limit": params.limit, "offset": params.offset, "include_models": params.include_models})


def materialize_window_cache(database: pathlib.Path, snapshot_dir: pathlib.Path, params: QueryParams, path: pathlib.Path, threads: int | None, memory_limit: str | None, temp_directory: str | None) -> float:
    conn = open_readonly_database(database, threads, memory_limit, temp_directory)
    started = time.perf_counter()
    try:
        prepare_window_events(conn, params, snapshot_dir)
        temp = path.with_suffix(".tmp.parquet")
        temp.unlink(missing_ok=True)
        conn.execute(f"COPY (SELECT * FROM window_events) TO {sql_literal(str(temp))} (FORMAT PARQUET, COMPRESSION ZSTD)")
        os.replace(temp, path)
    finally:
        conn.close()
    return (time.perf_counter() - started) * 1000


def query_cached_window(database: pathlib.Path, params: QueryParams, window_path: pathlib.Path, threads: int | None, memory_limit: str | None, temp_directory: str | None) -> dict[str, Any]:
    conn = open_readonly_database(database, threads, memory_limit, temp_directory)
    try:
        conn.execute(f"CREATE OR REPLACE TEMP VIEW window_events AS SELECT * FROM read_parquet({sql_literal(str(window_path))})")
        # A cached window is already the prepared relation.  Force the
        # ordinary window aggregation path even when the original request used
        # D2; otherwise query_scope would bypass the view and rescan the wide
        # table, making the cache experiment invalid.
        cached_params = QueryParams(**{**asdict(params), "variant": "a"})
        rows, timings = query_scope(conn, cached_params, prepare=False, snapshot_dir=database.parent)
        model_details = query_model_details(conn, cached_params, rows)
        return {"schema_version": 2, "scope": params.scope, "parameters": asdict(params), "rows": rows, "model_details": model_details, "timings": {**timings, "window_prepare_ms": 0.0, "cache_window_read": True}}
    finally:
        conn.close()


def simulate(args: argparse.Namespace) -> int:
    snapshot_dir = pathlib.Path(args.snapshot).resolve()
    database = snapshot_dir / "ranking.duckdb"
    cache = ResultCache(pathlib.Path(args.cache_dir).resolve(), args.ttl_seconds, args.max_entries)
    sequence = [part.strip() for part in args.sequence.split(",") if part.strip()]
    report: dict[str, Any] = {"schema_version": 2, "sequence": sequence, "requests": [], "cache": {"window_hits": 0, "window_misses": 0, "result_hits": 0, "result_misses": 0, "singleflight_owners": 0, "singleflight_waiters": 0, "singleflight_timeouts": 0, "ttl_seconds": args.ttl_seconds, "max_entries": args.max_entries}}
    windows: set[str] = set()
    for scope in sequence:
        if scope not in SCOPES:
            raise SystemExit(f"sequence 含有未知维度: {scope}")
        params = params_from_args(args, scope)
        window_key = cache_window_key(snapshot_dir, params)
        result_key = cache_result_key(window_key, params)
        cached = cache.get(result_key)
        if cached is not None:
            report["cache"]["result_hits"] += 1
            report["requests"].append({"scope": scope, "window_key": window_key, "result_cache": "hit", "window_cache": "hit", "result": cached.get("result")})
            continue
        owner, event = cache.acquire_singleflight(result_key)
        if not owner:
            report["cache"]["singleflight_waiters"] += 1
            if not event.wait(timeout=args.singleflight_timeout):
                report["cache"]["singleflight_timeouts"] += 1
                raise RuntimeError(f"single-flight 等待超时: {result_key}")
            cached = cache.get(result_key)
            if cached is None:
                raise RuntimeError(f"single-flight 已结束但结果未发布: {result_key}")
            report["cache"]["result_hits"] += 1
            report["requests"].append({"scope": scope, "window_key": window_key, "result_cache": "singleflight-hit", "window_cache": "hit", "result": cached.get("result")})
            continue
        report["cache"]["singleflight_owners"] += 1
        report["cache"]["result_misses"] += 1
        try:
            window_path = cache.root / f"{window_key}.parquet"
            window_fresh = window_path.exists() and time.time() - window_path.stat().st_mtime <= args.ttl_seconds
            if window_key in windows and window_fresh:
                report["cache"]["window_hits"] += 1
                window_status = "hit"
            else:
                windows.add(window_key)
                report["cache"]["window_misses"] += 1
                window_status = "miss"
            started = time.perf_counter()
            if window_status == "miss" or not window_fresh:
                prepare_ms = materialize_window_cache(database, snapshot_dir, params, window_path, args.threads, args.memory_limit, args.temp_directory)
                result = query_cached_window(database, params, window_path, args.threads, args.memory_limit, args.temp_directory)
                result["timings"]["window_prepare_ms"] = prepare_ms
            else:
                result = query_cached_window(database, params, window_path, args.threads, args.memory_limit, args.temp_directory)
            elapsed = (time.perf_counter() - started) * 1000
            cache.put(result_key, {"result": result})
            report["requests"].append({"scope": scope, "window_key": window_key, "result_cache": "miss", "window_cache": window_status, "elapsed_ms": elapsed, "result": result})
        finally:
            cache.release_singleflight(result_key)
    write_json(pathlib.Path(args.output).resolve(), report)
    print(json.dumps(report, ensure_ascii=False, indent=2, default=str))
    return 0


def compare(args: argparse.Namespace) -> int:
    snapshot_dir = pathlib.Path(args.snapshot).resolve()
    output = pathlib.Path(args.output).resolve() if args.output else snapshot_dir / "comparison"
    output.mkdir(parents=True, exist_ok=True)
    variants = [item.strip() for item in args.variants.split(",") if item.strip()]
    reports = {variant: benchmark_variant(snapshot_dir, args, variant) for variant in variants}
    comparison: dict[str, Any] = {"schema_version": 2, "snapshot": str(snapshot_dir), "variants": {}, "selection": {}}
    for variant, report in reports.items():
        comparison["variants"][variant] = {"cold": report["batch"]["cold_summary"], "hot": report["batch"]["hot_summary"], "report": report}
    if reports:
        fastest = min(reports, key=lambda variant: reports[variant]["batch"]["hot_summary"]["median_ms"])
        comparison["selection"] = {"fastest_hot_median": fastest, "reason": "performance candidate only; reconcile is still required"}
    write_json(output / "comparison.json", comparison)
    lines = ["# Ranking Lab 实验对比", "", "| variant | cold median ms | cold P95 ms | hot median ms | hot P95 ms |", "| --- | ---: | ---: | ---: | ---: |"]
    for variant, item in comparison["variants"].items():
        lines.append(f"| {variant} | {item['cold']['median_ms']:.2f} | {item['cold']['p95_ms']:.2f} | {item['hot']['median_ms']:.2f} | {item['hot']['p95_ms']:.2f} |")
    lines.extend(["", f"最快热态中位数候选：{comparison['selection'].get('fastest_hot_median', '无')}。此结果不替代逐字段对账。"])
    write_text(output / "comparison.md", "\n".join(lines) + "\n")
    print(json.dumps(comparison, ensure_ascii=False, indent=2, default=str))
    return 0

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
    parser.add_argument("--variant", choices=VARIANTS, default="a")
    parser.add_argument("--timezone", default="UTC")
    parser.add_argument("--permission-scope", default="offline")
    parser.add_argument("--authorization-version", default="offline")
    parser.add_argument("--statistics-rule-version", default="ranking-v1")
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

    item = sub.add_parser("prepare", help="生成窄列明细、排序、分区、宽事实和日级候选")
    item.add_argument("--snapshot", required=True)
    item.add_argument("--timezone", default="UTC")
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
    item.add_argument("--variants", help="逗号分隔的实验变体，覆盖 --variant")
    item.add_argument("--cold-runs", type=int, default=3)
    item.add_argument("--hot-runs", type=int, default=3)
    item.add_argument("--output")
    item.set_defaults(func=benchmark)

    item = sub.add_parser("profile", help="生成 EXPLAIN ANALYZE 和 JSON 算子报告")
    item.add_argument("--snapshot", required=True)
    add_query_args(item)
    item.add_argument("--output")
    item.set_defaults(func=profile)

    item = sub.add_parser("simulate", help="模拟独立连接、跨请求窗口和结果缓存")
    item.add_argument("--snapshot", required=True)
    add_query_args(item)
    item.add_argument("--sequence", default=",".join(SCOPES))
    item.add_argument("--cache-dir", required=True)
    item.add_argument("--ttl-seconds", type=int, default=600)
    item.add_argument("--max-entries", type=int, default=64)
    item.add_argument("--singleflight-timeout", type=float, default=300.0)
    item.add_argument("--output", required=True)
    item.set_defaults(func=simulate)

    item = sub.add_parser("compare", help="运行多变体矩阵并生成 JSON/Markdown 报告")
    item.add_argument("--snapshot", required=True)
    add_query_args(item)
    item.add_argument("--variants", default=",".join(VARIANTS))
    item.add_argument("--cold-runs", type=int, default=3)
    item.add_argument("--hot-runs", type=int, default=3)
    item.add_argument("--output")
    item.set_defaults(func=compare)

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
