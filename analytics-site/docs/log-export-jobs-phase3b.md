# 使用日志后台导出（阶段 3B）

> 此文记录阶段 3B 的初始行为。阶段 3C-1 新任务的恢复规则见 [log-export-checkpoint-phase3c.md](log-export-checkpoint-phase3c.md)。

- 独立分析站的使用日志页面新增后台导出任务列表。以已执行的 query_id 接单，固定快照、半开区间、筛选条件和计价配置；不把临时查询 ID 作为后台依赖。页面刷新、切换和断开 HTTP 不取消工作。
- 任务状态：queued / running / canceling / succeeded / failed / canceled；队列及终态持久化，处理中行数和阶段在内存中更新。后台最大运行 6 小时。成功文件带行数、字节数、SHA256；失败、取消不提供下载。
- 同时一个异步日志任务；相同活动查询复用，其他提交明确拒绝。保留 32 条以内记录、成功文件和临时排序/归并文件合计最多 48 GiB（日志任务自身预算，非整个数据卷的硬预算）；第一片 CSV 暂存预留 64 MiB。沿用资源治理器和分片让行，不新增 DuckDB 并行槽。磁盘剩余空间守卫仍适用。
- 结果保持原 CSV 字段、顺序、BOM 和内容；超过每片 50,000 行或 64 MiB 自动 ZIP。完整文件 fsync/rename 后再提交成功状态。原同步 GET /queries/{id}/export 接口保持兼容；嵌入运管站暂不新增持久导出权限，仍走原接口。
- 下载使用管理员 Cookie 鉴权、Content-Disposition、ServeContent / Range，独立站不再把整个使用日志导出文件读取到 JS Blob。下载时限 2 小时，独立于生成时限。
- API（/api/analytics/v1）：POST /log-exports {"query_id":"..."}；GET /log-exports；GET /log-exports/{id}；POST /log-exports/{id}/cancel；DELETE /log-exports/{id}；GET /log-exports/{id}/download。所有操作沿用独立管理员权限和写操作 Action Header。
- 数据目录 log-exports/ 权限 0700，journal 只记录必要的固定查询条件和工件元数据；文件权限 0600。任务结束后 24 小时过期，启动、接单和每 15 分钟清理；可删除终态记录及文件，不触碰源 Parquet 或账单目录。
- 进程关闭取消活动任务；重启后未完成任务标记取消并清理已知任务目录，成功任务可继续下载。**尚不支持断点续跑**；持久化记录并不等于持久化分片检查点。journal 异常时拒绝新任务/下载，检查后重启。未放开嵌入站的异步导出、未增加通道并行度、未修改 K8s 资源配置。
- 验收：新增 Go fixture（固定旧快照与修正后的数据、同步/异步 CSV 字节一致、取消和重复接单、重启/过期清理）、镜像 API 回归。百万级性能验证仍待合并后混合负载压测。
