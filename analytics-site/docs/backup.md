# Analytics 数据目录备份

analytics-site 的备份对象是 `ANALYTICS_DATA_DIR` 中已经发布的快照，不是目录的盲目复制。一次备份包含选定快照的 `manifests/<snapshot-id>.json`、`CURRENT`（恢复时指向选定快照）、manifest 引用的 `immutable/*.parquet`，以及存在的白名单元数据：`settings.json`、`currency.json`、`sync-runs.json`、`MODE`、`SOURCE_IDENTITY`、`bootstrap.json`、`bootstrap-binding.json`。`spill/`、`exports/`、Redis、临时 candidate 目录、未被 manifest 引用的 orphan 文件和任何凭据不会上传。

归档格式是 `tar.gz`。归档第一项为 `backup-manifest.json`，记录格式版本、backup id、snapshot id、每个条目的路径、字节数和 SHA-256。文件写完后会重新计算归档 SHA-256；本地目标使用临时文件和原子 rename。服务只在固定 manifest 清单时使用写门禁，上传过程不会长时间阻塞正常同步；immutable 文件发布后不会被覆盖。

## 配置

默认关闭备份。运行服务或单独执行 CLI 时设置以下环境变量：

```bash
# none（默认）、local 或 s3
ANALYTICS_BACKUP_TARGET=local
ANALYTICS_BACKUP_LOCAL_DIR=/backup/analytics-site

# S3-compatible：AWS S3、阿里云 OSS 的 S3 endpoint、MinIO 均可
ANALYTICS_BACKUP_TARGET=s3
ANALYTICS_BACKUP_S3_ENDPOINT=https://minio.example.com
ANALYTICS_BACKUP_S3_BUCKET=analytics-backup
ANALYTICS_BACKUP_S3_PREFIX=analytics-site
ANALYTICS_BACKUP_S3_REGION=us-east-1
ANALYTICS_BACKUP_S3_ACCESS_KEY=...
ANALYTICS_BACKUP_S3_SECRET_KEY=...
# 临时凭据可选
ANALYTICS_BACKUP_S3_SESSION_TOKEN=...
# 默认 true；MinIO、内网网关和部分 OSS endpoint 建议保持 true
ANALYTICS_BACKUP_S3_PATH_STYLE=true
```

S3 上传使用 AWS Signature V4 的单对象 PUT。单对象超过 5 GiB 会被拒绝并保留数据目录不变；需要更大对象时应先配置 multipart 网关或把快照拆分后再扩展实现。TLS 默认由 endpoint 的 `https` 决定，生产环境不要把 secret 写入 settings、备份记录、日志或仓库。

## CLI

CLI 不需要 Redis 或 PG。创建备份需要在分析站停止时对数据目录获取独占写锁；归档校验可以单独对只读归档执行：

```bash
# 按环境变量配置备份最新快照
analytics-site backup create --snapshot latest

# 备份历史快照
analytics-site backup --snapshot mirror-0000000000000000001

# 只校验归档，不解压和修改数据目录
analytics-site backup verify --archive /backup/analytics-site/analytics-site-*.tar.gz
```

CLI 使用 `ANALYTICS_DATA_DIR`，未设置时为 `/data`。历史快照必须仍然在 `Store` 的已知版本链上；服务端会先验证它的 manifest 和 parquet checksum。

## 管理 API

备份管理 API 仅对独立分析站管理员会话开放；写操作需要 `X-Analytics-Action: 1`。

| 方法与路径（前缀 `/api/analytics/v1`） | 结果 |
| --- | --- |
| `POST /admin/backup/task` | 以 `{"snapshot_id":"latest","format":"objects"}` 提交。`format` 也可为 `archive`（默认）。返回 `202` 和任务 `id`，不等待 I/O。 |
| `GET /admin/backup/task` | 返回 `active`（当前占用操作及开始时间）和 `task`（正在运行或最近一次后台备份）；无内容时对应字段为 `null`。 |
| `POST /admin/backup/task/{id}/cancel` | 发布前请求取消，返回 `202`；清理完成前仍占用入口。发布期间返回 `409 BACKUP_TASK_PUBLISHING`。 |
| `POST /admin/backup/task/{id}/retry` | 针对最近一次失败或已取消的任务，按原快照和备份方式生成新任务。快照变化时返回 `409 BACKUP_SNAPSHOT_CHANGED`，不自动换成最新快照。 |

启动发生互斥冲突时返回 `409 BACKUP_BUSY` 及 `active`。任务状态为 `running`、`canceling`、`canceled`、`failed` 或 `success`；`started`、`updated` 和可选 `finished` 使用 Unix 秒。状态由当前服务进程维护，浏览器关闭不影响任务；服务重启不保留任务状态，也不自动重跑。成功记录仍由本地备份历史单独保存。

`POST /admin/backup` 保留旧同步行为。调用方须等待上传和校验完成，长任务建议使用后台接口：

```bash
curl --fail-with-body --max-time 0 -b "$ANALYTICS_COOKIE_FILE" \
  -H 'X-Analytics-Action: 1' -H 'Content-Type: application/json' \
  -X POST http://127.0.0.1:3004/api/analytics/v1/admin/backup \
  -d '{"snapshot_id":"latest"}'

curl --fail-with-body -b "$ANALYTICS_COOKIE_FILE" \
  http://127.0.0.1:3004/api/analytics/v1/backups
```

响应只返回 backup id、snapshot id、目标、对象 key/本地路径、字节数和 SHA-256，不返回 endpoint、access key、secret、Redis URL 或 DSN。服务在 `GET /api/analytics/v1/status` 的 `backup` 字段中显示当前目标和最近一次成功记录。

## 恢复边界

当前提供了无副作用的 `backup verify`。恢复操作应先在新的空目录中校验归档，再解压并运行现有的 snapshot 校验；不要覆盖正在运行的 `/data`，不要把 `WRITER.lock` 或归档临时文件复制进去。验证失败时保留原目录和归档，另选目录重试。

## Portal 备份管理页面

登录管理员可在 Analytics Portal 的“备份管理”页面执行两类操作：

- 点击「立即备份」提交最新已发布快照。进入「备份任务」可看当前占用操作、任务编号、开始和更新时间、当前阶段、文件数、百分比及失败原因。刷新或重新打开页面后仍可查看。归档模式依次显示摘要、打包、校验和发布；对象模式的计数见 [OSS 内网备份](backup-oss.md)。
- 备份可在发布前取消；取消或失败后可重试原快照。原快照已不再是当前快照时，可另行发起最新快照的备份。成功后，备份记录显示文件数、大小及 SHA-256。
- 选择一个 `.tar.gz`/ `.tgz` 归档上传，页面会调用 `POST /api/analytics/v1/admin/backup/verify` 做流式大小限制、归档结构、manifest 和条目 SHA-256 校验，并展示校验后的快照与文件清单。

上传校验不会覆盖在线数据目录，也不会自动切换当前快照。验证通过后如需恢复，应按上面的恢复边界在新的空目录中解压、校验并完成切换；当前页面不提供原地覆盖恢复。


## 并发、空间与一致性保护

同步及后台备份与网页归档校验、恢复操作、PG 维护共享单任务门禁；备份入口遇到并发操作直接返回 BACKUP_BUSY，不排队堆积大请求。网页上传直接流式校验，不再将上传文件暂存到 /data；压缩输入最多5 GiB、展开数据（含 tar 结构）最多32 GiB，索引/单个元数据文件最多8 MiB，条目最多50000，上传/校验时限30分钟，拒绝附加 gzip 成员、尾部非零数据、非法路径和非普通文件。gzip 校验须完整读到 CRC/trailer。备份生成有独立的总暂存预算 `ANALYTICS_BACKUP_STAGING_MAX_MB`（MiB，默认5120、1–5120），计算残留暂存文件占用，不自动清理未知文件。每次写入检查可用磁盘并保留至少1 GiB且不少于512 MiB加日常/活跃DuckDB spill预算的空间；在线批量导入期间还考虑其独立spill预算。磁盘不可观测时拒绝写入。本地备份直接在目标目录生成临时文件并原子更名，避免暂存和最终备份的双份复制；S3在专用暂存目录生成，上传完成后清理。不要将暂存配置为数据根。其他进程仍可能同时占用磁盘，这不是文件系统硬配额。

生成前核对内存固定的快照与磁盘中的原快照清单，所有归档明细的路径/摘要须与原清单一致；生成后再次完整流式校验再发布到本地/S3。独立校验同时验证归档索引、实际文件摘要、CURRENT、内嵌原快照清单的ID/版本/文件集合及原始摘要；拒绝少文件、额外文件、重复路径或重新计算外层索引后掩盖原快照文件损坏的归档。页面显示「归档与原清单一致」，API 明确 restore_ready=false。校验未证明来源真实性（不是数字签名）、Parquet 内容业务对账、目标 PG 来源一致性及实际启动恢复，不能当作恢复验收。历史快照可能没有目标所需的部署元数据，恢复仍须在独立目录验证。


## 迁移恢复（COS / S3 或本地）

新的「恢复数据仓库」面板可以用目标机配置的 Bucket、Prefix、AK/SK 直接分页读取云端备份，连接测试即一次受限 ListObjects 请求，不需要本机已有备份记录。仅接受本服务生成的对象路径。COS 采用 virtual-hosted style（例如 endpoint=https://cos.ap-guangzhou.myqcloud.com，bucket=名称-APPID，region=ap-guangzhou，path_style=false）；需实际在目标地域验证签名、ListBucket、GetObject、PutObject 权限，不自动创建或删除 Bucket。不需要两个环境共享同一密钥，可分别使用仅写、仅读权限。凭据仅使用部署环境变量或 Secret。

在目标 Portal 暂停同步并完成现有断点，选择云端备份直接恢复，或选择本地归档上传恢复。云端任务独立于浏览器连接，复用后台任务进度/取消；流式下载与解包同时完成，之后验证目录。失败或取消只清理本次创建的暂存目录。崩溃留下的 incomplete 目录不允许启动，不自动清理其他目录。每个对象压缩 5 GiB、展开 32 GiB、目录条目数及磁盘保留保护不变；本版未引入大文件 multipart 或下载续传。对象修改时间不等于数据水位。

离线 CLI 也可完成同一过程（不需要 Redis）：

```bash
analytics-site backup list
analytics-site backup restore --object 'analytics-site/snapshots/<snapshot>/<archive>.tar.gz' --destination /data/.restore-staging/restore-new
# 或 backup restore --archive /backup/analytics-site/example.tar.gz --destination /data/.restore-staging/restore-new
```

目标目录必须不存在，父目录须提前创建且具备磁盘空间。仅允许具有 MODE=mirror、SOURCE_IDENTITY、完整覆盖游标且无历史导入断点的备份作为恢复源。使用最新快照的备份；历史归档可能缺少必要元数据。恢复校验通过后保留 RESTORE_PENDING 标记，不能直接启动。忽略归档中的 settings.json 和 sync-runs.json，使用目标部署的资源配置；汇率等业务元数据保留。

可直接在 Portal 选定完整暂存目录，勾选明确的同源血缘确认并点击「校验来源并准备启用」。后台任务独占分析站的写入及计算门禁，使用目标已配置的只读 PG；仍不激活目录。也可停止 analytics-site（无需停止 New API/PG），使用目标只读 PG DSN、稳定站点 ID 及目标资源参数执行：

```bash
analytics-site backup prepare --data-dir /data/.restore-staging/restore-new \
  --expected-source '<restore 输出的 source_identity>' --ack=same-source-lineage \
  --overlap-seconds 3600
```

相同 PG 绑定直接保留游标；不同连接地址需核对原备份血缘并抽样验证每个非空日志类别首末事件（目标物理 ID、时间、site/source_id，common 的规范化请求 ID）。跨源至少要有 common 锚点；抽样失败或源已删除锚点不得绕过。此动作不会写 PG，只发布新元数据快照、保留原生游标、设置重叠修正窗口并记录来源交接。标记在全部成功后移除；中途失败保留标记，必要时从原归档重新暂存，严禁手工删除标记。校验不是全量源数据对账。

Compose 保持宿主挂载不变，设置 ANALYTICS_CONTAINER_DATA_DIR=/data/.restore-staging/restore-new（默认 /data），停止并重新创建 analytics 容器即可加载已准备目录。K8s 保持 PVC 不变，显式修改 ANALYTICS_DATA_DIR 到该子目录并重启分析站。旧目录原样保留；回退时停止 analytics-site，恢复原数据目录配置。切换前必须确认目标使用独立 Redis 命名空间、资源预算、旧接口及账单对账，并检查目标快照与追平水位。备份恢复不自动修改 Nginx、不授权生产切流。


### 受控启用及回退

Compose 与 K8s 示例默认将 ANALYTICS_RESTORE_CONTROL_DIR 设为 /data（稳定挂载卷）。恢复暂存目录集中在该卷的 .restore-staging 下。来源绑定通过后，在 Portal 点击「下次启动启用」并确认，服务原子写入 ACTIVE_DATA_ROOT.json，记录下次启动目录及旧目录；不会切换运行中的 Store，不授予容器运行时权限，不自动重启。确认后重启 analytics-site 即可，无需更换 PVC 或宿主挂载。例如 Compose 执行 docker compose restart analytics；K8s 执行相应 StatefulSet rollout restart。启用前选择是否配置 ANALYTICS_START_PAUSED=1（如需先手动选择限速追平模式，修改环境变量后须重新创建容器或 Pod）。默认继续普通增量追赶。

启动时优先读取受控启用记录，校验路径、源身份、CURRENT 和快照引用文件；记录损坏或目标目录丢失时明确拒绝启动，不会静默新建空仓。启用记录不进入备份。运行期间持有稳定卷与活动目录的独占锁；备份 create CLI 同样按受控目录选择。尚未重启时禁止恢复普通同步、重复安排恢复。需要回退时先停止分析站，使用同一目标 PG 配置执行：

```bash
analytics-site backup rollback-activation --ack=rollback-activation
```

然后重新启动分析站。该命令只交换下一次启动选择和上一目录，不删除任何快照，不改 PG。即使新目录无法启动，也可离线执行。若不启用受控管理（ANALYTICS_RESTORE_CONTROL_DIR=off 或裸程序未配置），沿用上节的手工数据目录切换方式；已有受控记录时不能用手工环境变量绕过它。需要单独检查真实数据、完整性、对账与资源限制才允许切流。


新版本启动和离线 bootstrap 会记录 source-site.json（仅稳定站点 ID，无密钥），新备份保留该元数据。恢复、启用和回退必须与目标 LOCAL_SITE 一致；旧 bootstrap 归档从原 bootstrap.json 校验，其他旧归档仍依赖显式同源确认和跨端点锚点核对。重新打包建议使用新版本。准备恢复时同时保留备份时尚未扫描完成的修正区间起点，避免重置修正游标时跳过旧任务。启用记录等待重启期间禁止发起新的历史导入、快速追平和预聚合重建；取消启用使用离线 rollback-activation。


### 运行配置与归档隔离（配置中心版本）

新归档不包含 settings.json、currency.json、sync-runs.json 或稳定运行配置目录 .runtime-config。旧归档仍可校验和恢复，但上述三个旧运行文件只校验、不释放到目标目录。PG/Redis/COS/管理员/SKey/资源/显示换算保持目标机配置，不从测试机备份继承。运行配置单独备份并独立保管加密主密钥；见 [runtime-config.md](runtime-config.md)。
