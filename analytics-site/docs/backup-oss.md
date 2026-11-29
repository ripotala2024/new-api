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

