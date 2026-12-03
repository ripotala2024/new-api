# Analytics Site 离线初始化与数据目录迁移

状态：隔离镜像测试实现，生产上线前须通过真实数据规模、资源及来源一致性验收。本手册不授权连接生产库或改变业务系统。预先准备一致性备份并在另一台机器恢复为静态 PG；分析站不需要业务停服。不要直接在仍写入的 PG 上使用不限速构建命令。备份的真实一致性时间必须有可靠记录，而非使用备份结束时间或最大日志时间猜测。

## 1. 数据目录与部署约定

- 容器内默认 `/data`（可执行程序的默认值；Compose 与 K8s 固定挂载）。
- 新 Compose 部署在 .env 设置 `ANALYTICS_HOST_DATA_DIR=/data/analytics-site`。示例为 ./data；未设置时仍使用旧 `analytics-data` 命名卷，以避免升级时误挂空目录。已有命名卷可显式设置 ANALYTICS_HOST_DATA_DIR=analytics-data；切换宿主路径前先迁移并验证，禁止把旧数据覆盖或删除。
- 目录由 UID/GID 65532 使用，需拥有读写权限。demo、mirror、不同来源的目录分开，Redis 使用独立命名空间。目录仅在 analytics-site 停止后替换。
- K8s 继续使用 PVC 挂载 /data。需要直接管理节点目录时，可在**新**测试命名空间采用 `deploy/k8s.local-storage.example.yaml`；先填写真实节点、容量及路径并创建目录，再创建 Local PV/PVC。将 StatefulSet 的 volumeClaimTemplates.storageClassName 设为 analytics-local，容量与预创建 PVC 一致；PVC 名称 data-analytics-site-0 必须与 StatefulSet 对应。已有 PVC 不原地改 storageClass；使用新卷验证后另行切换。Local PV 与节点绑定，不支持透明跨节点迁移。

## 2. 在独立机器构建目录

使用和目标服务相同版本的 analytics-site 镜像或 Linux 可执行文件。离线阶段不依赖 Redis、Portal、在线配置或在线 I/O pacer；源 PG 仍是只读事务、固定列投影、语句超时和每页字节预算。准备仅含备份库 DSN、稳定来源站 ID、可选日志文本开关的权限为 0600 的 `.env.backup`：

```dotenv
ANALYTICS_MIRROR_PG_DSN=postgres://<read-only-user>:<password>@<restored-backup-host>:5432/<db>
ANALYTICS_LOCAL_SITE=<stable-origin-site>
ANALYTICS_INCLUDE_LOG_TEXT=0
```

使用与目标实际线上配置一致的 ANALYTICS_LOCAL_SITE。时间支持 RFC3339 带时区偏移或北京时间日期/日期时间；区间左闭右开，最多 365 天。截止时间必须为备份已确认的一致性水位或更保守的时间，不能填未来时间。以下时间只是示例。

```bash
sudo install -d -m 0700 -o 65532 -g 65532 ./seed
docker run --rm --network host \
  --env-file .env.backup -v "$PWD/seed:/data" \
  analytics-site:mirror-test bootstrap build \
  --from '2026-10-01 00:00:00' \
  --to '2026-11-27 22:00:00' \
  --batch-size 10000 --memory-mb 4096 --threads 4 \
  --spill-mb 32768 --overlap-seconds 3600 \
  --ack=frozen-backup

docker run --rm -v "$PWD/seed:/data" \
  analytics-site:mirror-test bootstrap verify
```

默认每页最多 10000 行（仍受源端字节上限约束）、DuckDB 1024 MB、2 线程、spill 上限 8192 MB；可按独立机器资源调整。Docker 构建命令不沿用在线 1C1GiB 容器资源限制，须为离线内存及磁盘临时空间留足余量。按上海自然日及类别读取，每页写入 DuckDB 暂存表，再一次生成该日 Parquet 与精确排行状态；构建末尾校验跨日重复身份、文件行数和逐字段一致性，原子发布完整快照。目录不能已有数据，失败会留下 BOOTSTRAP_INCOMPLETE 标记，保留现场并使用新的空目录重建（不自动续跑，也不清除旧数据）。

完整目录应包含：

```text
seed/
  bootstrap.json             # 源、截止时间、分类行数、校验摘要、抽样身份
  MODE                       # mirror
  SOURCE_IDENTITY            # 绑定的源地址/数据库/站点哈希
  CURRENT                    # 已发布的快照标识
  manifests/
  immutable/                 # 日级明细与 rank-state Parquet
  spill/                     # 构建/查询临时目录，可空
  WRITER.lock                # 进程文件锁，停止时可随目录迁移
```

verify 仅验证尚未被在线同步推进的初始快照，检查文件摘要、清单与每类游标、行数。在线服务启动后继续使用快照管理的校验机制。输出的元数据不含 DSN/密码，但 Parquet 包含业务日志，按敏感内部数据管理。

## 3. 传输、来源交接与启动

将已停止构建程序的 seed 整体复制到目标机的**暂存目录**，用受控 SSH/对象存储传输，不向公网暴露。校验后再替换挂载目录；不要在运行中的 analytics-site 下 rsync 或覆盖 CURRENT。已有实例先停止 analytics-site（不是 New API/PG/Redis），保留旧目录作为回退副本，完成目录更名或修改 .env 的宿主路径。单独核对配置文件和汇率设置；构建包本身不含 Redis 缓存、Portal 密码或目标部署配置。K8s 使用停掉分析站实例后的卷填充流程，或在静态 Local PV 对应节点准备好数据目录。

在目标隔离环境的 deploy 目录配置 .env：`ANALYTICS_MODE=mirror`、`ANALYTICS_MIRROR_ACK=isolated-readonly`、目标只读 DSN、与备份一致的 LOCAL_SITE、独立 Redis 等，指定 `ANALYTICS_HOST_DATA_DIR`。示例：

```bash
docker compose --env-file .env.mirror stop analytics
# 此时才允许迁移/替换目录，保留原目录；检查 65532:65532 及权限。
docker compose --env-file .env.mirror run --rm --no-deps analytics bootstrap verify
docker compose --env-file .env.mirror run --rm --no-deps analytics bootstrap source-id
```

如果备份与目标 PG 的端点身份完全相同，可以直接启动。如果不同（常见的独立恢复库到目标库），默认拒绝启动。必须确认备份与目标是同一个逻辑数据源，核对备份来源和时间，并运行：

```bash
# OLD_ID 是 bootstrap verify 输出的 source_identity。
docker compose --env-file .env.mirror run --rm --no-deps analytics \
  bootstrap rebind --expected-source "$OLD_ID" --ack=same-source-lineage

docker compose --env-file .env.mirror run --rm --no-deps analytics bootstrap verify
docker compose --env-file .env.mirror up -d analytics
```

rebind 校验初始快照、稳定站点身份、原绑定身份、目标只读表权限和各非空类别首末事件的原生游标/身份哈希（绘图保留毫秒精度）；写入交接记录并原子更新 SOURCE_IDENTITY。只允许初始快照交接，不允许已推进数据目录重新指向另一个目标。不允许空数据包跨源重新绑定。抽样是额外保护，不是对整库来源的数学证明；操作者必须核对备份血缘，不能用无关但样本恰好相同的库，不能删除/手改 SOURCE_IDENTITY 绕过。目标库已清理锚点记录时交接会拒绝，须使用保留锚点的来源或重新构建。

## 4. 启动后追平

- 首次加载 CURRENT 和 manifests，验证文件摘要、规则版本和源身份，恢复四类各自的原生游标；不会按 ANALYTICS_INITIAL_DAYS 重新从头读取。
- 水位落后不足 1 小时每轮新增最多 500 行；1–6 小时最多 1000；6 小时以上最多 5000。每类仍受字节预算及在线应用层限速约束，不开启不限速导入。常态默认 120 秒，落后超过两轮周期或交接修正未结束，成功轮次后约 2 秒再触发。
- 启动后在截止时间前默认 1 小时至当前追平截止窗口进行持久化修正扫描，任务类使用 updated_at，其他类使用创建时间；逐页保留修正游标，全部完成才清除交接标记。旧历史调账、迟到数据、移日/删除及超过重叠窗口的修改仍受既有历史回扫范围和源稳定性假设限制，不能宣称任意历史修改已全量捕获。
- Redis 使用新命名空间或已有隔离命名空间，不复制缓存目录。系统设置「存储与初始化」及 /status 可核对数据根、磁盘容量、可用空间、活跃快照文件大小（60 秒采样，不含旧版本和临时文件）、handoff_pending 和 catchup_batch_size。
- 验收时检查数据覆盖截至接近当前时间、handoff_pending=false、四类清单和排行统计逐字段对账、无持续同步错误。运行时间取决于积压量、PG 查询和本地写入能力；本实现尚未通过真实生产规模压力验证。

若出现错误，停止 analytics-site，恢复保存的旧目录并确认其 SOURCE_IDENTITY 与目标一致后重启；不恢复/修改业务数据库。不自动清理旧目录。


## 5. 从普通备份恢复后的限速快速追平

完整 COS / 本地归档恢复和同逻辑来源交接见 [backup.md](backup.md)。启用已准备目录前，可设置 ANALYTICS_START_PAUSED=1（Compose 已透传；K8s 手动添加 env），启动 Portal 后选择「数据源与同步 → 历史批量导入 → 限速快速追平」。若不设置，默认继续已有常规自动追赶。不要给生产分析站挂载未准备目录。

快速追平使用当前已发布 DataAsOf 自动向前重叠 1 小时（不早于覆盖起点），冻结当前时刻减 2 秒为目标，单任务最多 365 天。复用四类数据的原生分页、持久化断点、资源校验和单 writer。默认每批 5000 行、4 MB/s，Portal 可调整到 1–16 MB/s 与 1–10000 行；源页仍受 4 MB 和 PG 只读/超时约束。PG 页的原始字节与明细写入估算都计入应用层节流，已有可选操作数预算保留；不是对 PG 查询成本或 DuckDB native 读写的硬限制。宿主 I/O 硬限速、容器 CPU/内存限制和磁盘预留仍须配置并实测。维护引擎预算使用已有规则（可通过 API 显式设置），扫描期间不重复重建预聚合，结束后仅补建缺失日期，再原子发布覆盖水位。重建阶段仍可能产生实际 I/O 峰值。

任务开始前暂停常规同步并等待写入结束；业务是否可以持续运行，须根据隔离镜像压测及资源余量决定。任务结束前不能将未完整扫描的范围标记为已覆盖；已有检查点保留类型、范围、限速、资源预算、自动恢复选项。停止、失败、服务重启后从「限速快速追平」恢复；不可将该断点当成不限速历史任务，也不能直接跳过断点恢复普通同步。成功发布后按选项自动恢复常规同步（默认）并立即触发，继续追赶任务期间产生的数据、完成剩余类别的 handoff 修正扫描。任务类别在追平任务中单独完成 updated_at 扫描并发布连续修正游标，其他类别的交接标记仍保留。未设置自动恢复时由管理员手动恢复。应用层不限速的旧历史批量导入保持原语义，仅用于维护窗口。

可使用管理员 API POST /api/analytics/v1/admin/catchup/start，body 示例：

```json
{"batch_size":5000,"io_bytes_per_second":4000000,"auto_resume":true}
```

已有追平断点提交 resume_id，省略配置则继承已保存批次、限速、预算及自动恢复选项。停止复用 /admin/bulk-import/stop。任务进度复用 /status 的 sync.bulk_import（新增 catchup、io_bytes_per_second、auto_resume 字段）。不预先对 PG 做无界 count，不显示虚构的剩余时间；按已提交行数、类别、当前游标与实际批次速度评估。验证 coverage、handoff_pending、原始 ID 完整性及真实账期对账后，才允许独立人工审批切流。


### 追平的旧任务状态及暂停并发保护

追平先扫描四类提交/创建时间窗口，再使用任务表的 updated_at 做独立分页，起点取追平重叠起点、上一修正游标和待完成交接起点的最早值（不早于已覆盖起点）；没有修正游标或交接起点的旧快照保守从覆盖起点补扫。沿用原生 (updated_at,id) 游标、只读 PG、同一批次及限速资源预算。独立游标和阶段完成标记随每批数据写入不可变清单，旧版未完成追平断点在续跑时初始化此阶段。扫描到冻结截止前不发布新的总体水位；修正数据写回原提交日，不把更新时间当作提交时间。最终才发布 task.repair=(截止时间,0)，清除本次已经覆盖的任务交接标记；常规同步下一修正窗口取上一修正游标和近期重叠的较早者，避免维护停机及长修正批次之间的时间空洞。超过原有已知修正游标之前的历史漏更新无法凭空认证，仍需对账或针对性补扫。

追平期间若已启用 auto_resume，/admin/sync 的 pause 返回 HTTP 409 CATCHUP_AUTO_RESUME_ACTIVE，不会假报暂停成功。已禁用 auto_resume 的追平仍允许幂等暂停。要改为完成后保持暂停，先停止追平，从持久化断点续跑时显式提交 auto_resume=false；或等待追平完成再暂停。准入判断和最终状态更新使用同一 Syncer.mu。原不限速历史导入的行为保持不变。


补充边界保护：已有覆盖区间的普通同步独立推进 task.updated_at 修正页，即使 task.submit_time 新增页尚未耗尽；其他类别与首次初始化不改变既有修正准入规则。完成旧冻结修正窗口后，如果游标仍落后已发布覆盖水位，继续以原有短间隔、有界预算扫描，而不是等完整同步周期。停止追平请求与最终发布使用同一终态锁协调：若 CURRENT 已成功提交、但停止/取消已发生，数据工作仍报告成功，实际 auto_resume=false 且普通同步保持暂停；未发布成功则仍报告停止/失败并保留断点。
