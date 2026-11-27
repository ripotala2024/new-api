# Ranking Lab

`ranking_lab.py` 是 new-api 分类排行的离线 DuckDB 验证工具。本轮仍只读固定 PostgreSQL 快照，不接入在线请求链路，不修改生产数据库。用户、Token、分组、模型、渠道五个维度共用同一套快照、请求身份和对账流程。

## 安装

需要 Python 3.10 或更高版本。测试机执行：

```bash
cd tools/ranking-lab
python3 -m venv .venv
. .venv/bin/activate
python -m pip install -r requirements.txt
```

```bash
export RANKING_LOG_SQL_DSN='host=... port=5432 dbname=... user=...'
export RANKING_MAIN_SQL_DSN='host=... port=5432 dbname=... user=...'
```

## PostgreSQL 参数 A/B 基准

`pg_ranking_benchmark.py` 不依赖 DuckDB。指定一条可信的 `SELECT`（或 `WITH … SELECT`），例如保存现有排行 SQL，并在文件里固定同一组时间范围、筛选条件和 Top N。每个样本使用新连接和独立的 `REPEATABLE READ READ ONLY` 事务；参数仅在当前事务生效。不同样本不共享同一个数据快照，建议使用静态测试数据。新连接也不意味着操作系统缓存已清空。

```bash
python3 -m pip install -r requirements-pg.txt
export RANKING_PG_BENCH_DSN='host=... port=5432 dbname=... user=...'
python3 scripts/pg_ranking_benchmark.py \
  --sql-file ranking-user.sql \
  --expect-database new-api --confirm-test-db \
  --work-mem-mib 4 --work-mem-mib 32 \
  --parallel-workers 0 --parallel-workers 1 \
  --repeat 2 --timeout-seconds 30 \
  --output artifacts/ranking/pg-benchmark.json
```

默认只生成估算计划。另行获准在隔离库实跑后才加 `--execute`；它会真正执行查询。默认单路串行、样本间至少暂停 1 秒、单语句上限 30 秒、锁等待上限 750 ms、每进程临时文件上限 1 GB。`work_mem` 不是单查询总内存上限，调优请从小窗口开始。`temp_file_limit` 需要有权设置该参数；权限不足时工具会报告失败，不会移除限制后重试。

建议使用只读角色和 `.pgpass`，勿把凭据放进命令参数或 SQL 文件。数据库名校验不是环境隔离的替代，**禁止指向生产**。报告只保存 SQL 哈希、脱敏计划节点、读写块、每轮耗时、有效设置和失败状态；不保存源 SQL、业务结果、DSN 或密码。用新路径输出，不覆盖历史报告。此前用过的完整排行三段 SQL 应逐条分别对照，不能把单段的 `Execution Time` 当作页面耗时。

## 镜像导出

`scripts/mirror_export.py` 通过当前 kubeconfig 只读导出指定时间范围。日期按 `--timezone` 解释，默认 `Asia/Shanghai`；只写日期时，`--end` 包含当天。导出标识会脱敏，`other` 仅保留排行所需字段。中断后使用完全相同的参数加 `--resume`。

```bash
python3 scripts/mirror_export.py \
  --start 2026-11-01 \
  --end 2026-11-30 \
  --output artifacts/ranking/november
```

导出完成后继续使用下文的 `prepare`、`query`、`benchmark` 和 `reconcile`。

## 固定快照

报告时间沿用闭区间语义，`--start` 和 `--end` 使用 Unix 秒。默认导出前后一天 guard band。快照、manifest 和所有候选变体必须使用同一个目录，禁止把不同数据版本混在同一轮对比中。

```bash
python ranking_lab.py snapshot \
  --start 1761264000 --end 1763856000 \
  --guard-days 1 --output artifacts/ranking/30d
python ranking_lab.py prepare \
  --snapshot artifacts/ranking/30d --timezone Asia/Shanghai
```

`prepare` 生成以下候选。A 是当前基线，B 是按时间有序原生表，C0/C1/C2 是无分区、按天、按月 Hive Parquet，D1/D2 是宽事实路径，F 保存日级可加指标与请求级状态。候选只用于离线实验，不能据此推断生产已接入。

## 五阶段实验命令

### A/B/C 性能基线和存储对照

```bash
python ranking_lab.py benchmark \
  --snapshot artifacts/ranking/30d --scope all \
  --start 1761264000 --end 1763856000 \
  --variants a,b,c0,c1,c2 --cold-runs 3 --hot-runs 3 \
  --threads 1 --memory-limit 1GB \
  --temp-directory /var/tmp/ranking-lab \
  --output artifacts/ranking/30d/benchmark/abc
```

每个候选记录每轮墙钟耗时、中位数、P95、准备耗时、参数、manifest SHA、Python 版本和资源设置。`profile` 独立采集 `EXPLAIN ANALYZE` 与 JSON profiling，避免 profiling 开销污染普通计时。

```bash
python ranking_lab.py profile \
  --snapshot artifacts/ranking/30d --scope user --variant a \
  --start 1761264000 --end 1763856000 \
  --threads 1 --memory-limit 1GB \
  --output artifacts/ranking/30d/profile/a
```

### D 宽事实和直接聚合验证

```bash
python ranking_lab.py benchmark \
  --snapshot artifacts/ranking/30d --scope all \
  --start 1761264000 --end 1763856000 \
  --variants a,d1,d2 --cold-runs 3 --hot-runs 3 \
  --output artifacts/ranking/30d/benchmark/d
```

D1 将渠道和请求事实前置到 `ranking_wide_events`。`first_success_at` 仍在查询截止时刻判断。D2 的结果必须使用同一组 PostgreSQL 基线 JSON 逐字段对账，错误尝试和跨日请求不能因物化而改变。

### E 独立请求、窗口复用和结果缓存

`simulate` 每个请求单独打开 DuckDB 连接，使用包含快照版本、时间范围、筛选条件、权限范围、授权版本和统计规则版本的窗口键。结果键另外包含维度、排序覆盖、分页和模型明细选项。缓存文件通过临时文件原子替换，过期和容量淘汰会记录在报告中。

```bash
python ranking_lab.py simulate \
  --snapshot artifacts/ranking/30d --sequence user,token,group,model,channel,token \
  --start 1761264000 --end 1763856000 --variant d2 \
  --cache-dir artifacts/ranking/30d/cache \
  --ttl-seconds 600 --max-entries 64 \
  --singleflight-timeout 300 \
  --output artifacts/ranking/30d/cache-report.json
```

同连接 `scope=all` 只能验证连接内 TEMP 表复用，不能作为跨 HTTP 请求复用的证据。`simulate` 报告分别给出窗口命中、结果命中、single-flight owner/waiter 和未命中，并明确当前命令按序列执行；测试机应额外以同键并发请求验证等待者不会重复物化。D2 的窗口缓存读取会强制走已物化窗口聚合，不能通过重新扫描 `ranking_wide_events` 偷取缓存收益。

### F 日级预聚合和精确回退

F 保存 `daily_additive` 和 `daily_request_states`。请求数、错误请求、重试和单次失败不直接累加日计数。带完整自然日、无模型明细的请求可以读取日级数据并按请求身份跨日去重，部分日期、模型明细或无法证明可合并的过滤回退到明细路径，并在结果的 `fallback_reason` 中记录原因。

```bash
python ranking_lab.py query \
  --snapshot artifacts/ranking/30d --variant f --scope all \
  --start 1761264000 --end 1763856000 \
  --output artifacts/ranking/30d/results/f
```

### 统一矩阵和报告

```bash
python ranking_lab.py compare \
  --snapshot artifacts/ranking/30d --scope all \
  --start 1761264000 --end 1763856000 \
  --variants a,b,c0,c1,c2,d1,d2,f \
  --cold-runs 3 --hot-runs 3 \
  --output artifacts/ranking/30d/comparison
```

输出 `comparison.json` 和 `comparison.md`。最快候选只代表性能排序，不能替代逐字段正确性验收。

## 查询和对账

```bash
python ranking_lab.py query --snapshot artifacts/ranking/30d --variant d2 \
  --scope all --start 1761264000 --end 1763856000 \
  --include-models --output artifacts/ranking/30d/results/d2
python ranking_lab.py reconcile \
  --postgres artifacts/ranking/30d/postgres-results \
  --duckdb artifacts/ranking/30d/results/d2 \
  --output artifacts/ranking/30d/reconciliation/d2.json
```

PostgreSQL 基线 JSON 必须由测试机按相同时间、站点、权限和统计规则导出。
结果 JSON 同时提供与当前 Go 排行接口对应的 `retry_success_count`、`retry_failed_count`、`direct_error_count`，以及实验诊断用的请求级计数。重试计数排除缺失 Request ID 的直接错误，成功状态按报告起止闭区间判断。
当前正式业务字段是排行接口已有的金额、Token、请求、错误率、平均耗时和三类重试计数；`error_attempt_count`、`missing_id_error_count`、`retry_failed_request_count`、`retry_success_request_count`、`single_failure_request_count` 仅是请求事实诊断字段，不属于 Go `RankingItem`/`ModelDetail` 合同。它们仍会写入 JSON，并在 reconcile 报告的 `diagnostic_differences` 中单独对账；正式 `difference_count` 只统计共同业务字段和模型明细。PG 基线可以保留这些列，也可以省略，reconcile 会按同一诊断字段集合处理，不需要把实验列扩展为新的 PG 业务接口。
五个维度统一按 `quota DESC` 和业务主键列 `ASC NULLS LAST` 排序：user=`user_id,username`，token=`token_id,token_name,username,group_name`，group=`group_name`，model=`model_name`，channel=`channel_id,channel_name`。这套顺序同时用于 SQL 的 LIMIT/OFFSET 和对账器的稳定顺序检查，避免配额并列时分页漂移。对账器先按该契约规范化两侧页面；`ordering_difference_count` 只记录规范化后仍不一致的顺序，旧导出文件的原始顺序差异放在 `source_ordering_difference_count`，不会掩盖共同业务字段的逐字段结果；金额和浮点字段只能使用明确的绝对误差与相对误差，不能通过放宽容差掩盖差异。

## 测试机报告目录

建议每个数据窗口独立保存：

```text
artifacts/ranking/<window>/
  manifest.json
  ranking_raw.parquet
  ranking.duckdb
  variants/{c0,c1,c2}/events/
  profile/<variant>/{profile.json,explain-analyze.txt}
  benchmark/{abc,d}/benchmark.json
  results/<variant>/{user,token,group,model,channel}.json
  postgres-results/{user,token,group,model,channel}.json
  reconciliation/<variant>.json
  cache-report.json
  comparison/{comparison.json,comparison.md}
```

请同时记录测试机 CPU、内存、磁盘、DuckDB/Python 版本、线程数、memory limit、临时目录、数据 SHA、实际扫描文件数和 row-group 裁剪证据。当前本机未安装 DuckDB 时只能运行编译和单元测试，不能把它写成真实数据性能结论。

## 本地语义门禁

```bash
python3 -m py_compile ranking_lab.py
python3 -m unittest -v test_ranking_lab.py
```

快照准备阶段保留 `use_time` 的 NULL。这样原生排行的 `AVG(use_time)` 与 PostgreSQL 的 NULL 忽略规则一致，日级候选用 `use_time_sum/use_time_count` 计算平均值。对账器会报告重复业务键，避免用字典覆盖重复行后误报一致。原生 A/B/D/F 的 `storage.bytes` 是整个 `ranking.duckdb` 文件大小，报告同时给出候选关系行数、列数和 `storage_info` 行数；它不能被解释为单个 DuckDB 表的精确字节归属。

## 原始日志完整性与下一阶段

`snapshot` 的 `ranking_raw.parquet` 和 `prepare` 生成的 `ranking_log_details` 保留当前 `model.Log` 对应的完整持久化日志列：`log_id`、`user_id`、`created_at`、`type`、`content`、`username`、`token_name`、`model_name`、`quota`、`prompt_tokens`、`completion_tokens`、`use_time`、`is_stream`、`channel_id`、`token_id`、`group_name`、`ip`、`request_id`、`upstream_request_id`、`other`、`usage_backfill_status`、`site`、`source_id`、`frt_ms`、`stream_error`。渠道名称来自同一快照的 `channels.parquet`；`other` 原文保留所有供应商和计费扩展字段。排行候选仍使用窄的 `ranking_events`，不以性能投影替代原始对账源。

当前 A～F 是固定快照验证。下一阶段先在本工具中验证旁路服务模型，再实现服务和 Portal：

```text
G1/G2  共享五维聚合、请求事实和日级 rollup
H1     1～2 分钟增量水位、修正窗口、幂等合并、热数据与快照发布
H2     固定查询预热、缓存失效、single-flight 和失败回退
H3     统计卡片 Bundle 与五维排行 Bundle 共用 snapshot
```

每轮增量结果必须和同一数据时点的全量重建逐字段对账，覆盖新增、重复导入、用量回填、跨日重试、晚到事件和跨站请求。冷查询必须走汇总层，不能因为结果缓存未命中而重新扫描完整 30 天原始日志。增量刷新、热数据和快照原子发布验证完成后，再进入旁路同步服务、Analytics API 与 Portal 页面实现。

## Phase 3 G1/G2 离线验证

G1/G2 先在本地确定性夹具上验证语义，不接入在线请求链路或生产数据库。`phase3_gg.py` 默认生成覆盖跨日重试、不同维度重试、晚到事件、用量回填形态、缺失 `request_id`、跨站同 ID 和 `use_time=NULL` 的八行事件，并输出 JSON/Markdown 刷新前置报告：

```bash
cd tools/ranking-lab
python3 phase3_gg.py \
  --output artifacts/ranking/phase3/g-report.json
python3 -m unittest -v test_phase3_gg.py
```

G1 在一个共享窗口遍历中同时更新用户、Token、分组、模型、渠道五个 grouping set，并与五次独立维度参考逐字段比较。报告记录共享窗口行数、扫描次数、五维结果摘要和计时；其中 `GROUP BY GROUPING SETS ((user),(token),(group),(model),(channel))` 是后续 DuckDB SQL 实现必须保持的计算契约。

G2 先构建按自然日、维度和请求身份的 additive/request-state rollup，再合并完整自然日范围，并与同一时点的事件级全量重建逐字段对账。请求状态按站点隔离，跨日和跨维度重试合并后再计算请求数、错误/重试计数；缺失 Request ID 保持逐事件直接错误；`use_time` 使用 `sum/count` 保留 NULL 忽略语义。日级 rollup 对非完整 UTC 自然日会报告 `fallback-required`，不得静默把整日数据算入部分时间窗口。

这是语义和可复现性门禁。报告中的小夹具墙钟耗时不代表测试机或生产性能；真实快照仍需用 `ranking_lab.py` 的 DuckDB profile/benchmark 和 PostgreSQL 基线逐字段复核。

### Phase 3 离线验证（G1/G2/H1/H2/H3）

`phase3_incremental.py` 是独立的、无外部依赖的协议验证入口。它只在内存中模拟旁路刷新，不连接 PostgreSQL/DuckDB，不修改在线请求链路，也不会把测试数据写入生产目录。默认 fixture 覆盖新增、1～2 分钟复读、复合水位、修正窗口、用量回填、跨日重试、缺失 `request_id`、跨站同 ID、晚到事件、当天热数据、snapshot 原子发布、固定查询预热、缓存失效、single-flight 和失败回退。

```bash
PYTHONPATH=tools/ranking-lab \
  python3 tools/ranking-lab/phase3_incremental.py \
  --interval-seconds 120 \
  --correction-window-seconds 300 \
  --output artifacts/ranking/30d/phase3/phase3-report.json
```

也可以把测试机导出的 JSON 数组、JSONL 或 `{ "events": [...] }` 文件作为输入；字段同时接受 `ranking_lab.py` 的长字段名和 fixture 的短字段名：

```bash
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_incremental.py \
  --events artifacts/ranking/30d/phase3/events.jsonl \
  --start 1761264000 --end 1763856000 \
  --permission-scope offline --authorization-version auth-v1 \
  --statistics-rule-version ranking-v1 \
  --output artifacts/ranking/30d/phase3/phase3-report.json
```

输出包括：

```text
phase3-report.json       # G1/G2/H1/H2/H3 总报告及 PASS/FAIL 门禁
h1-refresh-report.json   # H1 各轮水位、修正、热数据、发布和对账
h2-cache-report.json     # H2 预热、失效、single-flight 和失败回退
phase3-report.md         # 可读摘要、刷新轮次、性能对比和边界
```

其中 H1 每轮记录候选行、新增、修正、重复导入、晚到行、复合水位、修正窗口起点、受影响请求、热数据行数、刷新耗时和原子发布状态；staging 校验失败必须保持旧 snapshot。H2 记录固定查询预热、缓存 hit/miss、旧版本失效条目、single-flight owner/waiter、失败清理和回退的 snapshot ID。G1/G2/H3 的逐字段结果、窗口/快照键和权限/规则隔离证据也写入同一报告。

本地门禁：

```bash
python3 -m py_compile tools/ranking-lab/phase3_incremental.py
cd tools/ranking-lab
python3 -m unittest -v test_phase3_incremental.py test_phase3_h3.py test_phase3_gg.py test_ranking_lab.py
```

该入口产生的是确定性协议和统计语义证据，不代表测试机真实 DuckDB 的扫描、内存或 P95 性能。生产数据验收仍需使用同一快照、PostgreSQL 基线和 `ranking_lab.py` 的 profile/benchmark/reconcile 命令。

H3 也可以单独复核统计卡片/五维 Bundle 契约（从快照目录的 `manifest.json` 读取 snapshot 标识）：

```bash
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_h3.py \
  --snapshot artifacts/ranking/30d \
  --output artifacts/ranking/30d/phase3/h3-report.json
```

### 镜像机兼容入口（首次执行）

测试机也可以从任意工作目录调用仓库内的兼容入口。`run.sh` 和
`run-phase3.sh` 会计算自身目录并把 `validate.py` 的绝对路径直接传给
`python3 -I`；实现不再把代码塞进 `-c` 或依赖 `runpy` 的隐式参数，因此
首次执行不会把 `-c` 当成脚本路径而报 `FileNotFoundError`。这些入口仍然
只运行离线校验，不连接 PostgreSQL、Redis 或在线 API。

```bash
bash tools/ranking-lab/run.sh g1-g2 \
  --output artifacts/ranking/phase3/g-report.json
bash tools/ranking-lab/run-phase3.sh phase3-fixture \
  --interval-seconds 120 --correction-window-seconds 300 \
  --output artifacts/ranking/phase3/phase3-report.json
bash tools/ranking-lab/run-phase3.sh phase3-real \
  --events artifacts/ranking/30d/phase3/events.jsonl \
  --output artifacts/ranking/30d/phase3/phase3-report.json
```

真实规模/连续轮次验证也可通过同一入口转发到
`phase3_real.py`（例如 `bash run.sh phase3-real scale ...`、
`bash run.sh phase3-real matrix ...` 或 `bash run.sh phase3-real incremental ...`）。

兼容的事件数组模式（不带 `scale`/`matrix`/`incremental` 子命令）必须显式
提供 `--events`，避免操作员误把内置夹具结果当成真实镜像数据；省略
`--output` 时会写入当前目录下的
`artifacts/ranking/phase3/` 默认报告。首次调用前可用
`bash tools/ranking-lab/run.sh --help` 查看兼容命令。回归门禁为：

```bash
python3 -m unittest -v tools/ranking-lab/test_cli_wrappers.py
```

## Phase 3 C/D 真实规模与多轮镜像增量

phase3_real.py 是测试机专用的旁路 runner。scale 只读取已经导出的
DuckDB 快照并调用现有 ranking_lab.py benchmark，同时采样 benchmark 子进程的
RSS、CPU、Linux I/O、spill 目录大小和 DuckDB PRAGMA storage_info row-group
数量。PG 侧计时必须由测试机另行生成只读 JSON；缺少 PG 参考时比较状态为
pending，不会把一天的镜像数据或一次 cold 连接当成生产倍数。

~~~bash
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_real.py scale \
  --label 7d --snapshot artifacts/ranking/7d \
  --start 1761264000 --end 1761868799 \
  --variants a,b,c0,c1,c2,d1,d2,f --threads 1 \
  --memory-limit 1GB --cold-runs 3 --hot-runs 3 \
  --temp-directory artifacts/ranking/7d/phase3-spill \
  --pg-reference artifacts/ranking/7d/postgres-reference.json \
  --output artifacts/ranking/7d/phase3-scale.json
~~~

对 30d 和接近 8M 行快照重复同一命令，或用矩阵命令集中运行。矩阵缺少任一
要求标签会输出 NOT_RUN，不会生成虚构数据：

~~~bash
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_real.py matrix \
  --case 7d=artifacts/ranking/7d \
  --case 30d=artifacts/ranking/30d \
  --case 8m=artifacts/ranking/8m \
  --require 7d,30d,8m \
  --output artifacts/ranking/phase3-scale-matrix.json
~~~

scale 报告包含 manifest 行数和 SHA、benchmark JSON、子进程墙钟/RSS/CPU/I/O、
spill 峰值/最终字节、每个原生关系的 row-group 数量、profile 的累计扫描行数和
扫描算子数、PG 参考和同窗口五次独立查询对比。PG 对比使用五条独立查询耗时的
总和对 DuckDB 共享窗口 batch 耗时；`row_group_count` 是 DuckDB
`storage_info` 证据，不能替代 EXPLAIN 中的真实扫描裁剪；PG 参考应同时保存
五条查询的 wall time、work_mem、临时文件和执行计划。

incremental 消费镜像 PG 只读导出产生的每轮 JSON/JSONL 或 ranking_raw.parquet 目录（可以是累计快照，也可以
是同一窗口的重复导出），在 state 目录中用临时文件替换 events.jsonl 和
state.json。每轮报告候选行、实际导入行、重复、变更、修正窗口、晚到、受影响
请求、水位、热数据、刷新耗时、RSS 和 state/temp 大小。--interrupt-round 在
临时 staging 上执行后丢弃，--fail-round 在校验前失败；两者都验证旧 snapshot
仍可查询，下一次去掉开关即可从 state 目录恢复。

~~~bash
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_real.py incremental \
  --round artifacts/mirror/r1.jsonl --round artifacts/mirror/r2.jsonl \
  --round artifacts/mirror/r3.jsonl --round artifacts/mirror/r4.jsonl \
  --state-dir artifacts/ranking/phase3/incremental-state \
  --interval-seconds 120 --correction-window-seconds 300 \
  --output artifacts/ranking/phase3/incremental-report.json

# 中断/重启演练：第一次保持旧 snapshot，第二次直接复用同一 state 继续
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_real.py incremental \
  --round artifacts/mirror/r1.jsonl --round artifacts/mirror/r2.jsonl \
  --interrupt-round 2 --stop-on-interrupt \
  --state-dir artifacts/ranking/phase3/incremental-state \
  --output artifacts/ranking/phase3/interrupted.json
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_real.py incremental \
  --round artifacts/mirror/r2.jsonl --round artifacts/mirror/r3.jsonl \
  --state-dir artifacts/ranking/phase3/incremental-state \
  --output artifacts/ranking/phase3/resumed.json
~~~

这些命令仍是离线验证：导出本身应使用 scripts/mirror_export.py 的只读、
脱敏流程，不能把 runner 接到生产同步器。每个增量报告必须和相同时间点的
全量 ranking_lab.py query/reconcile 逐字段对账；真实镜像只有 44,299 行时，
C/D 结论仍标为小窗口语义/资源证据，直到 7d、30d 和接近 8M 行矩阵完整。

## 当前真实镜像结论

已复核的分享包只有 44,299 条事件、44,296 个请求事实、约一天数据。修复后的
`reconcile` 正式业务字段差异为 0；5 个请求事实诊断字段单独报告 225 项差异，
旧 PG 导出渠道并列的原始顺序差异单独记录，稳定键规范化后顺序差异为 0。G1
共享窗口约 510 ms 对五次独立扫描约 1,186 ms；G2 全量约 570.6 ms 对日级
rollup 合并约 346.8 ms；H1 真实数据只跑了一轮，H2/H3 仍是离线模拟。DuckDB
约 109/133 ms（hot/connection-cold）和 Parquet 约 119/121 ms 的单日单线程
各一次样本，不能直接宣称生产提速。PG 计划的重复扫描、聚合和临时落盘证据支持
共享窗口方向，但 Phase 3 仍未完成生产验收；必须先完成 7d、30d、接近 8M 行、
多轮真实增量和中断/重启证据，才进入旁路同步或在线 API/Portal 设计。


## Analytics Site 正式设计（2026-11-27）

用户已确认旁路独立服务架构并追加完整日志迁移、Redis 必需、Parquet 主持久化、单 PG、Asia/Shanghai、可调同步周期与 1C1GiB/I/O 预算。正式决策与完整设计见 [Analytics Site 设计](design-analytics-site.md)。本文历史实验结论保持不变，未完成的真实规模、增量、低资源和权限验证仍是生产门禁。当前仅设计文档，不实施、不接入生产。

### P1 checkpoint 协议升级

`phase3_real.py incremental` 现在使用不可变 `generations/*.jsonl` + 单一原子提交点 `state.json` (schema_version=2)，校验 SHA256、行数、事件身份与水位。旧 schema 1 两文件状态无法证明崩溃一致性，请保留原目录并用新目录重新导入离线轮次，不自动迁移；失败留下的候选 generation 不对外可见。新增真实子进程在切换指针前退出的测试；仍是全量 JSONL 离线参考，非正式 Parquet 同步器。支持 180 秒模拟周期和含 ranking_raw.parquet 的轮次目录。

### P1 真实规模低资源证据入口

在已隔离的 1 CPU / 1 GiB cgroup 内，准备真实 7d、30d、接近 8M 的 snapshot/prepare 目录（见 Phase 3），安装 requirements.txt，执行：

```sh
python3 phase1_scale_gate.py \\
  --case 7d=/path/to/7d --case 30d=/path/to/30d --case 8m=/path/to/8m \\
  --pg-reference 7d=/path/to/7d-pg.json \\
  --reconcile 7d=/path/to/7d-reconcile-bound.json \\
  --output artifacts/p1-scale.json
```

按每个标签提供 PG 计时和对账文件。PG timing JSON 在原格式增加 raw_sha256/start/end；对账 JSON 外层为 raw_sha256/start/end/reconcile（原 reconcile 输出），必须是真实同窗证据，不能手工填写无关报告。入口验证 raw hash、实际 Parquet 行数、范围、资源限制，分别记录 I/O 设备计数差和 OOM。缺少真实输入不运行，缺少同窗参考只报告 INCOMPLETE，齐备也仅 EVIDENCE_READY_FOR_REVIEW。不是全功能验收，不验证同步 4 MB/s 实际节流。历史 scale runner 子进程输出改为临时文件防止大输出阻塞，并增加 900 秒超时；profile 失败不再伪装成功。
