# Ranking Lab

`ranking_lab.py` 是 new-api 分类排行的离线 DuckDB 验证工具。它运行在能访问 PostgreSQL 日志库的环境中，生成固定快照并复用同一份 `request_facts` 完成用户、Token、分组、模型和渠道五个维度的查询。

## 安装

需要 Python 3.10 或更高版本。

```bash
cd tools/ranking-lab
python3 -m venv .venv
. .venv/bin/activate
pip install -r requirements.txt
```

连接信息通过环境变量或命令行传入。建议使用只读账号和 `.pgpass`，避免把密码放进 shell 历史。

```bash
export RANKING_LOG_SQL_DSN='host=... port=5432 dbname=... user=...'
export RANKING_MAIN_SQL_DSN='host=... port=5432 dbname=... user=...'
```

## 镜像导出

`scripts/mirror_export.py` 通过当前 kubeconfig 只读导出指定时间范围。日期按 `--timezone` 解释，默认 `Asia/Shanghai`；只写日期时，`--end` 包含当天。导出标识会脱敏，`other` 仅保留排行所需字段。中断后使用完全相同的参数加 `--resume`。

```bash
python3 scripts/mirror_export.py \
  --start 2026-11-01 \
  --end 2026-11-30 \
  --output artifacts/ranking/november
```

导出完成后继续使用上面的 `prepare`、`query`、`benchmark` 和 `reconcile`。

## 运行流程

报告时间沿用 new-api 当前闭区间语义，`--start` 和 `--end` 使用 Unix 秒。快照默认额外导出前后一天，用于跨日重试核对。

```bash
python ranking_lab.py snapshot \
  --start 1761264000 --end 1763856000 \
  --guard-days 1 \
  --output artifacts/ranking/30d

python ranking_lab.py prepare \
  --snapshot artifacts/ranking/30d

python ranking_lab.py query \
  --snapshot artifacts/ranking/30d \
  --scope all \
  --start 1761264000 --end 1763856000 \
  --include-models

python ranking_lab.py benchmark \
  --snapshot artifacts/ranking/30d \
  --scope all \
  --start 1761264000 --end 1763856000 \
  --cold-runs 3 --hot-runs 3 \
  --threads 1 --memory-limit 1GB \
  --temp-directory /var/tmp/ranking-lab
```

`query` 生成五个 JSON 文件，Token 结果包含模型明细。`scope=all` 时五个维度共享同一次窗口准备，`benchmark` 同时输出共享窗口、各维度聚合和批次总耗时。`--threads`、`--memory-limit` 和 `--temp-directory` 用于复现实机资源限制与溢写策略。Redis 不参与这些测试。

## 对账

将 PostgreSQL 当前实现导出的同参数 JSON 放入 `postgres-results/`，文件名使用 `user.json`、`token.json`、`group.json`、`model.json` 和 `channel.json`。然后执行：

```bash
python ranking_lab.py reconcile \
  --postgres artifacts/ranking/30d/postgres-results \
  --duckdb artifacts/ranking/30d/duckdb-results \
  --output artifacts/ranking/30d/reconciliation/report.json
```

返回码为 0 表示逐字段对账通过，返回码为 1 表示发现差异。报告会列出缺失分组、Token 模型明细和字段值差异，金额和浮点字段支持绝对误差与相对误差参数。

## 设计约束

- `snapshot` 只读访问 PostgreSQL，导出 `type IN (2,5)` 的窄投影，并在 manifest 中记录行数、时间范围和 SHA-256。
- `prepare` 一次解析 `other` JSON，并物化 `ranking_events` 和 `request_facts`，同时保留 PostgreSQL 兼容键和规范化请求键。
- 五个排行维度共享请求状态，成功状态按报告结束时间判断。
- 缺失 Request ID 使用物理日志 ID 保持逐行身份，避免把所有缺失值错误合并。
- `query` 输出请求数、错误数、重试成功、重试失败、单次失败、错误尝试次数和缺失 ID 错误数。
- 页面人工抽样与脚本逐字段对账使用同一份快照和同一组参数。
