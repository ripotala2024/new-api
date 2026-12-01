# New API 分类排行 DuckDB 第二阶段性能优化方案

- 日期：2026-11-25
- 状态：离线工具已实施；待测试机实测、逐字段对账和验收
- 范围：现有 Ranking Lab 离线验证工具；生产接入仅作后续设计
- 基线：本 PR（#12，feat/ranking-duckdb-lab），方案编写前 HEAD 2a81cd5d303e39ff67bee083f32d0bf82f377baf

## 1. 背景与目标

当前日志规模已超过 800 万条。第一阶段引入 DuckDB 固定快照、请求事实物化及五维排行对账，尚未接入在线业务。用户提供的另一份离线测试记录显示：

| 指标 | 参考耗时 |
| --- | ---: |
| 单维度完整查询 | 31.76–46.34 s |
| 五维共享一次窗口准备 | 73.30 s |
| 窗口已准备后的单维聚合 | 约 6–16 s |

以上为用户提供的测试摘要，原始环境、参数和 profiling 未独立复核；摘要中的 PR #154 无法在本 GitHub 仓库定位，不将其误作本 PR 已验收结果。正式基线须重新生成可追溯的报告。

本轮解决三个问题：首次查询的扫描、关联和物化成本；实际页面独立请求导致的重复窗口准备；历史数据不断增加后的性能退化。保持用户、Token、分组、模型、渠道五维及 Token 模型明细的一致业务口径，共用一套事实数据与执行机制，不为每个 Tab 建独立数据管道。

约束：不修改 PostgreSQL 业务写入、不引入 Redis 等额外必需中间件、不在本轮接入生产页面或自动同步任务；仅在离线工具中验证。所有性能收益以同数据、同参数、同资源实测为准。

## 2. 当前实现及瓶颈假设

源代码：[ranking_lab.py](ranking_lab.py)，[现有运行说明](README.md)。

- snapshot：从 PostgreSQL 只读导出 type IN (2,5) 的窄投影，按 created_at, id 排序，写入单个 ZSTD Parquet；报告时间为 Unix 秒闭区间，默认前后一天 guard band。
- prepare：将原始快照解析、清洗并物化为 ranking.duckdb 中的 ranking_events、request_facts、channels。ranking_events 的最终 CTAS 没有显式排序；request_facts 按 request_identity 聚合。无显式日期物理分区。
- query：按起止时间和筛选条件扫描 ranking_events，关联 request_facts 和 channels，按报告截止时刻判断成功状态，并物化连接级 TEMP TABLE window_events，再执行各维度聚合。
- scope=all 在同一连接复用窗口；实际页面切换 Tab 是独立请求，不会自动共享临时表。五维全部同步计算也会推迟首个 Tab 返回。

可能瓶颈包括扫描、请求事实 JOIN、宽行临时表写入/溢写、高基数 DISTINCT/GROUP BY 和排序，现阶段不假定其中任一项是主要瓶颈。分区只能直接降低扫描范围；即使扫描提速 10 倍，其他算子仍有成本。必须先定位瓶颈，再比较组合收益。

## 3. 总体架构

```mermaid
flowchart TD
    PG[PostgreSQL 只读快照 / 后续增量] --> RAW[固定原始快照和 manifest]
    RAW --> PREP[统一清洗、请求身份及事实计算]
    PREP --> N[DuckDB 原生时间有序表候选]
    PREP --> P[日期分区 Parquet 候选]
    N --> W[选优后物化排行宽事实]
    P --> W
    W --> Q[按实际时间和权限过滤]
    W -. 后续验证 .-> DAILY[可精确合并的日级统计]
    DAILY -. 完整日期和边界明细合并 .-> Q
    Q --> C[可跨请求复用的窗口或直接聚合]
    C --> A[五维按需聚合及结果缓存]
    A -. 后续生产接入 .-> UI[分类排行页面]
```

此图为目标和候选路径，不代表已实现。PostgreSQL 始终是权威数据源；分析数据可重建。存储方案由实验选优，计算复用独立于底层格式。

## 4. 优化设计

### 4.1 时间分区与有序存储（P0）

先比较原生有序单表与真正能够在查询阶段裁剪的日期分区。DuckDB 原生表自动维护 Zonemap，按 created_at 有序写入即可提升 Row Group 跳过效果；Parquet 可通过 Hive 日期目录过滤整文件，并用行组统计继续裁剪。仅将导入文件拆分、最终全部导入同一张原生表，不等于查询阶段拥有物理分区收益。

| 项目 | 建议 |
| --- | --- |
| 分区字段 | log_date，按已确认的业务统计时区生成 |
| 粒度 | 日为主候选，月为对照 |
| 分区内排序 | created_at, log_id |
| 原生表 | 显式 ORDER BY created_at, log_id 的 CTAS，检查实际存储统计 |
| Parquet | ZSTD；无分区文件作为格式对照；测试 Row Group 大小及文件大小 |
| 谓词 | 同时生成日期分区谓词与精确 Unix 秒闭区间谓词，不扩大统计窗口 |
| 历史维护 | 分区清理、压实、重建和校验；避免小文件泛滥 |

示例（候选，非当前文件结构）：

```text
artifacts/ranking/<snapshot>/<variant>/
  manifest.json
  events/log_date=2026-11-24/part-000.parquet
  events/log_date=2026-11-25/part-000.parquet
  ranking.duckdb
```

测试时必须让查询直接读取分区 Parquet（显式 hive_partitioning、日期谓词或等价已裁剪的文件清单），验证实际被扫描文件数及 Row Group 裁剪，不只验证导出目录结构。原生表排序和 Row Group 参数是否生效应通过 storage_info、profiling 及版本支持情况验证。避免按用户、Token、模型、渠道分区，防止高基数小文件及多维查询不适配。Parquet 方案与原生方案同时记录导入成本和磁盘开销。

参考： [DuckDB Indexing / Zonemaps](https://duckdb.org/docs/stable/guides/performance/indexing.html)、[Hive Partitioning](https://duckdb.org/docs/stable/data/partitioning/hive_partitioning.html)、[Parquet Tips](https://duckdb.org/docs/stable/data/parquet/tips.html)。

### 4.2 请求事实关联前置（P0）

在固定快照 prepare 阶段试验物化 ranking_wide_events，预先合并日志维度、消耗、响应时间、规范化请求身份、请求事实等。保留 log_id、created_at、type、site、request_identity、各排行维度、quota/original_quota、各类 Token、use_time、first_error_at、first_success_at、必要请求级统计以及渠道名称或可版本化维表键。

- 首次成功时间等快照事实可以提前计算；success_by_end 必须依报告截止时刻动态判断，不能使用最终成功布尔值代替。例如 24 日错误、25 日成功，查询截止 24 日不能计为重试成功。
- 错误尝试次数等字段是否随开始/结束时间、筛选范围或维度而变，必须按现有 PostgreSQL 口径验证；不得因为提前物化而将整个快照的次数错误归入子窗口。若需精确的截至时刻状态，保留可查询的请求事件时间序列或等价精确表示。
- guard band 不是请求最长生命周期的保证；对照基线验证跨快照边界请求。若不足，扩充事实扫描或记录无法对账的限制。
- 一次请求的后续成功、迟到事件、身份修正可能影响过去日期的宽表行。生产增量设计应有请求到受影响分区的定位、重算及原子版本发布；不能只更新新日志所在日期。
- 固定快照实验先对比现有 JOIN+TEMP、宽事实+TEMP、宽事实+直接聚合三条路径；宽表并非必然最优，记录重复字段带来的存储、内存和写放大代价。渠道映射等维表变化也需绑定快照版本。

### 4.3 跨请求窗口复用（P0）

目标是首次只准备并返回当前 Tab，后续相同条件切换其他 Tab 仅执行必要聚合，而不是同步算完五维才返回。若宽表直接聚合更快，则允许跳过物化窗口；以总成本和页面序列实测决定是否缓存明细窗口。

逻辑键：

```text
window_key = HASH(
  source/site + data_snapshot_version + statistics_rule_version,
  actual_start + actual_end + normalized_filters,
  effective_permission_scope + authorization_version
)
result_key = HASH(window_key, dimension, ordering, pagination_or_coverage,
                  top_n, detail_options)
```

权限由服务端解析，每次请求均重新鉴权；不信任客户端传入的缓存键或权限。不同站点、租户、有效权限、规则或数据版本不得意外共享。滚动范围（近 7/30 天）在首次查询时冻结实际起止时间和快照版本，后续 Tab 沿用；显式刷新或会话过期才更新。权限变更立即失效，不受 TTL 限制。

| 操作 | 复用策略 |
| --- | --- |
| 切换五个 Tab | 复用窗口，按需聚合 |
| 切回已查维度 | 优先命中排行结果 |
| 页码、Top N、排序 | 窗口不变；结果缓存覆盖范围允许时直接裁剪，否则补算 |
| Token 模型明细 | 复用窗口，按选择的 Token 键计算并单独缓存 |
| 时间、影响输入行的筛选变化 | 新键；只有证明语义等价才允许在原窗口二次过滤 |
| 权限、统计规则、数据版本变更 | 新键或失效；禁止越权返回旧缓存 |

离线实验模拟独立连接、独立请求、并发切 Tab，不以 scope=all 的同连接测试替代。候选为受单一管理器控制的独立 DuckDB 缓存表或不可变 Parquet 窗口文件，不能依赖连接级 TEMP TABLE 跨请求共享。避免写入只读分析快照；如采用可写缓存库，区分源快照和缓存生命周期，并验证 DuckDB 单进程写入、并发读写和锁竞争。

建议初始 TTL 5–10 分钟（可配置、待实测），同时设容量/数量/并发上限、LRU 淘汰、相同键 single-flight、引用计数或租约防止运行中删除、失败与取消清理、进程重启恢复或清理孤儿产物。只在完整生成并校验后原子发布；不得复用未完成窗口。窗口过大或资源紧张时允许直接聚合或受控排队，不能无限复制明细数据。对缓存命中率、淘汰、磁盘、内存、准备等待时间单独记录。

### 4.4 日级增量预聚合（P1，正确性独立验收）

优先验证可加指标：额度、输入输出及缓存 Token、符合口径的日志数量。平均响应时间存总和与有效样本数，错误率由正确分子分母计算，不累加日均值或日错误率。

唯一请求数、错误请求、重试成功/失败等不可直接跨日相加。对于任意时间和维度，需保留精确可合并的请求级状态及窗口边界语义（例如按维度关联请求标识、事件时间及必要状态），或者退回明细执行；不以近似 DISTINCT 代替精确对账。过滤维度不被聚合键完整覆盖时，同样回退。防止全维组合造成高基数爆炸，比较五维独立聚合、必要组合及请求级中间事实的体积与收益。

查询跨多个日期时，完整日优先读取合法的聚合数据，起止两个不完整日扫描精确明细（同日区间只处理一次）。合并时仍要处理跨日去重和报告截止时刻状态，不能单纯将边界明细与日计数相加。晚到数据和跨日重试需要修正受影响日期并版本化发布。保留完整事实查询作为对账与回退路径。

### 4.5 结果缓存、常用条件及页面策略（P0/P1）

结果缓存先于共享窗口查找，命中直接返回；未命中时按需聚合。同一完整排序结果可以服务其覆盖范围内的翻页及 Top N；稳定排序必须具有确定性的平局键。Token 模型明细仅按选中的结果项及原有口径加载。不要在首个 Tab 请求中强制算完五维。

生产阶段可在资源配额允许时后台预计算今天、昨天、近 7 天、近 30 天等常用条件，使用一致的快照版本、实际截止时刻和权限范围；自定义条件实时查询。预计算、缓存命中、共享窗口、首次冷查询要分别报告，不能以缓存结果替代冷查询验收。

## 5. 对照实验矩阵

| 实验 | 存储/计算模式 | 独立变量 |
| --- | --- | --- |
| A | 当前原生表及 JOIN+TEMP | 基线 |
| B | 显式时间排序原生表 | 时间聚簇；必要时测试 Row Group 大小 |
| C0 | 无分区 Parquet 直接查询 | 存储格式对照；与 C1/C2 同列、排序、压缩及行组设置 |
| C1 | 按天分区 Parquet | 文件级日期裁剪 |
| C2 | 按月分区 Parquet | 分区粒度 |
| D1 | 选优存储 + 宽事实 + TEMP | 移除在线请求事实 JOIN |
| D2 | D1 + 直接聚合 | 是否取消窗口物化 |
| E | 选优计算路径 + 跨请求窗口/结果缓存 | 真实交互、并发、复用收益 |
| F | 精确日级预聚合 + 边界明细/回退 | 长周期查询 |

A/B/C 先保持统计逻辑和请求事实路径一致；C0/C1/C2 固定 Parquet 参数。D 之后选用前阶段最优方案，不预定 Parquet 获胜。需要时保留 B 与 C1 的宽事实对照，避免 JOIN 模式变化导致排名反转。对比逐项收益及最终组合成本，不能仅报告优化后最快的一组。

## 6. 测试方法与记录

- 使用同一份原始快照、同一份维表和 PostgreSQL 基线 JSON，记录 SHA-256、时间范围、guard band、站点和规则版本。各实验输出独立目录，不覆盖基线。固定 DuckDB/Python 版本、CPU、内存、线程数、临时磁盘、存储介质、资源配额与测试参数。
- 查询矩阵：1/3/7/15/30 天、全部五维和 Token 模型明细；无筛选/单条件/多条件、时间边界、Top N/排序/分页。历史数据具备时扩展至 90/180 天；实际约 800 万级数据后，再测试 3000 万/1 亿行。合成数据单独标记，保持合理请求、维度基数、重试和时间偏斜，不混充生产实测。
- 对短窗分区收益，使用同一较长快照查询不同时间跨度；对全窗查询也测一次，避免误把扫描范围差异当成加速。
- 冷态、热态各至少 3 轮初筛，固定执行策略并记录每次结果；冷连接与操作系统冷页缓存分开描述。最终候选在可控环境充分重复（建议每场景至少 30 次，正式 P95 增加样本并报告数量），统计中位数、P95、范围，不用少数样本伪造稳定 P95。
- 并发 1/3/5/10 路，模拟首次打开一个 Tab→切换不同 Tab→切回→翻页/Top N→展开明细→改筛选→主动刷新，并加入同键并发、不同权限、数据版本更新、TTL 淘汰和中断恢复场景。
- 记录端到端墙钟时间、扫描行数/文件数、实际 Row Group 裁剪证据、JOIN、窗口准备、聚合与排序算子、峰值进程内存、临时磁盘峰值、溢写、CPU、导入/重建耗时、文件数和存储体积。若当前 DuckDB 版本无法直接提供某指标，标为未获取并记录替代观察。
- 使用 EXPLAIN ANALYZE 与 JSON profiling；多线程算子累计时间不能直接相加当作墙钟时间。单独做 profiling 和普通计时，避免 profiling 开销污染性能基线。参考 [DuckDB Profiling](https://duckdb.org/docs/stable/dev/profiling.html)。

产出 benchmark JSON、逐字段 reconcile 报告、执行计划/算子报告、资源观测、测试环境及复现命令、实验对比 Markdown；明确每项收益、回归、失败和选择理由。测试报告不包含凭据、真实敏感日志或其他敏感明细。

## 7. 数据正确性与验收门禁

- [ ] 五维全量业务主键与各字段逐项对账；Token 模型明细、稳定排序、分页/Top N 对账。
- [ ] 跨日、跨月、跨报告边界成功/失败、请求去重、多次重试、晚到事件、缺失 Request ID、跨站点同 ID。
- [ ] 业务时区、Unix 秒闭区间、自然日及 DST（适用时）、任意开始结束时间；无筛选及多条件。
- [ ] 额度与 Token 计数精确一致；浮点仅允许明确的既有容差；平均值及错误率分子分母一致。
- [ ] 分区方式、有序/无序、宽表/直接聚合、缓存命中与回退、预聚合与边界合并结果一致。
- [ ] 权限隔离、版本/规则变更、迟到日志修正、重复导入幂等、并发同键、失败清理与缓存资源上限。
- [ ] 原始快照及基线未被修改，可复现全部测试；无数据、凭据或生产配置进入 Git。

任何统计差异不得通过放宽容差、漏统计字段、近似去重或改变时间边界来掩盖。若发现 PostgreSQL 现行统计缺陷，单独记录证据与决策，不在性能实验中隐式修正规则。

## 8. 离线工具改造与实施顺序

保持现有 tools/ranking-lab CLI 和默认行为兼容，新增能力应通过显式参数或子命令开启；具体参数名待实施时确定。

| 顺序 | 优先级 | 工作内容与阶段产出 |
| --- | --- | --- |
| 1 | P0 | A 基线及 profiling，补齐算子、资源、可复现计时 |
| 2 | P0 | prepare/query 支持 B/C0/C1/C2，完成分区、有序存储和行组对照 |
| 3 | P0 | D1/D2 宽事实、取消临时表对照，逐字段对账 |
| 4 | P0 | E 跨连接请求序列、共享窗口与结果缓存、资源治理模拟 |
| 5 | P1 | F 精确日级预聚合、跨日/边界和回退对账 |
| 6 | 后续 | 根据数据决定生产存储、Go 集成和同步/页面方案 |

保留 snapshot → prepare → query → reconcile → benchmark 流程。建议增加 profile 与 compare 命令，或提供等价能力；按同一快照生成独立实验目录，支持显式 variant、threads、memory-limit、temp-directory，并验证实际限制。执行每阶段测试、对账、报告再进入下一阶段。未达到收益或资源约束的候选可以淘汰，不强制生产启用所有优化。

## 9. 性能目标

以下为拟定的生产页面端到端 P95 目标，不是承诺或当前离线实测结果；须在明确硬件、并发、数据量、快照新鲜度和冷/热状态后验收。

| 操作 | 建议目标 |
| --- | ---: |
| 当天排行 | ≤ 1 s |
| 近 7 天排行 | ≤ 2 s |
| 近 30 天排行 | ≤ 5 s |
| 相同条件切换 Tab | ≤ 1 s |
| 缓存覆盖的翻页/Top N | ≤ 500 ms |
| 结果缓存命中 | ≤ 200 ms |

第二阶段硬性验收：统计正确、实验可复现、量化每个方案收益及资源代价、给出存储和计算选择依据；若目标无法达到，列出瓶颈及下一轮建议，不伪造收益。生产目标需分别报告首次冷查询、常用条件预计算命中、共享窗口、结果缓存命中，并验证真实页面独立 HTTP 请求体验。

## 10. 后续生产接入（本轮不实施）

依据实验选优另行评审 Go 集成、历史数据初始化、增量水位（不能仅依赖事件时间）、幂等写入、迟到和跨日重试修正、分区压实、请求事实增量、权限/快照一致性、原子数据版本发布、故障重试与重建、运维状态和资源配额。明确分析服务写入权威及多实例部署方式；DuckDB 文件不能被多个独立写进程随意共享。建立 PG 基线回退和数据新鲜度监控。页面按需请求当前维度，携带经服务验证的查询会话/快照标识，不强制五维批量阻塞。

Redis 非本轮依赖；优先采用单一分析服务内的轻量缓存管理和受限磁盘存储。未来账单、消耗、渠道分析是否复用此基础设施需按其独立口径与一致性要求另行设计。

## 11. 决策与待验证事项

已同意将日期分区、时间有序存储、关联前置、跨请求复用及精确预聚合纳入第二阶段方案，不等同于确认具体实现或生产接入。日/月粒度、Row Group 大小、原生表/Parquet 取舍、宽表或直接聚合、缓存 TTL/容量、可合并聚合键均待实测。当前未独立取得测试机算子耗时及 PR #154 所在仓库；方案中的参考耗时与性能目标须区别于实际验收结论。

上述段落描述方案归档时点。当前离线工具实施状态和真实测试边界以第 12 节为准，生产链路仍未接入。

## 12. 本轮实施进度（离线工具）

更新时间：2026-11-26。实施仍限定在 `tools/ranking-lab`，没有生产链路、页面或同步任务改动。

| 阶段 | 离线工具状态 | 可复现产出 | 测试机验收状态 |
| --- | --- | --- | --- |
| A 基线与算子分析 | 已补充 `benchmark` 的逐轮中位数/P95、环境和 manifest 记录；新增 `profile` 输出 `EXPLAIN ANALYZE` 与 JSON profiling；D2 无模型明细时 profile 直接分析 wide-direct 路径；冷态明确为 connection-cold | `benchmark.json`、`profile.json`、`explain-analyze.txt` | 待真实数据执行 |
| B 时间有序原生表 | 已生成 `ranking_events_ordered`，并保留 A 作为基线 | `variants` manifest | 待测试机比较 storage/profiling |
| C0/C1/C2 分区对照 | 已生成无分区、按天、按月 Parquet，并在读取时使用 Hive 路径和时间分区谓词；manifest 补充每变体文件数、字节数、行数和可获取的 row-group 数 | `variants/c0`、`variants/c1`、`variants/c2` | 待验证文件数和 row-group 裁剪 |
| D1/D2 请求事实前置 | 已生成 `ranking_wide_events`，查询时在报告闭区间内动态判断 `first_success_at`，并保留 D1/D2 变体入口 | `benchmark --variants a,d1,d2` | 待逐字段对账和收益实测 |
| E 跨请求复用/结果缓存 | 已增加独立连接读取不可变窗口 Parquet、窗口键/结果键、TTL、容量淘汰、原子发布和实际使用的 single-flight 等待/发布路径；缓存窗口在 D2 下强制走已物化窗口，不再绕过缓存重新扫描宽表；`simulate` 默认按序列运行 | `simulate`、`cache-report.json` | 待并发、故障和权限版本场景 |
| F 精确日级预聚合 | 已保存可加指标和请求级状态表，完整自然日请求走日级候选，其余情况记录回退；`use_time` 保留 NULL 并以有效样本数计算平均值；对账器拒绝重复业务键 | `daily_additive`、`daily_request_states`、`fallback_reason` | 待跨日、边界、晚到事件和 PG 基线对账 |

当前结论只确认工具入口、报告机制和本地语义门禁已经补齐，不确认任何候选的性能优胜或生产可用性。真实数据测试必须在测试机安装 requirements 后执行完整命令，并把冷/热样本、扫描证据和逐字段对账报告回填本节。若当前业务基线与站点隔离的 request identity、重试字段命名或报告开始时间语义不一致，必须以 PostgreSQL 基线 JSON 为准单独记录规则版本，不允许静默变更统计口径。

本机验证（无测试机真实 PostgreSQL 数据）：`python3 -m py_compile tools/ranking-lab/ranking_lab.py` 通过；`cd tools/ranking-lab && python3 -m unittest -v test_ranking_lab.py` 共 6 项通过。另用 DuckDB 1.5.6 的小型合成快照运行了 prepare、A/B/C0/C1/C2/D1/D2/F 五维 query、逐字段 reconcile、simulate、benchmark、profile 和 compare smoke。该 smoke 只验证工具可执行性与候选结果一致性，不代表真实数据的扫描、分区裁剪或性能收益；测试机验收仍待执行。


### 字段口径补充

离线结果同时保留实验阶段的请求级细分字段，并提供与当前 Go `RankingItem`/`ModelDetail` 对应的 `retry_success_count`、`retry_failed_count`、`direct_error_count`。成功状态按报告起止闭区间判断，直接错误不计入重试计数。最终验收以同参数 PostgreSQL 基线逐字段对账为准。

真实镜像对账中出现的 `error_attempt_count`、`missing_id_error_count`、`retry_failed_request_count`、`retry_success_request_count`、`single_failure_request_count` 属于实验诊断字段，不是当前 Go `RankingItem`/`ModelDetail` 的正式业务输出。它们保留在结果 JSON 中，并在 `reconcile` 报告的 `diagnostic_differences` 中单独对账；正式 `difference_count` 只统计共同业务字段和 Token 模型明细。PG 基线可以保留这些诊断列，也可以省略，工具按固定诊断字段集合兼容两种形式。

五个维度统一按 `quota DESC` 加业务主键列 `ASC NULLS LAST` 排序：user=`user_id,username`，token=`token_id,token_name,username,group_name`，group=`group_name`，model=`model_name`，channel=`channel_id,channel_name`。该契约同时用于 SQL 的 LIMIT/OFFSET 和对账器的稳定顺序检查；对账器先规范化两侧顺序，规范化后仍有差异才进入 `ordering_difference_count`，旧基线的原始并列顺序差异记录在 `source_ordering_difference_count`，均不计入正式业务差异。

### 原始日志完整性（2026-11-26）

经与当前分支 `model.Log` 对照，`ranking_raw.parquet`/`ranking_log_details` 的每条消费或错误日志保留：`log_id`、`user_id`、`created_at`、`type`、`content`、`username`、`token_name`、`model_name`、`quota`、`prompt_tokens`、`completion_tokens`、`use_time`、`is_stream`、`channel_id`、`token_id`、`group_name`、`ip`、`request_id`、`upstream_request_id`、`other`、`usage_backfill_status`、`site`、`source_id`、`frt_ms`、`stream_error`。 `channel_name` 是渠道维表投影，`id_is_display_only` 是 API 展示字段，均不属于 `logs` 持久化列。

排行窄投影继续把 `cache_tokens`、`cache_creation_tokens`、`user_group_ratio`、`group_ratio` 从 `other` 提取为强类型列，`quota` 是系统内部计费单位，`original_quota` 按现有倍率规则派生。`other` 原文和所有未预先声明的费用/供应商字段始终保留，因此 `model_price`、各类计费 ratio、`usage_semantic`、上游模型名以及 `cache_creation_tokens_5m/1h` 等可以在 `ranking_log_details.other` 中复核。`manifest.json` 同时写入完整 `log_columns` 和排行 `ranking_columns`，若测试机源表缺列，快照阶段应失败并先处理 schema/migration，而不是静默填空。

## 13. Phase 3 决策：增量刷新、热数据和 Portal 前置验证

### 13.1 决策结论

本轮测试结果表明，跨天日志明细查询已经具备进入旁路分析服务的基础；后续不再继续围绕原始日志上的重复五次 `GROUP BY` 做无止境的低层 SQL 微优化。分类排行和统计卡片的下一阶段目标改为验证一个可持续刷新、可缓存、可对账的 OLAP 读模型。

正式采用以下方向：

1. PostgreSQL 只读增量同步到 DuckDB，刷新周期目标为 1～2 分钟；不按周期重算完整 30 天日志。
2. 使用 `(created_at, log_id)` 复合水位读取新增日志；跨站归档日志同时使用 `(site, source_id)` 幂等。
3. 由于日志可能发生用量回填或其他后写修正，增量同步必须重读可配置的修正窗口，不能只依赖创建时间水位。
4. 已结束自然日使用不可变日级汇总；当天使用热数据分区或热汇总；查询由封存日汇总、当天热汇总和受影响跨日请求状态合并得到。
5. 五个排行维度和统计卡片共用一套增量事实、请求状态和快照版本，不拆成互相独立的同步管道。
6. 结果缓存只预热固定高频查询（统计卡片 Bundle、1/7/30 天五维排行等）；缓存未命中时必须读取汇总层，不能退回扫描完整 30 天原始日志。
7. 刷新采用单写者、staging 构建、校验后原子发布；新版本失败时继续提供上一版本，查询不能读取半成品。
8. Portal 只面向 Analytics API 和 `snapshot_id`，页面展示数据截至时间、生成时间和刷新状态；不直接依赖 DuckDB 表结构。

### 13.2 Phase 3 离线验证范围

先在 `tools/ranking-lab` 内增加增量刷新模拟，不立即接入生产链路。实现可采用新增子命令或独立实验入口，但必须复用现有快照、派生字段、五维查询和对账器。

| 候选 | 验证内容 | 必须产出 |
| --- | --- | --- |
| G1 | 共享窗口或 `GROUPING SETS` 一次扫描生成五维结果，与现有逐维聚合比较 | 算子耗时、内存/临时文件、五维逐字段对账 |
| G2 | 请求事实前置、按排行维度的日级 rollup、跨日请求状态合并 | 增量结果与全量重建结果逐字段一致 |
| H1 | 1～2 分钟增量水位、修正窗口、幂等合并、热数据更新和 snapshot 原子发布 | 多轮刷新报告、刷新耗时、行数/水位/受影响请求记录 |
| H2 | 新快照发布后的固定查询预热、缓存失效、single-flight 和失败回退 | cache hit/miss、预热耗时、旧版本保留和失败清理报告 |
| H3 | 统计卡片 Bundle 与五维排行 Bundle 共用 snapshot 和窗口 | 同版本返回、冷/热查询耗时、权限和规则版本隔离证据 |

### 13.3 正确性门禁

每轮增量刷新必须与同一数据时点的全量重建比较，至少覆盖新增、重复导入、用量回填、跨日重试、缺失 Request ID、跨站同 Request ID 和晚到事件。五个维度及统计卡片逐字段对账，不允许以近似去重、放宽容差或简单相加每日 `request_count` 的方式掩盖差异。

重点要求：

- `quota`、Token、缓存 Token、错误尝试等可加指标的增量值正确；
- `request_count`、错误率、重试成功/失败和直接错误按请求身份精确合并；
- `use_time` 按 `sum/count` 保留 NULL 忽略语义；
- 跨日请求的新事件能够修正旧日期的结果；
- 刷新失败时旧 snapshot 仍可查询，新 snapshot 不得部分可见；
- 缓存键包含 snapshot、时间范围、筛选、权限和统计规则版本。

### 13.4 性能门禁

Phase 3 的主要验收对象从“单次全量排行耗时”转为“刷新和查询的组合体验”：

- 增量刷新 P95 应稳定低于刷新周期，并预留校验和缓存预热时间；
- 刷新期间读请求不被阻塞，旧版本可持续服务；
- 冷查询使用汇总层，不得重新扫描完整 30 天原始日志；
- 固定高频查询能够在发布后预热，结果缓存命中为毫秒级；
- 报告记录新增行数、修正行数、受影响请求数、刷新耗时、临时文件、缓存命中率和数据新鲜度。

### 13.5 实施顺序

G1/G2/H1/H2/H3 的离线验证和报告完成后，再进入旁路同步服务、Analytics API 与 Portal 页面设计实现。Portal 不先于增量事实和快照发布协议定型；但 API/页面的数据契约可以提前设计。Phase 2 的明细查询结果和 A～F 基线继续保留，作为后续增量方案的回归基线。

### 13.6 Phase 3 离线验证实现（2026-11-26）

已在 `tools/ranking-lab/phase3_incremental.py` 增加无外部依赖的确定性验证入口，并保持生产链路不变。该入口复用同一份事件事实和请求身份语义，覆盖：

- G1 单次共享窗口同时生成统计卡片和用户、Token、分组、模型、渠道五维结果，与五次独立扫描逐字段对账；
- G2 请求事实前置、UTC 自然日 additive rollup、`RequestState` 按 `(site, request_id)` 合并，跨日重试、缺失 request_id 和跨站同 ID 不相互污染；
- H1 `(created_at, log_id)` 复合水位、可配置修正窗口、按 `(site, source_id)` 幂等导入、用量回填、晚到事件、当天热数据、staging 校验和 snapshot 原子发布；
- H2 固定查询预热、快照变更后的缓存键隔离和旧版本失效、同键 single-flight owner/waiter、刷新失败时旧 snapshot 回退；
- H3 统计卡片 Bundle 和五维排行 Bundle 共用 snapshot/window，并隔离权限、授权版本和统计规则版本。

可复现命令：

```bash
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_incremental.py \
  --interval-seconds 120 --correction-window-seconds 300 \
  --output artifacts/ranking/30d/phase3/phase3-report.json
```

本机语义门禁为 `G1/G2/H1/H2/H3=PASS`；报告同时给出共享窗口与独立扫描、全量重建与日级 rollup 合并、刷新耗时和缓存 single-flight 的小型 fixture 计时。该计时不作为真实数据性能结论；测试机仍需用同一 PostgreSQL 快照执行 `ranking_lab.py` 的 profile/benchmark/reconcile，并回填扫描、临时文件、内存和逐字段基线证据。`phase3_incremental.py` 的输入可以替换为测试机 JSON/JSONL 事件导出，不能携带凭据或真实敏感日志进入 Git。

### 13.7 本轮验收结果（2026-11-26）

本轮离线验证已完成，当前结论仅适用于确定性夹具和用户提供的 JSON/JSONL 事件输入：

- `phase3_gg.py` 的 G1/G2 语义基线通过：共享窗口一次遍历五个 grouping set；日级 additive/request-state rollup 与同一范围事件级全量重建逐字段一致；非完整 UTC 自然日明确报告 `fallback-required`。
- `phase3_incremental.py` 的统一报告通过 `G1/G2/H1/H2/H3=PASS`。H1 4 轮刷新记录复合水位、修正窗口、重复导入、用量回填、晚到事件、当天热数据和受影响请求；故意失败的 staging 未替换旧 snapshot。
- H2 记录固定查询预热、snapshot 变更后的失效、同键 single-flight owner/waiter，以及刷新异常回退旧 snapshot。H3 证明统计卡片和五维排行在同一 snapshot/window 下生成，并把权限、授权版本和统计规则版本放入隔离键。
- `python3 -m unittest -v test_phase3_incremental.py test_phase3_h3.py test_phase3_gg.py test_ranking_lab.py test_phase3_real.py test_cli_wrappers.py`：30 项通过；`py_compile` 通过。默认命令会写出 `phase3-report.json/.md`，另有 G1/G2、H3、规模矩阵和多轮增量报告入口。

这些计时是小型内存夹具的墙钟记录，不是测试机性能结论。下一步仍需在测试机以同一 PostgreSQL 快照执行 `ranking_lab.py` 的真实 DuckDB profile、benchmark、reconcile，把 CPU/内存、临时文件、扫描/row-group 裁剪、P95 和真实基线逐字段结果回填；在该证据完成前，不进入生产旁路同步或在线 Portal 链路。

### 13.8 C/D 测试机规模矩阵与多轮镜像增量入口（2026-11-26）

为避免把 44,299 行、约一天的镜像结果误当成生产规模，新增
phase3_real.py。scale 只读取显式提供的 immutable snapshot，调用现有
ranking_lab.py benchmark，并采样子进程 RSS、CPU、Linux I/O、spill 目录和
DuckDB storage_info 的 row-group 数量。PG 五次独立查询的 timings、work_mem、
临时文件和计划必须作为测试机生成的只读 JSON 传入；缺少它们时报告为
pending，不计算速度倍数。

~~~bash
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_real.py matrix \
  --case 7d=artifacts/ranking/7d \
  --case 30d=artifacts/ranking/30d \
  --case 8m=artifacts/ranking/8m \
  --require 7d,30d,8m \
  --output artifacts/ranking/phase3-scale-matrix.json
~~~

矩阵会为每个实际快照生成独立 JSON/Markdown 报告；缺少标签或 manifest 时为
NOT_RUN，不能用合成数据填充。必须以同一 machine/window 对比 PostgreSQL
五次独立查询和 DuckDB 共享窗口 batch，比较项使用 PG 五条耗时总和；row-group
计数是 storage_info 证据，仍需结合 profile/EXPLAIN 解释扫描裁剪。资源报告至少
保留行数/SHA、线程和 memory limit、benchmark/profile 墙钟、峰值 RSS、CPU、I/O、
temp/spill 峰值、扫描 relation、累计扫描行数和 row-group 信息。

incremental 接受镜像 PostgreSQL 只读导出的多轮 JSON/JSONL，state 目录原子
保存 events.jsonl 与 state.json。每轮记录 source/candidate/actual-imported/
duplicate/changed/correction/late/affected-request、水位、hot data、刷新耗时、
RSS 和 state/temp 大小。interrupt-round 在 throw-away staging 上执行后丢弃，
fail-round 在发布前失败，二者都检查旧 snapshot 可继续查询；重启时复用 state
目录继续运行。每轮仍须和同一时间点全量 query/reconcile 逐字段一致。

~~~bash
PYTHONPATH=tools/ranking-lab python3 tools/ranking-lab/phase3_real.py incremental \
  --round artifacts/mirror/r1.jsonl --round artifacts/mirror/r2.jsonl \
  --round artifacts/mirror/r3.jsonl --round artifacts/mirror/r4.jsonl \
  --state-dir artifacts/ranking/phase3/incremental-state \
  --interval-seconds 120 --correction-window-seconds 300 \
  --output artifacts/ranking/phase3/incremental-report.json
~~~

该入口只验证测试机离线导出，不连接生产 PG、Redis、同步器或在线 API。它不会
凭空声称 7d/30d/8M 规模已完成；在三组实际快照、真实 PG 计划和多轮镜像同步
完成前，Phase 3 只能标为语义通过/规模与在线链路待验证。

### 13.9 真实镜像分享包复核（2026-11-26）

已复核生产测试镜像的脱敏分享包：只读 PostgreSQL 快照包含 44,299 条日志事件、
44,296 个请求事实，时间范围约一天。它不是全量约 800 万行，也没有运行在线同步器
端到端链路。修复后的对账器将五个诊断字段保留在结果 JSON、单独计数；正式业务
字段逐字段差异为 0，旧 PG 导出在渠道配额并列时的原始顺序差异进入
`source_ordering_difference_count`，按统一二级键规范化后的顺序差异为 0。

该分享包提供的证据为：G1 共享窗口约 510 ms、五次独立扫描约 1,186 ms，逐字段
一致；G2 全量重建约 570.6 ms、日级 rollup 合并约 346.8 ms，逐字段一致；H1
只运行一轮真实数据刷新，H2/H3 为离线模拟；DuckDB 原生五维 batch 约 109 ms
hot/133 ms connection-cold，按天 Parquet 约 119/121 ms。PG 计划显示每个维度
约 1.8～1.9 s，并在 4 MB `work_mem` 下出现临时排序/哈希落盘。上述数字只有
一天、单线程、各一次样本，cold 没有清空操作系统 page cache，不能换算为生产
提速倍数或完整验收结论。

因此当前结论是算法方向和离线语义门禁成立；7d、30d、接近 8M 行资源矩阵、多轮
真实镜像增量、同步进程中断/重启以及在线 Redis/API 仍是待验证项。在这些证据完成
前，不进入旁路同步服务、snapshot 发布服务或 Portal 生产接入。


## Analytics Site 正式设计（2026-11-27）

用户已确认旁路独立服务架构并追加完整日志迁移、Redis 必需、Parquet 主持久化、单 PG、Asia/Shanghai、可调同步周期与 1C1GiB/I/O 预算。正式决策与完整设计见 [Analytics Site 设计](design-analytics-site.md)。本文历史实验结论保持不变，未完成的真实规模、增量、低资源和权限验证仍是生产门禁。当前仅设计文档，不实施、不接入生产。
