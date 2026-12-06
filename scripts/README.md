# scripts 目录

仓库里的脚本按使用目的分组。根目录的 `manage.sh` 是统一管理入口；它加载
`scripts/manage/` 下的内部模块，其他独立脚本按用途放在对应目录。管理模块保留新版开发环境安全初始化和单前端构建逻辑。

## 目录

| 目录 | 用途 | 主要内容 |
| --- | --- | --- |
| `backup/` | 备份、归档和对象存储传输 | PostgreSQL 定时备份、COS/OSS 传输、PG 归档基准 |
| `database/` | 数据库导入、导出和 SQL 维护 | 渠道导入/导出、物化列回填 SQL |
| `maintenance/` | 生产维护和数据清理 | Kubernetes/PostgreSQL 维护、清理、迁移和监控 |
| `diagnostics/` | 接口验收、性能诊断和问题复现 | ranking 验收、协议检查、延时和额度问题复现 |
| `manage/` | `manage.sh` 使用的内部管理模块 | 构建、服务、运维、集群、仓库和迁移逻辑 |
| `debug/` | 临时或专项调试 | 需要人工确认的专项复现脚本 |

## 常用入口

```bash
# 管理工具
./manage.sh --help
./manage.sh migrate

# PostgreSQL/Kubernetes 维护
bash scripts/maintenance/new-api-maintenance.sh \
  --namespace newapi-master

# PostgreSQL 备份
bash scripts/backup/newapi-pg-backup.sh
```

维护脚本默认先做只读检查，报告写入
`./new-api-maintenance-reports/`。涉及 `VACUUM (ANALYZE)`、表级
autovacuum 参数、连接池或 PostgreSQL `/dev/shm` 的动作都会逐项确认；
不会读取 Secret 内容，也不提供任意 SQL/shell 入口。使用 `--dry-run`
可以只查看目标并跳过实际修改。

## 路径约定

管理模块已迁入 `scripts/manage/`，原管理模块路径只保留薄兼容入口，避免旧调用方失效。原独立运维脚本路径也保留薄兼容入口，统一转发至分类目录中的唯一实现（SQL 兼容入口使用 psql 的 `\ir`，Python 兼容入口用于 CLI 调用）。应优先使用分类目录。正式合并前执行 dry-run 验收。管理功能统一通过根目录的 `manage.sh` 调用。

## 镜像/停服检修

`maintenance/new-api-pg-verified-maintenance.sh` 只执行已在镜像验证的普通 `VACUUM` 和 `ANALYZE public.logs (request_id)`；默认只读预检，实际操作需停服确认和显式参数。适用范围、证据、回滚边界见 `docs/maintenance/2026-11-27-PG维护测试报告与检修手册.md`。

## Analytics Site 部署

K3s hostPath 部署清单已独立到 [`analytics-site/deploy/k3s/`](../analytics-site/deploy/k3s/README.md)，可在 Kuboard 分别审阅 StatefulSet、两个 Service、ConfigMap 和首次 Secret。目录内另有可选独立 Redis / HTTPS 入口。

`maintenance/deploy-analytics-site.sh` 读取 `analytics-site/deploy/k3s/` 下的 StatefulSet/Service YAML，默认仅渲染部署清单；离线指定 namespace、镜像、节点、已有 ConfigMap/Secret 和端口；hostPath 固定 `/data/analytics-site`。仅 `--apply --context 已核实上下文` 才会创建新资源（要求固定摘要，拒绝覆盖已有部署）。确认独立 Redis 和只读 PG；不改 New API、不自动切流。

分析站「系统设置 → PG 健康与维护」已提供上述脚本相关的只读目录检查及可复制维护命令，见 [PG 健康与维护](../analytics-site/docs/pg-health.md)。实际写操作仍使用独立管理员会话及原脚本安全门禁。
