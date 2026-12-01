# OSS 内网备份

沿用现有 S3 兼容存储配置及 SigV4、ListObjects、PutObject、GetObject 客户端，不新增一套凭据。阿里云 OSS 通用 Bucket 的 S3 兼容内网 Endpoint 示例（替换地域、Bucket）：

```dotenv
ANALYTICS_BACKUP_TARGET=s3
ANALYTICS_BACKUP_S3_ENDPOINT=https://s3.oss-cn-hangzhou-internal.aliyuncs.com
ANALYTICS_BACKUP_S3_REGION=cn-hangzhou
ANALYTICS_BACKUP_S3_BUCKET=your-bucket
ANALYTICS_BACKUP_S3_PATH_STYLE=false
ANALYTICS_BACKUP_S3_PREFIX=analytics-site
```

在设置 → 备份与 COS 或部署 Secret 中配置现有 S3 Access Key / Secret Key；保存后重启分析站。标准 OSS Endpoint 不应含 Bucket 前缀，地域必须一致，使用 HTTPS 虚拟主机寻址。原 COS / MinIO 配置不变。

先在同地域 VPC 的 K3s 容器检查 DNS、TLS、RAM List/Get/Put 权限，使用独立 Bucket/Prefix 验证实际上传、列表、读取和恢复。配置页连接测试仅列举对象，不代表上传已验收。真实 OSS 内网连接与签名兼容仍需实测，不宣称完成迁移。参考阿里云 OSS S3 兼容 SDK 官方说明：https://www.alibabacloud.com/help/zh/oss/developer-reference/use-aws-sdks-to-access-oss 。

## 对象增量备份（试验方式）

备份页面选择对象增量，或离线 CLI：`analytics-site backup create --format objects --snapshot latest`。仅支持当前已完整发布、具备稳定来源信息的镜像快照。默认仍为 tar.gz。对象模式使用独立的 `objects-v1/sha256/<digest>` 内容地址；逐文件检查本地清单，已有对象以实际 GET 内容校验 SHA-256，缺失对象上传后再次读取校验。所有对象验证成功后才发布 `snapshots/<snapshot>/analytics-site-<snapshot>-backup-<timestamp>.objects.json` 清单。不会覆盖或自动删除已存在的损坏对象，不会递归上传整个数据目录。失败可能遗留未引用对象，未发布清单不会列为备份。

「备份管理 → 备份任务」在扫描后显示总文件数，随后显示本地摘要进度及 OSS 对象处理进度。已处理数为「上传且读回校验通过」与「验证后复用」之和。待处理数不是待上传数；只有 GET 确认缺失才计为已知待上传，尚未检查的文件单列。因此页面不会提前猜测整轮新增数。文件全部处理完后还需要发布并读回校验清单，最后写入成功记录。

发布前取消不会删除已上传对象；可从最近任务重试原快照，已存在且通过校验的对象会复用，未完整上传的对象不支持字节续传。同步已发布新快照时须另起最新备份，仍可复用内容相同的对象。若错误发生在发布阶段，可能已经写入云端清单：先查看对应快照的云端备份记录，不要把页面未确认当作云端没有写入。

恢复页可识别两种格式。对象快照逐文件下载至新的暂存目录，检查长度、SHA-256、CURRENT、原快照及来源信息，继续走原有 prepare、来源绑定和重启启用流程。下载之前校验原快照清单。云端清单大小不是整库大小；备份记录展示逻辑数据量、上传量、复用量。对象备份不包括运行配置、密钥、账单、临时文件、sync-runs。归档旧格式仍兼容。

注意：当前为了保证完整性，对已有对象仍会流式 GET 校验，对新对象上传后也读回校验。因此节省的是压缩/解压 CPU、完整归档临时磁盘及重复上传流量，而不是承诺总网络流量/耗时下降。先在同 VPC 隔离 Prefix 实测，确认性能后再推广。单对象不超过 5 GiB，总逻辑量不超过 32 GiB，最多 50,000 文件；暂无分片上传和 GC。不同分析站使用独立 Prefix、单写入者，不为共享内容对象配置自动过期，避免误删仍被清单引用的对象。独立保留原归档备份直至真实恢复演练通过。
### 手动删除备份
恢复数据页的云端列表可逐份删除已发布归档或对象清单；只允许当前配置 Bucket/Prefix 内格式匹配的准确 key，确认绑定目标、ETag 和大小，HEAD 复核后带 If-Match 删除。COS/S3 兼容端是否严格执行条件删除需实站验证；不支持时不会自动降级成无条件请求。权限仅需对 snapshots/ 下发布对象的 DeleteObject、GetObject，不授予 objects-v1/ 删除权限。对象模式只删发布清单，保留所有共享 blob，不承诺实际空间回收；共享对象回收须另行设计跨站引用检查，不能配置基于 blob 年龄直接删除的生命周期。版本控制桶可能只增加删除标记。备份记录页支持当前本地目标中历史记录绑定的归档删除，按精确文件名、路径、大小及 SHA-256 校验。未记录的本地归档、暂存和回退目录不开放删除。备份门禁互斥，删除结果不明时先刷新云端列表。禁止与其他站点同时操作同一恢复点，保留必要恢复副本。
