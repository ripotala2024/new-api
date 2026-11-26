# scripts 目录

仓库里的脚本按使用目的分组。统一管理入口仍是根目录的 `manage.sh`；它依赖的
`common.sh`、`service.sh`、`build.sh`、`ops.sh`、`cluster.sh` 和
`registry.sh` 保持在本目录根部，避免改变现有管理命令的加载关系。

## 目录

| 目录 | 用途 | 主要内容 |
| --- | --- | --- |
| `backup/` | 备份、归档和对象存储传输 | PostgreSQL 定时备份、COS/OSS 传输、PG 归档基准 |
| `database/` | 数据库导入、导出和 SQL 维护 | 渠道导入/导出、物化列回填 SQL |
| `maintenance/` | 生产维护和数据清理 | Kubernetes/PostgreSQL 交互式维护、清理、迁移和监控 |
| `diagnostics/` | 接口验收、性能诊断和问题复现 | ranking 验收、协议检查、延时和额度问题复现 |
| `debug/` | 临时或专项调试 | 需要人工确认的专项复现脚本 |

## PostgreSQL/Kubernetes 维护工具

生产镜像站使用 K8s 时，运行：

```bash
bash scripts/maintenance/new-api-maintenance.sh \
  --namespace newapi-master
```

脚本默认先做只读检查，报告写入 `./new-api-maintenance-reports/`。涉及
`VACUUM (ANALYZE)`、表级 autovacuum 参数、连接池或 PostgreSQL `/dev/shm`
的动作都会逐项确认；不会读取 Secret 内容，也不提供任意 SQL/shell 入口。
`--dry-run` 用于查看目标和跳过实际修改。

## 兼容路径

本次整理保留了原来的 `scripts/<name>` 路径作为轻量兼容启动器。已有 crontab、
运维手册和手工命令可以继续使用；新文档应优先引用上面的分类路径。兼容启动器
统一使用 `bash` 或 Python 转发到分类目录，不复制业务逻辑。
