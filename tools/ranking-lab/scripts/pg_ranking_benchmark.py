#!/usr/bin/env python3
"""在隔离 PostgreSQL 测试库为同一份 SQL 做串行参数对照。"""
from __future__ import annotations

import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import statistics
import sys
import time

PLAN_FIELDS = (
    'Startup Cost', 'Total Cost', 'Plan Rows', 'Plan Width', 'Actual Rows', 'Actual Loops',
    'Workers Planned', 'Workers Launched', 'Rows Removed by Filter', 'Heap Fetches',
    'Shared Hit Blocks', 'Shared Read Blocks', 'Shared Dirtied Blocks', 'Shared Written Blocks',
    'Temp Read Blocks', 'Temp Written Blocks', 'Sort Space Used', 'Hash Batches', 'HashAgg Batches',
    'Peak Memory Usage', 'Disk Usage',
)


def summarize_plan(document):
    report = {k: document[0][k] for k in ('Planning Time', 'Execution Time') if k in document[0]}

    def summarize(node):
        # 不保留 Filter、Index Cond、Output 或其他可能含实际参数的表达式。
        result = {'Node Type': node['Node Type']}
        for k in PLAN_FIELDS:
            if type(node.get(k)) in (int, float):
                result[k] = node[k]
        for k in ('Sort Method', 'Sort Space Type', 'Strategy', 'Join Type'):
            if k in node:
                result[k] = node[k]
        if 'Plans' in node:
            result['Plans'] = [summarize(child) for child in node['Plans']]
        return result

    return {**report, 'Plan': summarize(document[0]['Plan'])}


def run_case(conn, database, sql, settings, timeout, execute):
    flags = 'ANALYZE, BUFFERS, TIMING OFF, SUMMARY, FORMAT JSON' if execute else 'COSTS, FORMAT JSON'
    with conn.transaction():
        conn.execute('SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY')
        for key, value in {**settings, 'statement_timeout': f'{timeout}s', 'lock_timeout': '750ms',
                           'temp_file_limit': '1GB'}.items():
            conn.execute('SELECT set_config(%s, %s, true)', (key, value))
        info = conn.execute("SELECT current_database(), current_setting('transaction_read_only'), "
                            "current_setting('server_version_num')::int").fetchone()
        if info[:2] != (database, 'on'):
            raise ValueError('目标数据库或只读状态校验未通过')
        effective = {key: conn.execute('SELECT current_setting(%s)', (key,)).fetchone()[0]
                     for key in dict.fromkeys((*settings, 'jit', 'statement_timeout', 'lock_timeout', 'temp_file_limit'))}
        start = time.monotonic()
        # 扩展协议的单条预编译语句，拒绝把第二条 SQL 拼进 EXPLAIN 后执行。
        document = conn.execute(f'EXPLAIN ({flags})\n{sql}', prepare=True).fetchone()[0]
        if isinstance(document, str):
            document = json.loads(document)
        wall_ms = (time.monotonic() - start) * 1000
        return {'status': 'ok', 'explain_wall_ms': round(wall_ms, 3), 'effective_settings': effective,
                'server_version_num': info[2], **summarize_plan(document)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--sql-file', type=Path, required=True, help='一条可信 SELECT 或 WITH … SELECT，不支持 psql 元命令')
    parser.add_argument('--expect-database', required=True, help='连接后核对的测试数据库名')
    parser.add_argument('--confirm-test-db', action='store_true', required=True, help='确认 DSN 指向隔离测试库')
    parser.add_argument('--execute', action='store_true', help='实际执行 EXPLAIN ANALYZE；默认只生成估算计划')
    parser.add_argument('--work-mem-mib', type=int, action='append', help='可重复，默认 4，最大 128')
    parser.add_argument('--parallel-workers', type=int, choices=(0, 1, 2), action='append', help='可重复，默认 0')
    parser.add_argument('--jit', choices=('on', 'off'), action='append', help='可重复；不传时沿用数据库设置')
    parser.add_argument('--repeat', type=int, choices=range(1, 11), default=1)
    parser.add_argument('--timeout-seconds', type=int, default=30, help='每条语句上限，1–120 秒')
    parser.add_argument('--pause-seconds', type=float, default=1, help='样本间暂停，至少 1 秒')
    parser.add_argument('--output', type=Path, required=True, help='新建汇总报告，不覆盖已有文件')
    args = parser.parse_args()
    if not 1 <= args.timeout_seconds <= 120 or not math.isfinite(args.pause_seconds) or args.pause_seconds < 1:
        parser.error('超时需在 1–120 秒之间，暂停至少 1 秒')
    if not all(1 <= m <= 128 for m in args.work_mem_mib or [4]):
        parser.error('work_mem 必须在 1–128 MiB 之间')
    dsn = os.environ.get('RANKING_PG_BENCH_DSN')
    if not dsn:
        parser.error('请通过 RANKING_PG_BENCH_DSN 提供隔离测试库 DSN，可配合 .pgpass')
    try:
        import psycopg
    except ImportError:
        parser.error('缺少 psycopg，请安装 requirements-pg.txt')
    text = args.sql_file.read_text(encoding='utf-8').strip()
    if not text or len(text) > 256_000:
        parser.error('SQL 文件为空或超过大小限制')
    variants = []
    for mem in dict.fromkeys(args.work_mem_mib or [4]):
        for workers in dict.fromkeys(args.parallel_workers or [0]):
            for jit in dict.fromkeys(args.jit or [None]):
                settings = {'work_mem': f'{mem}MB', 'max_parallel_workers_per_gather': str(workers)}
                if jit is not None:
                    settings['jit'] = jit
                variants.append(settings)
    if len(variants) * args.repeat > 60:
        parser.error('一次最多运行 60 个样本，请缩小矩阵')
    os.umask(0o077)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    results = []
    with args.output.open('x', encoding='utf-8') as handle:
        for iteration in range(args.repeat):
            # 交替执行顺序，减少同一变体始终首先使用较冷缓存的偏差。
            order = range(len(variants)) if iteration % 2 == 0 else reversed(range(len(variants)))
            for variant in order:
                if results:
                    time.sleep(args.pause_seconds)
                try:
                    with psycopg.connect(dsn, connect_timeout=5, autocommit=True,
                                         options='-c default_transaction_read_only=on -c statement_timeout=5000',
                                         application_name='ranking_lab_pg_benchmark') as conn:
                        result = run_case(conn, args.expect_database, text, variants[variant], args.timeout_seconds, args.execute)
                except psycopg.Error as exc:
                    # SQL 错误正文可能包含凭证或业务参数，只记录 SQLSTATE。
                    result = {'status': 'canceled' if exc.sqlstate == '57014' else 'failed', 'sqlstate': exc.sqlstate}
                results.append({'iteration': iteration + 1, 'variant': variant, **result})
                print(f'第 {iteration + 1} 轮，变体 {variant}: {result["status"]}', flush=True)
        summaries = []
        for variant in range(len(variants)):
            samples = [r for r in results if r['variant'] == variant]
            elapsed = [r['Execution Time'] for r in samples if 'Execution Time' in r]
            summaries.append({'variant': variant, 'succeeded': sum(r['status'] == 'ok' for r in samples),
                              'samples': len(samples), 'median_execution_ms': statistics.median(elapsed) if elapsed else None})
        json.dump({'schema_version': 1, 'engine': 'postgresql', 'mode': 'analyze' if args.execute else 'estimate',
                   'sql_sha256': hashlib.sha256(text.encode()).hexdigest(), 'timeout_seconds': args.timeout_seconds,
                   'variants': variants, 'samples': results, 'summary': summaries}, handle, ensure_ascii=False, indent=2)
        handle.write('\n')
    return 0 if all(r['status'] == 'ok' for r in results) else 1


if __name__ == '__main__':
    try:
        raise SystemExit(main())
    except (OSError, ValueError) as exc:
        print(f'基准未完成：{type(exc).__name__}。请核对 DSN 目标、SQL 文件和输出路径。', file=sys.stderr)
        raise SystemExit(2) from None
