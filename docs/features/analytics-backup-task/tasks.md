---
tasksRef: TASKS-ANALYTICS-BACKUP-TASK
featureRef: FEAT-ANALYTICS-BACKUP-TASK
contractVersion: dev-tasks/v1
sourceRefs: ["docs/features/analytics-backup-task/feature-spec.md", "baseline:2e60906d0ceb17c00fce6f878b46972ceb2c485a"]
statusAuthority: Plane / Agent-OS
createdAt: "2026-11-30T05:20:41Z"
---

### TASK-ANALYTICS-BACKUP-TASK

交付贯通 HTTP 和备份管理页的后台备份控制（[AC-1 至 AC-6](feature-spec.md#acceptance-criteria)）。目前页面直接等同步响应；`mirror.Server` 统一记录互斥占用及后台任务，Store 不改变备份存储格式，仅报告已有处理点和出版边界。归档校验、恢复、PG 维护保持互斥，不接管其他任务取消权限。无数据库迁移，回退代码即可恢复旧入口；不清理已上传对象或备份记录。串行实施，不编辑已有 `.cnb.yml` 或 `analytics-site/README.md` 改动，不触达真实环境。

先使用带阻塞点的本地存储夹具和已有管理员路由建立 Red；验证独立请求、实时计数、取消清理、对象复用、发布、错误与旧入口，再接入同源页面。验收覆盖浏览器刷新、窄屏、冲突、取消和重试；本地构建与检查不替代真实 OSS 验收。文档见 [影响说明](docs-impact.md)。

<!-- AIB_TASK_DAG_START -->
```json
{
  "contract": "dev-tasks/v1",
  "tasksRef": "TASKS-ANALYTICS-BACKUP-TASK",
  "featureRef": "FEAT-ANALYTICS-BACKUP-TASK",
  "contractVersion": "dev-tasks/v1",
  "sourceRefs": ["docs/features/analytics-backup-task/feature-spec.md", "baseline:2e60906d0ceb17c00fce6f878b46972ceb2c485a"],
  "statusAuthority": "Plane / Agent-OS",
  "createdAt": "2026-11-30T05:20:41Z",
  "tasks": [{
    "taskRef": "TASK-ANALYTICS-BACKUP-TASK",
    "result": "管理员可通过后台任务备份快照、查看准确进度、取消或重试",
    "dependsOn": [],
    "risk": "high",
    "acceptanceRef": ["AC-1", "AC-2", "AC-3", "AC-4", "AC-5", "AC-6"],
    "executionMode": "native",
    "scope": "在现有任务与备份模块实施，保持源快照限制、共享互斥和同步兼容；隔离存储夹具验证，无数据库迁移或部署",
    "notes": "本地隔离夹具验证并审查互斥、取消和发布边界。部署另行授权。",
    "status": "NOT_RUN",
    "verification": ["从 analytics-site 运行 go test ./... 和 go test -race ./internal/mirror -run 'Backup|PGMaintenance'", "从 analytics-site/web 运行 bun run build，使用本地浏览器验证任务界面与宽窄屏"]
  }]
}
```
<!-- AIB_TASK_DAG_END -->
