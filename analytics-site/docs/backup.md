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

登录后的管理员请求仍需 `X-Analytics-Action: 1`。创建备份是同步管理操作，上传时间较长时客户端不要设置短超时：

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

- 点击“立即备份”创建并上传最新已发布快照，页面会显示目标、归档大小、SHA-256 和最近备份记录。
- 选择一个 `.tar.gz`/ `.tgz` 归档上传，页面会调用 `POST /api/analytics/v1/admin/backup/verify` 做流式大小限制、归档结构、manifest 和条目 SHA-256 校验，并展示校验后的快照与文件清单。

上传校验不会覆盖在线数据目录，也不会自动切换当前快照。验证通过后如需恢复，应按上面的恢复边界在新的空目录中解压、校验并完成切换；当前页面不提供原地覆盖恢复。


## 并发、空间与一致性保护

创建备份与网页归档校验共享单任务门禁；并发请求直接返回 BACKUP_BUSY，不排队堆积大请求。网页上传直接流式校验，不再将上传文件暂存到 /data；压缩输入最多5 GiB、展开数据（含 tar 结构）最多32 GiB，索引/单个元数据文件最多8 MiB，条目最多50000，上传/校验时限30分钟，拒绝附加 gzip 成员、尾部非零数据、非法路径和非普通文件。gzip 校验须完整读到 CRC/trailer。备份生成有独立的总暂存预算 `ANALYTICS_BACKUP_STAGING_MAX_MB`（MiB，默认5120、1–5120），计算残留暂存文件占用，不自动清理未知文件。每次写入检查可用磁盘并保留至少1 GiB且不少于512 MiB加日常/活跃DuckDB spill预算的空间；在线批量导入期间还考虑其独立spill预算。磁盘不可观测时拒绝写入。本地备份直接在目标目录生成临时文件并原子更名，避免暂存和最终备份的双份复制；S3在专用暂存目录生成，上传完成后清理。不要将暂存配置为数据根。其他进程仍可能同时占用磁盘，这不是文件系统硬配额。

生成前核对内存固定的快照与磁盘中的原快照清单，所有归档明细的路径/摘要须与原清单一致；生成后再次完整流式校验再发布到本地/S3。独立校验同时验证归档索引、实际文件摘要、CURRENT、内嵌原快照清单的ID/版本/文件集合及原始摘要；拒绝少文件、额外文件、重复路径或重新计算外层索引后掩盖原快照文件损坏的归档。页面显示「归档与原清单一致」，API 明确 restore_ready=false。校验未证明来源真实性（不是数字签名）、Parquet 内容业务对账、目标 PG 来源一致性及实际启动恢复，不能当作恢复验收。历史快照可能没有目标所需的部署元数据，恢复仍须在独立目录验证。
