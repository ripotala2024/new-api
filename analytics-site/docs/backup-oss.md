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

恢复页可识别两种格式。对象快照逐文件下载至新的暂存目录，检查长度、SHA-256、CURRENT、原快照及来源信息，继续走原有 prepare、来源绑定和重启启用流程。下载之前校验原快照清单。云端清单大小不是整库大小；备份记录展示逻辑数据量、上传量、复用量。对象备份不包括运行配置、密钥、账单、临时文件、sync-runs。归档旧格式仍兼容。

注意：当前为了保证完整性，对已有对象仍会流式 GET 校验，对新对象上传后也读回校验。因此节省的是压缩/解压 CPU、完整归档临时磁盘及重复上传流量，而不是承诺总网络流量/耗时下降。先在同 VPC 隔离 Prefix 实测，确认性能后再推广。单对象不超过 5 GiB，总逻辑量不超过 32 GiB，最多 50,000 文件；暂无分片上传和 GC。不同分析站使用独立 Prefix、单写入者，不为共享内容对象配置自动过期，避免误删仍被清单引用的对象。独立保留原归档备份直至真实恢复演练通过。