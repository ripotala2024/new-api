# 分析站后台备份文档影响

功能：`FEAT-ANALYTICS-BACKUP-TASK`。主分类 `api`，次分类 `ops`。不改权限策略、部署参数或存储格式。

| 位置 | 变更 | 核对 |
| --- | --- | --- |
| [`analytics-site/docs/backup.md`](../../../analytics-site/docs/backup.md) | 增加后台管理接口、互斥操作类型、取消时机和状态生命周期；保留原同步调用说明 | 对照路由、HTTP 测试、页面操作 |
| [`analytics-site/docs/backup-oss.md`](../../../analytics-site/docs/backup-oss.md) | 说明对象增量进度口径、未知新增数量、重试与快照变化、发布异常核对 | 对照本地存储夹具的取消、重试和发布结果 |

维护方：分析站备份与运维文档维护者。不改已有 README 用户工作。
