# log-site 运维手册

多区域站消费日志中心化管道的部署顺序、三条铁律、故障处置与对账告警阈值。
配合 `log-site/README.md`（架构说明）与 `log-site/deploy/vector/README.md`（Vector 采集细节）阅读。

## 三条铁律

以下三条是本管道正确性的前提，任何变更、排障、临时脚本都不得违反。

### 铁律 1：Vector `replicas` 恒为 1

`log-site/deploy/vector/41_vector-deployment.yaml` 中 Vector Deployment 的 `replicas` 必须恒为
`1`，`strategy.type` 必须为 `Recreate`（禁止滚动更新导致新旧两个实例并存）。

原因：`poll_logs.sh` 每轮从中心 CH 反推游标再拉本地 PG 增量，游标反推是"读时点查询"而非分布式锁。
若同一站点存在两个 Vector 实例并发运行，两者会在同一轮各自查到相同的游标、并发拉取并写入重叠区间
的数据，虽然中心表的去重键最终会把重复行收敛掉，但会放大瞬时写入量与 CH 合并压力，且在合并完成
前的窗口期内对账/月度聚合可能短暂虚高。任何原因需要扩容或做蓝绿部署，都必须先确认旧实例已完全
停止（`kubectl get pods` 确认 Terminating 结束）才能启动新实例，不能并存。

### 铁律 2：中心表查询/关联严禁用 `id` 单列

`consume_log` 表的 `id` 字段是各业务站本地 `logs.id` 的自增值，**三站各自独立自增，跨站会重复**
（例如 zy-cn 站的 `id=100` 与 lm 站的 `id=100` 是完全不同的两条日志）。

- 任何 SQL 的 `WHERE`、`JOIN ON`、`GROUP BY` 只要涉及跨站场景，都必须带 `site` 条件/列，不得单独
  用 `id` 做定位、关联或去重。
- 游标反推 SQL（`poll_logs.sh` 中的 `SELECT ifNull(max(id),0) FROM logs.consume_log WHERE
  site='${SITE_NAME}'`）已带 `site` 过滤，新增运维脚本或看板查询必须遵循同一模式。
- 中心表的去重键 `ORDER BY (site, created_at, request_id)` 同样以 `site` 打头，这不是随意选择，
  而是跨站 `id` 不可信这一事实在表结构层面的直接体现。

违反此条最典型的后果：漏读（游标查询漏了 `site` 条件，拿到别站更大的 `id` 当游标，导致本站还没
入库的行被当成"已入库"而跳过）或误报重复/误报对账差异。

### 铁律 3：游标由 CH 按站反推，重建 CH 会导致该站从头重拉

Vector 不维护本地 checkpoint 文件，游标完全来自"中心 CH 当前已确认写入该站的最大 `id`"这一时点
查询结果。这带来两个直接后果：

1. **正常运行时**：Vector/Pod 崩溃重启不会漏读，因为游标永远回退到 CH 已确认的位置，不依赖本地
   状态存活。
2. **重建 CH 表 / 清空某站在 CH 中的数据后**：该站游标会归零（查询不到该站数据，`ifNull` 回退到
   `0`），下一轮 Vector 会把该站本地 PG 的 `logs` 表**从头全量重拉**。这是安全的（中心表去重键
   兜底，重拉不会造成重复计费），但对数据量大的站点会显著耗时，且重拉期间该站的对账/月度聚合会
   出现短暂的"数据量陡增"现象（这是补数据，不是异常）。

**操作前必须评估数据量**：如果确实需要重建 CH（例如 DDL 结构性变更且不方便迁移），应提前估算各
站本地 `logs` 表行数与网络带宽（尤其两个北京站经公网出境的场景），必要时分批/错峰重建，并提前
通知业务方对账口径会有一次性大波动。

## 部署顺序

严格按以下顺序部署，每一步等待就绪后才能进入下一步：

1. **namespace**：`kubectl apply -f log-site/deploy/k8s/00_namespace.yaml`
2. **ClickHouse StatefulSet + Service**：
   `kubectl apply -f log-site/deploy/k8s/10_clickhouse-statefulset.yaml -f log-site/deploy/k8s/11_clickhouse-service.yaml`
   等待 Pod Ready：`kubectl -n log-site get pods -l app=clickhouse -w`
3. **init Job**（建表，DDL 幂等，可重复执行；设计修订 v2：无物化视图，只建 `consume_log` 与
   `consume_log_monthly` 两张表）：
   `kubectl apply -f log-site/deploy/k8s/20_ddl-configmap.yaml -f log-site/deploy/k8s/21_init-job.yaml`
   等待 Complete：`kubectl -n log-site wait --for=condition=complete job/ch-init --timeout=120s`
4. **Metabase**：
   `kubectl apply -f log-site/deploy/k8s/30_metabase-pg.yaml -f log-site/deploy/k8s/31_metabase.yaml`
   （用于出账单报表与日志量看板，人工在 UI 里配置数据源，见未决事项）
5. **月度回填 CronJob**：
   `kubectl apply -f log-site/deploy/k8s/50_backfill-cronjob.yaml`
   该 CronJob 每小时执行一次 `backfill_monthly.sql`（`TRUNCATE` + 从 `consume_log FINAL` 去重
   明细重算），是 `consume_log_monthly` 的**唯一**写入路径。
6. **各站 Vector**：无物化视图，Vector 启动**没有前置依赖**（不需要等任何表结构以外的东西建好），
   在第 3 步 init Job Complete 之后即可启动：每站先创建该站专属的 `vector-secret`（含
   `LOCAL_PG_DSN`、`CENTRAL_CH_ENDPOINT`，不入库不硬编码），再
   `kubectl apply -f log-site/deploy/vector/40_vector-configmap.yaml -f log-site/deploy/vector/41_vector-deployment.yaml`，
   并将 `SITE_NAME` 改为对应站点值（`zy-cn` / `zy-intl` / `lm`）。

## 故障处置

### 跨境断网

两个北京站（zy-cn、lm）经公网出境到新加坡中心，网络更容易出现瞬断或长时间不通。

- **现象**：Vector 日志出现连接中心 CH 失败的报错，或 `poll_logs.sh` 反推游标的 `curl` 超时
  （脚本内 `--max-time 10`，超时会 `exit 0` 跳过本轮，下周期重试，不会崩溃）。
- **自动恢复**：Vector 的 `sinks.central_ch` 配置了磁盘缓冲（`buffer.max_size = 268435488`，约
  256 MiB），断网期间已从 PG 读出但未成功写入 CH 的事件会暂存在磁盘缓冲里，网络恢复后自动补发，
  不会丢失、也不需要人工重放。
- **检查缓冲使用率**：
  ```bash
  kubectl -n log-site exec deploy/vector -- du -sh /var/lib/vector
  # 或直接看 PVC 容量占用
  kubectl -n log-site exec deploy/vector -- df -h /var/lib/vector
  ```
  若使用率持续接近 5Gi（`vector-data` PVC 容量）且断网时间已超过预估恢复窗口，需要人工介入
  （扩容 PVC 或确认网络何时恢复），避免磁盘缓冲写满导致 Vector 丢弃事件。
- **恢复后验证**：待网络恢复、缓冲清空后，用 `reconcile.sql` 比对该站近几日的 `ch_rows` 与
  业务站本地 PG 的 `pg_rows`，确认补发已追平（见下文对账告警阈值）。

### 中心重建

需要重建中心 CH（例如硬件故障需要迁移、或 DDL 结构性变更）时：

1. 参照铁律 3，评估各站本地 `logs` 表数据量与出境带宽，必要时分批/错峰操作。
2. 重新执行部署顺序第 2~3 步（StatefulSet + init Job），确认 DDL 幂等 apply 成功；重新
   apply 第 5 步的 backfill CronJob（namespace 重建会连带清空原 CronJob 对象）。
3. 不需要对各业务站做任何操作——`poll_logs.sh` 的游标反推机制会自动发现该站在新 CH 中游标为
   `0`，从本地 PG 的 `logs` 表 `id > 0`（即全量）重新扫描回灌。
4. 全量重扫期间用 `reconcile.sql` 持续观察该站 `ch_rows` 增长速度，评估预计追平时间；重扫本身
   是幂等的（中心表去重键兜底），中途重启 Vector 不会造成数据错乱。**重扫完成确认追平后**，
   手动执行一次 `backfill_monthly.sql` 重建月度表，不要只等下一次 CronJob 周期（见下文"月度表
   口径说明"）。

### 月度表口径说明：`consume_log_monthly` 非实时表，以最近一次 backfill 为准

**设计修订 v2（弃用物化视图）**：早期设计曾用同步物化视图 `consume_log_mv` 实时聚合到
`consume_log_monthly`，但已在 `e2e-verify.sh` 中实测证实该设计有硬伤——同步物化视图在每次
`INSERT` 触发时只对"本次写入的原始 block"聚合，不等待 `consume_log`（`ReplacingMergeTree`）
后台合并去重，而聚合 grain `(month, site, user_id, model_name, group)` 不含 `request_id`，
无法对重投去重。采集链是设计上允许的"至少一次投递"，只要出现批内重复或 Vector 崩溃/网络异常
导致的重放，月度金额就会**永久虚高且不会随后台合并自动修正**。因此已删除该物化视图，
`consume_log_monthly` 改为**纯 backfill 驱动**：

- **`consume_log_monthly` 表没有任何实时写入路径**，唯一写入者是
  `log-site/scripts/backfill_monthly.sql`（`TRUNCATE` + 从 `consume_log FINAL` 去重明细全量
  重算），由 `log-site/deploy/k8s/50_backfill-cronjob.yaml` 的 CronJob 每小时定时触发
  （`concurrencyPolicy: Forbid`，避免两次重算并发读到中间状态）。
- **月度表数据不是实时的**：任意时刻查询 `consume_log_monthly` 看到的是"最近一次 CronJob
  执行完成时刻"的重算结果，数据延迟上限 = CronJob 调度周期（默认 1 小时）。Metabase 月度看板
  同理受此延迟约束。
- **手动兜底**：月度账单等需要精确金额、又不想等下一次 CronJob 周期的场合，可手动执行一次：
  ```bash
  clickhouse-client --host <ch-host> --database logs --multiquery < log-site/scripts/backfill_monthly.sql
  ```
  该脚本天然幂等（`TRUNCATE` + 全量重算而非累加 `INSERT`），任何时候重复执行都会得到与当前
  明细一致的确定性结果，不存在"跑多次会叠加"的顾虑。执行期间应避免同时查询
  `consume_log_monthly`（例如暂停对应 Metabase 看板刷新），避免读到清空后尚未重算完成的中间
  状态；大数据量场景建议在低峰期操作。
- **中心 CH 重建后**：待各站全量重扫回灌完成，务必手动跑一次 `backfill_monthly.sql`
  重建月度表（见上文"中心重建"章节第 4 步），不要只等下一次 CronJob 周期，避免看板长时间空数据。
- **非原子性兜底**：`backfill_monthly.sql` 的 `TRUNCATE` 与随后的 `INSERT` 不是原子操作，若
  ClickHouse 恰好在两者之间崩溃或被杀，月度表会停留在"已清空、未重算"的空状态，要等下一次
  CronJob 周期才会自动补回。发现月度表异常空（例如看板突然清零但明细表数据正常）时，可手动立即
  重跑一次 `backfill_monthly.sql` 自愈，无需等待下一次调度。

## 对账告警阈值

`reconcile.sql` 按站按日比对中心 CH `count()`（`ch_rows`）与业务站本地 PG `count(*)`（`pg_rows`）：

- **差值 > 0 但持续收敛（例如每次比对间隔内差值递减）**：属于 Vector `scan_interval` 在途正常
  延迟，不告警。
- **差值持续 > 0 且超过 2 个 `scan_interval` 周期不收敛**：触发告警，按下列顺序排查：
  1. 该站 Vector Pod 是否存活、`replicas` 是否仍为 1（铁律 1）。
  2. 该站是否处于跨境断网（见上文"跨境断网"章节，检查磁盘缓冲使用率）。
  3. 游标反推 SQL 是否被误改动过（是否仍带 `WHERE site='${SITE_NAME}'`，铁律 2）。
- **`ch_rows > pg_rows`**：立即视为异常告警（不存在正常场景下中心行数会多于业务站本地行数），
  排查方向为对账 SQL 或看板是否误省略了 `site` 条件导致跨站重复计入。

## 未决/交接事项

同 `.superpowers/sdd/task-8-brief.md` 中"未决/交接事项"章节：数据出境合规口径需业务方确认；
镜像版本占位需在实际部署时锁定具体 patch 版本；Metabase 数据源与看板需人工在 UI 配置；
未来规模上升的升级路径（Vector→CDC、CH 单实例→集群、init Job→Operator）已在设计文档记录，
本手册不覆盖。
